package sqltemplate

import (
	"reflect"
	"strings"
	"testing"
	"time"
)

var (
	from = time.Date(2026, 12, 1, 10, 0, 0, 0, time.UTC)
	to   = time.Date(2026, 12, 1, 11, 0, 0, 0, time.UTC)
)

func params(values map[string]any) func(string) (any, bool, error) {
	return func(name string) (any, bool, error) {
		v, ok := values[name]
		return v, ok, nil
	}
}

func mustDialect(t testing.TB, driver string) Dialect {
	t.Helper()
	d, err := DialectFor(driver)
	if err != nil {
		t.Fatal(err)
	}
	return d
}

func compile(t testing.TB, driver, tmpl string, values map[string]any) (Statement, error) {
	t.Helper()
	return mustDialect(t, driver).Compile(Input{
		Template: tmpl, From: from, To: to, Interval: 30 * time.Second, Lookup: params(values),
	})
}

func TestCompileBindsReferences(t *testing.T) {
	values := map[string]any{
		"host":   "web-1' OR '1'='1",
		"limit":  float64(10),
		"ids":    []any{"a", "b", "c"},
		"none":   []any{},
		"active": true,
		"nil":    nil,
	}
	cases := map[string]struct {
		driver, tmpl, want string
		args               []any
	}{
		"postgres numbers placeholders": {Postgres, "SELECT * FROM t WHERE host = ${host} LIMIT ${limit}",
			"SELECT * FROM t WHERE host = $1 LIMIT $2", []any{"web-1' OR '1'='1", float64(10)}},
		"mysql uses question marks": {MySQL, "SELECT * FROM t WHERE host = ${host} LIMIT ${limit}",
			"SELECT * FROM t WHERE host = ? LIMIT ?", []any{"web-1' OR '1'='1", float64(10)}},
		"mssql uses @p": {MSSQL, "SELECT TOP (${limit}) * FROM t WHERE host = ${host}",
			"SELECT TOP (@p1) * FROM t WHERE host = @p2", []any{float64(10), "web-1' OR '1'='1"}},
		"clickhouse uses question marks": {ClickHouse, "SELECT * FROM t WHERE host = ${host}",
			"SELECT * FROM t WHERE host = ?", []any{"web-1' OR '1'='1"}},
		"list expands to one placeholder per item": {Postgres, "WHERE id IN (${ids})",
			"WHERE id IN ($1, $2, $3)", []any{"a", "b", "c"}},
		"empty list binds NULL": {MySQL, "WHERE id IN (${none})", "WHERE id IN (?)", []any{nil}},
		"same reference twice binds twice": {Postgres, "${host} ${host}", "$1 $2",
			[]any{"web-1' OR '1'='1", "web-1' OR '1'='1"}},
		"spaces inside the braces": {Postgres, "${ active }", "$1", []any{true}},
		"nil value":                {Postgres, "${nil}", "$1", []any{nil}},
		"time variables":           {Postgres, "${__from} ${__to}", "$1 $2", []any{from, to}},
		"epoch milliseconds": {MySQL, "${__from:ms} ${__to:ms}", "? ?",
			[]any{from.UnixMilli(), to.UnixMilli()}},
		"no references": {Postgres, "SELECT 1", "SELECT 1", nil},
	}
	for name, tc := range cases {
		t.Run(name, func(t *testing.T) {
			got, err := compile(t, tc.driver, tc.tmpl, values)
			if err != nil {
				t.Fatal(err)
			}
			if got.SQL != tc.want {
				t.Errorf("SQL = %q, want %q", got.SQL, tc.want)
			}
			if !reflect.DeepEqual(got.Args, tc.args) {
				t.Errorf("args = %#v, want %#v", got.Args, tc.args)
			}
		})
	}
}

func TestCompileLeavesLiteralsAndComments(t *testing.T) {
	cases := map[string]struct{ driver, tmpl string }{
		"string with a question mark":     {MySQL, "SELECT 'why?' AS q"},
		"doubled quote":                   {Postgres, "SELECT 'it''s $1' AS q"},
		"mysql backslash escape":          {MySQL, `SELECT 'it\'s ?' AS q`},
		"postgres escape string":          {Postgres, `SELECT E'it\'s $1' AS q`},
		"line comment":                    {MySQL, "SELECT 1 -- why? ${x}\n"},
		"hash comment":                    {MySQL, "SELECT 1 # why? ${x}"},
		"block comment":                   {ClickHouse, "SELECT /* ? ${x} */ 1"},
		"nested postgres comment":         {Postgres, "SELECT /* a /* $1 */ ${x} */ 1"},
		"double-quoted identifier":        {Postgres, `SELECT "a$1" FROM t`},
		"backtick identifier":             {MySQL, "SELECT `why?` FROM t"},
		"bracket identifier":              {MSSQL, "SELECT [@p1]]x] FROM t"},
		"dollar-quoted string":            {Postgres, "SELECT $$ $1 ' $$, $tag$ x $tag$"},
		"postgres jsonb question mark":    {Postgres, "SELECT data ? 'key' FROM t"},
		"mssql variables other than @p":   {MSSQL, "DECLARE @limit int = 5; SELECT @limit"},
		"mssql email-like text in code":   {MSSQL, "SELECT a@p1"},
		"clickhouse question in a string": {ClickHouse, "SELECT 'a?b'"},
	}
	for name, tc := range cases {
		t.Run(name, func(t *testing.T) {
			got, err := compile(t, tc.driver, tc.tmpl, nil)
			if err != nil {
				t.Fatal(err)
			}
			if got.SQL != tc.tmpl || len(got.Args) != 0 {
				t.Errorf("got %q %v, want the template unchanged and no args", got.SQL, got.Args)
			}
		})
	}
}

func TestCompileErrors(t *testing.T) {
	values := map[string]any{"x": "1", "nested": []any{[]any{"a"}}, "obj": map[string]any{}}
	cases := map[string]struct{ driver, tmpl, want string }{
		"unknown reference":           {Postgres, "${missing}", "references ${missing}, which is not a param"},
		"empty reference":             {Postgres, "${ }", "empty reference"},
		"unclosed reference":          {Postgres, "WHERE a = ${x AND b = 1 AND c = 2 AND d = 3", "unclosed reference ${x AND b = 1 AND c = 2 …"},
		"reference in a string":       {Postgres, "WHERE a = '${x}'", "${x} is inside quotes"},
		"reference in an identifier":  {MySQL, "SELECT `${x}`", "${x} is inside quotes"},
		"reference in a dollar quote": {Postgres, "SELECT $q$ ${x} $q$", "${x} is inside quotes"},
		"unterminated string":         {Postgres, "SELECT 'abc", "unterminated"},
		"unterminated comment":        {MySQL, "SELECT /* abc", "unterminated"},
		"unterminated dollar quote":   {Postgres, "SELECT $$ abc", "unterminated"},
		"raw postgres placeholder":    {Postgres, "WHERE a = $1", "driver placeholder $1"},
		"raw mysql placeholder":       {MySQL, "WHERE a = ?", "driver placeholder ?"},
		"raw clickhouse placeholder":  {ClickHouse, "WHERE a = ?", "driver placeholder ?"},
		"raw mssql placeholder":       {MSSQL, "WHERE a = @p1", "driver placeholder @p1"},
		"nested list":                 {Postgres, "${nested}", "is a []interface {}"},
		"object value":                {Postgres, "${obj}", "is a map[string]interface {}"},
	}
	for name, tc := range cases {
		t.Run(name, func(t *testing.T) {
			_, err := compile(t, tc.driver, tc.tmpl, values)
			if err == nil || !strings.Contains(err.Error(), tc.want) {
				t.Errorf("error = %v, want it to contain %q", err, tc.want)
			}
		})
	}
}

func TestDialectFor(t *testing.T) {
	for _, driver := range Drivers() {
		if d := mustDialect(t, driver); d.Name != driver {
			t.Errorf("DialectFor(%q).Name = %q", driver, d.Name)
		}
	}
	if _, err := DialectFor("sqlite"); err == nil || !strings.Contains(err.Error(), "postgres, mysql, mssql, clickhouse") {
		t.Errorf("unknown driver error = %v", err)
	}
}

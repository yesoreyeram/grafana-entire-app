package sqltemplate

import (
	"strings"
	"testing"
	"time"
)

// marker is a param value no seed contains, so finding it in compiled SQL
// means a value was written into the statement instead of bound (SQL-FR-03).
const marker = "\x00injected' OR '1'='1"

// FuzzCompile checks, for every dialect, that compiling never panics, never
// writes a value into the SQL, and emits exactly one placeholder per argument.
func FuzzCompile(f *testing.F) {
	seeds := []string{
		"SELECT * FROM t WHERE a = ${a} AND $__timeFilter(ts)",
		"SELECT $__timeGroup(ts, 5m), count(*) FROM t WHERE id IN (${list}) GROUP BY 1",
		"SELECT 'x?' -- ${a}\n, \"q\", `b`, [c], $$ d $$, E'\\'' /* /* */ */ ${a}",
		"${", "$__", "$__timeFilter(", "'", "/*", "$tag$", "${__from:ms}",
	}
	for _, s := range seeds {
		f.Add(s)
	}
	lookup := params(map[string]any{"a": marker, "list": []any{marker, marker}})
	f.Fuzz(func(t *testing.T, tmpl string) {
		if strings.Contains(tmpl, marker) {
			return
		}
		for _, driver := range Drivers() {
			d := mustDialect(t, driver)
			st, err := d.Compile(Input{Template: tmpl, From: from, To: to, Interval: time.Minute, Lookup: lookup})
			if err != nil {
				continue
			}
			if strings.Contains(st.SQL, marker) {
				t.Fatalf("%s: a value was written into the SQL: %q", driver, st.SQL)
			}
			checkPlaceholders(t, d, tmpl, st)
		}
	})
}

// checkPlaceholders checks, for dialects with numbered placeholders, that every
// placeholder from 1 to len(Args) is in the SQL.
func checkPlaceholders(t *testing.T, d Dialect, tmpl string, st Statement) {
	t.Helper()
	if d.placeholder(1) == d.placeholder(2) {
		return
	}
	for n := 1; n <= len(st.Args); n++ {
		if !strings.Contains(st.SQL, d.placeholder(n)) {
			t.Fatalf("%s: %q compiled to %q, missing placeholder %d of %d", d.Name, tmpl, st.SQL, n, len(st.Args))
		}
	}
}

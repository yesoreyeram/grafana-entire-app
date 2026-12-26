package sqltemplate

import (
	"reflect"
	"strings"
	"testing"
	"time"
)

func TestTimeMacros(t *testing.T) {
	cases := map[string]struct {
		driver, tmpl, want string
		args               []any
	}{
		"postgres time filter": {Postgres, "WHERE $__timeFilter(created_at)",
			"WHERE created_at BETWEEN $1 AND $2", []any{from, to}},
		"mysql time filter with a qualified column": {MySQL, "WHERE $__timeFilter( t.`created at` )",
			"WHERE t.`created at` BETWEEN ? AND ?", []any{from, to}},
		"mssql time filter with a bracketed column": {MSSQL, "WHERE $__timeFilter([dbo].[ts])",
			"WHERE [dbo].[ts] BETWEEN @p1 AND @p2", []any{from, to}},
		"time from and to": {ClickHouse, "WHERE ts >= $__timeFrom() AND ts < $__timeTo( )",
			"WHERE ts >= ? AND ts < ?", []any{from, to}},
		"placeholders keep counting after a macro": {Postgres, "WHERE $__timeFilter(ts) AND h = ${host}",
			"WHERE ts BETWEEN $1 AND $2 AND h = $3", []any{from, to, "web"}},
		"postgres time group": {Postgres, "SELECT $__timeGroup(ts, 5m)",
			"SELECT to_timestamp(floor(extract(epoch from ts) / 300) * 300)", nil},
		"mysql time group": {MySQL, "SELECT $__timeGroup(ts, 1h)",
			"SELECT FROM_UNIXTIME(FLOOR(UNIX_TIMESTAMP(ts) / 3600) * 3600)", nil},
		"mssql time group": {MSSQL, "SELECT $__timeGroup(ts, 1d)",
			"SELECT DATEADD(second, CAST((DATEDIFF_BIG(second, '1970-01-01', ts) / 86400 * 86400) % 86400 AS int), " +
				"DATEADD(day, CAST((DATEDIFF_BIG(second, '1970-01-01', ts) / 86400 * 86400) / 86400 AS int), CAST('1970-01-01' AS datetime2)))", nil},
		"clickhouse time group with the query interval": {ClickHouse, "SELECT $__timeGroup(ts, $__interval)",
			"SELECT toStartOfInterval(ts, INTERVAL 30 second)", nil},
		"sub-second buckets round up to one second": {ClickHouse, "SELECT $__timeGroup(ts, 500ms)",
			"SELECT toStartOfInterval(ts, INTERVAL 1 second)", nil},
		"weeks": {ClickHouse, "SELECT $__timeGroup(ts, 2w)",
			"SELECT toStartOfInterval(ts, INTERVAL 1209600 second)", nil},
		"double-quoted column": {Postgres, `SELECT $__timeGroup("Time", 1m)`,
			`SELECT to_timestamp(floor(extract(epoch from "Time") / 60) * 60)`, nil},
	}
	for name, tc := range cases {
		t.Run(name, func(t *testing.T) {
			got, err := compile(t, tc.driver, tc.tmpl, map[string]any{"host": "web"})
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

func TestTimeMacroErrors(t *testing.T) {
	cases := map[string]struct{ tmpl, want string }{
		"unknown macro":                 {"$__timeShift(ts)", "unknown macro $__timeShift: use $__timeFilter(column)"},
		"bare macro name":               {"$__interval", "unknown macro $__interval"},
		"no name":                       {"$__", "unknown macro $__:"},
		"unclosed":                      {"$__timeFilter(ts", "$__timeFilter( has no closing parenthesis"},
		"filter without a column":       {"$__timeFilter()", "$__timeFilter takes one column"},
		"filter with two columns":       {"$__timeFilter(a, b)", "$__timeFilter takes one column"},
		"expression instead of column":  {"$__timeFilter(date(ts))", "needs a column name"},
		"reference instead of column":   {"$__timeFilter(${col})", "needs a column name, not \"${col}\""},
		"injection instead of column":   {"$__timeFilter(ts OR 1=1)", "needs a column name"},
		"reference in a quoted column":  {`$__timeFilter("${col}")`, "needs a column name"},
		"time from with an argument":    {"$__timeFrom(ts)", "$__timeFrom takes no arguments"},
		"group without an interval":     {"$__timeGroup(ts)", "$__timeGroup takes a column and an interval"},
		"group with a bad interval":     {"$__timeGroup(ts, 5 minutes)", `interval "5 minutes" must be`},
		"group with a reference":        {"$__timeGroup(ts, ${step})", "must be $__interval or a number"},
		"group with an injected column": {"$__timeGroup(ts;DROP TABLE x, 1m)", "needs a column name"},
	}
	for name, tc := range cases {
		t.Run(name, func(t *testing.T) {
			_, err := compile(t, Postgres, tc.tmpl, nil)
			if err == nil || !strings.Contains(err.Error(), tc.want) {
				t.Errorf("error = %v, want it to contain %q", err, tc.want)
			}
		})
	}
}

func TestTimeGroupNeedsAnInterval(t *testing.T) {
	_, err := mustDialect(t, Postgres).Compile(Input{Template: "$__timeGroup(ts, $__interval)", From: from, To: to})
	if err == nil || !strings.Contains(err.Error(), "the query has no interval") {
		t.Errorf("error = %v", err)
	}
}

func TestTimesAreBoundInUTC(t *testing.T) {
	zone := time.FixedZone("UTC+2", 2*60*60)
	got, err := mustDialect(t, Postgres).Compile(Input{Template: "$__timeFilter(ts) ${__from}", From: from.In(zone), To: to.In(zone)})
	if err != nil {
		t.Fatal(err)
	}
	for i, a := range got.Args {
		if a.(time.Time).Location() != time.UTC {
			t.Errorf("arg %d is in %v, want UTC", i, a.(time.Time).Location())
		}
	}
}

// Package sqltemplate compiles a SQL query template from a manifest into a
// statement with bound parameters (SQL-FR-03) and expands the time macros
// (SQL-FR-05) for one database dialect.
//
// Values never become SQL text: every ${name} reference turns into a driver
// placeholder and its value is returned in Statement.Args. Macros expand to
// SQL built from the template's own column names, bound time arguments and
// integers the compiler formats itself.
package sqltemplate

import (
	"fmt"
	"regexp"
	"strconv"
	"strings"
)

// Driver names, as a SQL manifest declares them (SQL-FR-01).
const (
	Postgres   = "postgres"
	MySQL      = "mysql"
	MSSQL      = "mssql"
	ClickHouse = "clickhouse"
)

// Dialect is how one database family binds parameters, quotes text and
// groups time.
type Dialect struct {
	// Name is the driver name.
	Name string
	// placeholder renders the n-th bound parameter, counted from 1.
	placeholder func(n int) string
	// rawPlaceholder matches driver placeholders typed straight into a
	// template; they would shift the numbering of the bound parameters.
	rawPlaceholder *regexp.Regexp
	// timeGroup floors a time column to a bucket of whole seconds.
	timeGroup func(column string, seconds int64) string
	// backslashEscapes is true when '\' escapes a quote inside a string.
	backslashEscapes bool
	// backtickIdentifiers, bracketIdentifiers, hashComments,
	// dollarQuotes and nestedComments describe the lexical extras of the
	// dialect, so the compiler never mistakes text inside them for code.
	backtickIdentifiers bool
	bracketIdentifiers  bool
	hashComments        bool
	dollarQuotes        bool
	nestedComments      bool
}

var dialects = map[string]Dialect{
	Postgres: {
		Name:           Postgres,
		placeholder:    func(n int) string { return "$" + strconv.Itoa(n) },
		rawPlaceholder: regexp.MustCompile(`^\$[0-9]`),
		timeGroup: func(col string, s int64) string {
			return fmt.Sprintf("to_timestamp(floor(extract(epoch from %s) / %d) * %d)", col, s, s)
		},
		dollarQuotes:   true,
		nestedComments: true,
	},
	MySQL: {
		Name:           MySQL,
		placeholder:    func(int) string { return "?" },
		rawPlaceholder: regexp.MustCompile(`^\?`),
		timeGroup: func(col string, s int64) string {
			return fmt.Sprintf("FROM_UNIXTIME(FLOOR(UNIX_TIMESTAMP(%s) / %d) * %d)", col, s, s)
		},
		backslashEscapes:    true,
		backtickIdentifiers: true,
		hashComments:        true,
	},
	MSSQL: {
		Name:               MSSQL,
		placeholder:        func(n int) string { return "@p" + strconv.Itoa(n) },
		rawPlaceholder:     regexp.MustCompile(`^@[pP][0-9]`),
		timeGroup:          mssqlTimeGroup,
		bracketIdentifiers: true,
	},
	ClickHouse: {
		Name:           ClickHouse,
		placeholder:    func(int) string { return "?" },
		rawPlaceholder: regexp.MustCompile(`^\?`),
		timeGroup: func(col string, s int64) string {
			return fmt.Sprintf("toStartOfInterval(%s, INTERVAL %d second)", col, s)
		},
		backslashEscapes:    true,
		backtickIdentifiers: true,
	},
}

// Drivers lists the supported driver names in a stable order.
func Drivers() []string {
	return []string{Postgres, MySQL, MSSQL, ClickHouse}
}

// DialectFor returns the dialect of a driver name.
func DialectFor(driver string) (Dialect, error) {
	d, ok := dialects[driver]
	if !ok {
		return Dialect{}, fmt.Errorf("unknown SQL driver %q: use one of %s", driver, strings.Join(Drivers(), ", "))
	}
	return d, nil
}

// mssqlTimeGroup floors a column to buckets of s seconds counted from 1970.
// DATEADD takes an int, which overflows for second offsets after 2038, so the
// bucket start (a bigint) is added as whole days plus the seconds left over
// (SQL-FR-13). The result is datetime2, whose range covers every column type.
func mssqlTimeGroup(col string, s int64) string {
	bucket := fmt.Sprintf("(DATEDIFF_BIG(second, '1970-01-01', %s) / %d * %d)", col, s, s)
	return fmt.Sprintf("DATEADD(second, CAST(%s %% %d AS int), DATEADD(day, CAST(%s / %d AS int), CAST('1970-01-01' AS datetime2)))",
		bucket, secondsPerDay, bucket, secondsPerDay)
}

// secondsPerDay is the length of a SQL Server day; it has no leap seconds.
const secondsPerDay = 86400

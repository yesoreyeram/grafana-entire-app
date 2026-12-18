package sqltemplate

import (
	"fmt"
	"regexp"
	"strconv"
	"strings"
	"time"
)

// Macros lists the time macros a template may use (SQL-FR-05).
var Macros = []string{"$__timeFilter(column)", "$__timeFrom()", "$__timeTo()", "$__timeGroup(column, interval)"}

var (
	macroStart = regexp.MustCompile(`^\$__([A-Za-z]+)(\()?`)
	// column is a plain or quoted name, optionally qualified (schema.table.col).
	// Quoted parts can't contain $ or {, so no reference hides inside one.
	columnPart = `(?:[A-Za-z_][A-Za-z0-9_$]*|"[^"${}]+"|` + "`[^`${}]+`" + `|\[[^\]${}]+\])`
	column     = regexp.MustCompile(`^` + columnPart + `(?:\.` + columnPart + `)*$`)
	duration   = regexp.MustCompile(`^([0-9]{1,9})(ms|s|m|h|d|w)$`)
	units      = map[string]time.Duration{
		"ms": time.Millisecond, "s": time.Second, "m": time.Minute, "h": time.Hour,
		"d": 24 * time.Hour, "w": 7 * 24 * time.Hour,
	}
)

// macro expands $__name(args) at pos.
func (c *compiler) macro() error {
	m := macroStart.FindStringSubmatch(c.src[c.pos:])
	if m == nil || m[2] == "" {
		return errUnknownMacro(c.src[c.pos:])
	}
	open := c.pos + len(m[0])
	end := strings.IndexByte(c.src[open:], ')')
	if end < 0 {
		return fmt.Errorf("$__%s( has no closing parenthesis", m[1])
	}
	args := splitArgs(c.src[open : open+end])
	c.pos = open + end + 1
	return c.expand(m[1], args)
}

func (c *compiler) expand(name string, args []string) error {
	switch name {
	case "timeFilter":
		return c.timeFilter(args)
	case "timeFrom":
		return c.timeBound(name, args, c.in.From)
	case "timeTo":
		return c.timeBound(name, args, c.in.To)
	case "timeGroup":
		return c.timeGroup(args)
	}
	return errUnknownMacro("$__" + name)
}

func (c *compiler) timeFilter(args []string) error {
	if len(args) != 1 {
		return fmt.Errorf("$__timeFilter takes one column, as in $__timeFilter(created_at)")
	}
	col, err := checkColumn("timeFilter", args[0])
	if err != nil {
		return err
	}
	c.out.WriteString(col + " BETWEEN ")
	if err := c.bind("$__timeFilter", c.in.From.UTC()); err != nil {
		return err
	}
	c.out.WriteString(" AND ")
	return c.bind("$__timeFilter", c.in.To.UTC())
}

func (c *compiler) timeBound(name string, args []string, at time.Time) error {
	if len(args) != 0 {
		return fmt.Errorf("$__%s takes no arguments: write $__%s()", name, name)
	}
	return c.bind("$__"+name, at.UTC())
}

func (c *compiler) timeGroup(args []string) error {
	if len(args) != 2 {
		return fmt.Errorf("$__timeGroup takes a column and an interval, as in $__timeGroup(created_at, 5m)")
	}
	col, err := checkColumn("timeGroup", args[0])
	if err != nil {
		return err
	}
	seconds, err := c.intervalSeconds(args[1])
	if err != nil {
		return err
	}
	c.out.WriteString(c.dialect.timeGroup(col, seconds))
	return nil
}

// intervalSeconds reads a bucket size: $__interval or a count and unit
// (500ms, 30s, 5m, 1h, 1d, 1w). Buckets are whole seconds, at least one.
func (c *compiler) intervalSeconds(arg string) (int64, error) {
	var size time.Duration
	if arg == "$__interval" {
		if c.in.Interval <= 0 {
			return 0, fmt.Errorf("$__timeGroup uses $__interval, but the query has no interval")
		}
		size = c.in.Interval
	} else {
		m := duration.FindStringSubmatch(arg)
		if m == nil {
			return 0, fmt.Errorf("$__timeGroup interval %q must be $__interval or a number and unit, as in 5m", arg)
		}
		n, err := strconv.ParseInt(m[1], 10, 64)
		if err != nil {
			return 0, fmt.Errorf("$__timeGroup interval %q: %w", arg, err)
		}
		size = time.Duration(n) * units[m[2]]
	}
	return max(int64(size/time.Second), 1), nil
}

func checkColumn(macro, arg string) (string, error) {
	if !column.MatchString(arg) {
		return "", fmt.Errorf("$__%s needs a column name, not %q", macro, arg)
	}
	return arg, nil
}

func splitArgs(s string) []string {
	if strings.TrimSpace(s) == "" {
		return nil
	}
	parts := strings.Split(s, ",")
	for i, p := range parts {
		parts[i] = strings.TrimSpace(p)
	}
	return parts
}

func errUnknownMacro(s string) error {
	name := strings.TrimSuffix(macroStart.FindString(s), "(")
	if name == "" {
		name = "$__"
	}
	return fmt.Errorf("unknown macro %s: use %s", name, strings.Join(Macros, ", "))
}

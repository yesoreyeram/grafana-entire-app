package sqltemplate

import (
	"errors"
	"fmt"
	"strings"
	"time"
)

// Input is a template and everything its references and macros may use.
type Input struct {
	// Template is the query's SQL with ${name} references and $__ macros.
	Template string
	// From and To are the dashboard time range.
	From, To time.Time
	// Interval is the query's interval, used by $__timeGroup(col, $__interval).
	Interval time.Duration
	// Lookup resolves a reference that isn't a built-in time variable: a
	// query param or a connection field. It reports false for unknown names; an
	// error stops the compilation, such as a secret the manifest doesn't allow
	// in SQL (AUTH-FR-11).
	Lookup func(name string) (value any, known bool, err error)
}

// Statement is SQL with driver placeholders and the values they bind.
type Statement struct {
	SQL  string
	Args []any
}

// Compile turns a template into a statement for the dialect. Values are never
// written into the SQL: each ${name} becomes one placeholder per value.
func (d Dialect) Compile(in Input) (Statement, error) {
	c := &compiler{dialect: d, in: in, src: in.Template}
	for c.pos < len(c.src) {
		if err := c.step(); err != nil {
			return Statement{}, err
		}
	}
	return Statement{SQL: c.out.String(), Args: c.args}, nil
}

type compiler struct {
	dialect Dialect
	in      Input
	src     string
	pos     int
	out     strings.Builder
	args    []any
}

var errUnterminated = errors.New("the query has an unterminated quoted string, identifier or comment")

// step handles the token at pos: a reference, a macro, a literal or comment
// copied as it is, or one ordinary character.
func (c *compiler) step() error {
	rest := c.src[c.pos:]
	d := c.dialect
	switch {
	case strings.HasPrefix(rest, "${"):
		return c.reference()
	case strings.HasPrefix(rest, "$__"):
		return c.macro()
	case strings.HasPrefix(rest, "--"), d.hashComments && rest[0] == '#':
		c.lineComment()
		return nil
	case strings.HasPrefix(rest, "/*"):
		return c.blockComment()
	case rest[0] == '\'':
		return c.quoted('\'', d.backslashEscapes)
	case d.dollarQuotes && isEscapeStringStart(rest) && c.atWordStart():
		c.copy(1)
		return c.quoted('\'', true)
	case rest[0] == '"':
		return c.quoted('"', false)
	case d.backtickIdentifiers && rest[0] == '`':
		return c.quoted('`', false)
	case d.bracketIdentifiers && rest[0] == '[':
		return c.quoted(']', false)
	case d.dollarQuotes && dollarTag(rest) != "":
		return c.dollarQuoted(dollarTag(rest))
	case d.rawPlaceholder.MatchString(rest) && (rest[0] != '@' || c.atWordStart()):
		return fmt.Errorf("the query uses the driver placeholder %s: write ${param} instead, it is bound for you", d.rawPlaceholder.FindString(rest))
	default:
		c.copy(1)
		return nil
	}
}

func (c *compiler) copy(n int) {
	c.out.WriteString(c.src[c.pos : c.pos+n])
	c.pos += n
}

func (c *compiler) atWordStart() bool {
	return c.pos == 0 || !isWordByte(c.src[c.pos-1])
}

func isWordByte(b byte) bool {
	return b == '_' || b == '$' || b >= '0' && b <= '9' || b >= 'a' && b <= 'z' || b >= 'A' && b <= 'Z'
}

func isEscapeStringStart(s string) bool {
	return len(s) > 1 && (s[0] == 'E' || s[0] == 'e') && s[1] == '\''
}

// dollarTag returns the opening tag of a PostgreSQL dollar-quoted string
// ($$ or $tag$) at the start of s, or "".
func dollarTag(s string) string {
	if len(s) < 2 || s[0] != '$' {
		return ""
	}
	for i := 1; i < len(s); i++ {
		switch b := s[i]; {
		case b == '$':
			return s[:i+1]
		case b >= '0' && b <= '9' && i == 1, !isWordByte(b):
			return ""
		}
	}
	return ""
}

func (c *compiler) lineComment() {
	end := strings.IndexByte(c.src[c.pos:], '\n')
	if end < 0 {
		end = len(c.src) - c.pos
	}
	c.copy(end)
}

func (c *compiler) blockComment() error {
	depth := 0
	for i := c.pos; i+1 < len(c.src); i++ {
		switch c.src[i : i+2] {
		case "/*":
			if depth == 0 || c.dialect.nestedComments {
				depth++
			}
			i++
		case "*/":
			depth--
			i++
			if depth == 0 {
				c.copy(i + 1 - c.pos)
				return nil
			}
		}
	}
	return errUnterminated
}

// quoted copies a string literal or quoted identifier that ends with closer;
// a doubled closer (or a backslash, where it escapes) doesn't end it.
func (c *compiler) quoted(closer byte, backslash bool) error {
	for i := c.pos + 1; i < len(c.src); i++ {
		switch b := c.src[i]; {
		case backslash && b == '\\':
			i++
		case strings.HasPrefix(c.src[i:], "${"):
			return errQuotedReference(c.src[i:])
		case b == closer && i+1 < len(c.src) && c.src[i+1] == closer:
			i++
		case b == closer:
			c.copy(i + 1 - c.pos)
			return nil
		}
	}
	return errUnterminated
}

func (c *compiler) dollarQuoted(tag string) error {
	body := c.src[c.pos+len(tag):]
	end := strings.Index(body, tag)
	if end < 0 {
		return errUnterminated
	}
	if i := strings.Index(body[:end], "${"); i >= 0 {
		return errQuotedReference(body[i:])
	}
	c.copy(len(tag) + end + len(tag))
	return nil
}

func errQuotedReference(s string) error {
	ref := s
	if end := strings.IndexByte(s, '}'); end >= 0 {
		ref = s[:end+1]
	}
	return fmt.Errorf("%s is inside quotes: write it without quotes, its value is sent as a bound parameter", ref)
}

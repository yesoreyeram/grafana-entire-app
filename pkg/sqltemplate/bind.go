package sqltemplate

import (
	"fmt"
	"strings"
	"time"
	"unicode/utf8"
)

// reference binds the value of ${name}. A list becomes one placeholder per
// item, so `IN (${ids})` works; an empty list binds a single NULL, which
// matches nothing.
func (c *compiler) reference() error {
	end := strings.IndexByte(c.src[c.pos:], '}')
	if end < 0 {
		return fmt.Errorf("the query has an unclosed reference %s", excerpt(c.src[c.pos:]))
	}
	raw := c.src[c.pos : c.pos+end+1]
	name := strings.TrimSpace(raw[2 : len(raw)-1])
	value, err := c.resolve(name)
	if err != nil {
		return err
	}
	c.pos += end + 1
	return c.bindAll(raw, value)
}

func (c *compiler) resolve(name string) (any, error) {
	switch name {
	case "":
		return nil, fmt.Errorf("the query has an empty reference ${}")
	case "__from":
		return c.in.From.UTC(), nil
	case "__to":
		return c.in.To.UTC(), nil
	case "__from:ms":
		return c.in.From.UnixMilli(), nil
	case "__to:ms":
		return c.in.To.UnixMilli(), nil
	}
	if c.in.Lookup != nil {
		if v, ok, err := c.in.Lookup(name); ok || err != nil {
			return v, err
		}
	}
	return nil, fmt.Errorf("the query references ${%s}, which is not a param, a connection field or a time variable", name)
}

func (c *compiler) bindAll(ref string, value any) error {
	list, ok := value.([]any)
	if !ok {
		return c.bind(ref, value)
	}
	if len(list) == 0 {
		return c.bind(ref, nil)
	}
	for i, item := range list {
		if i > 0 {
			c.out.WriteString(", ")
		}
		if err := c.bind(ref, item); err != nil {
			return err
		}
	}
	return nil
}

// bind adds one scalar argument and writes its placeholder.
func (c *compiler) bind(ref string, value any) error {
	switch value.(type) {
	case nil, string, bool, float64, float32, int, int32, int64, time.Time:
	default:
		return fmt.Errorf("the value of %s is a %T, which can't be sent as a SQL parameter", ref, value)
	}
	c.args = append(c.args, value)
	c.out.WriteString(c.dialect.placeholder(len(c.args)))
	return nil
}

// excerpt shortens template text quoted in an error.
func excerpt(s string) string {
	limit := 24
	if len(s) <= limit {
		return s
	}
	for !utf8.RuneStart(s[limit]) {
		limit--
	}
	return s[:limit] + "…"
}

package manifest

import (
	"fmt"
	"strconv"
	"strings"
)

// Eval evaluates a small JSONPath subset: $, .key, ['key'], [n] and [*].
func Eval(path string, doc any) ([]any, error) {
	p := strings.TrimSpace(path)
	if p == "" {
		p = "$"
	}
	if !strings.HasPrefix(p, "$") {
		return nil, fmt.Errorf("path %q must start with $", path)
	}
	p = p[1:]
	cur := []any{doc}
	for len(p) > 0 {
		var key string
		var index *int
		wildcard := false
		switch p[0] {
		case '.':
			p = p[1:]
			end := strings.IndexAny(p, ".[")
			if end == -1 {
				end = len(p)
			}
			key, p = p[:end], p[end:]
			if key == "*" {
				wildcard = true
			}
		case '[':
			end := strings.Index(p, "]")
			if end == -1 {
				return nil, fmt.Errorf("path %q has an unclosed [", path)
			}
			inner := strings.Trim(strings.TrimSpace(p[1:end]), `'"`)
			p = p[end+1:]
			if inner == "*" {
				wildcard = true
			} else if n, err := strconv.Atoi(inner); err == nil {
				index = &n
			} else {
				key = inner
			}
		default:
			return nil, fmt.Errorf("path %q: unexpected %q", path, p[0])
		}
		var next []any
		for _, v := range cur {
			switch t := v.(type) {
			case []any:
				if wildcard {
					next = append(next, t...)
				} else if index != nil {
					i := *index
					if i < 0 {
						i += len(t)
					}
					if i >= 0 && i < len(t) {
						next = append(next, t[i])
					}
				}
			case map[string]any:
				if wildcard {
					for _, x := range t {
						next = append(next, x)
					}
				} else if x, ok := t[key]; ok && index == nil {
					next = append(next, x)
				}
			}
		}
		cur = next
	}
	return cur, nil
}

// EvalOne returns the first match, or nil.
func EvalOne(path string, doc any) any {
	vals, err := Eval(path, doc)
	if err != nil || len(vals) == 0 {
		return nil
	}
	return vals[0]
}

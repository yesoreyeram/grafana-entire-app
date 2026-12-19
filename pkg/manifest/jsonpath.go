package manifest

import (
	"fmt"
	"strconv"
	"strings"
)

// A path is a small JSONPath subset: $, .key, ['key'], [n] and [*]. An empty
// path is $. CheckPath and checkPath in src/shared/manifest.ts accept the same
// paths and word every error the same way (MAN-FR-21, MAN-NFR-02).

// pathSpace is the whitespace trimmed around a path and inside brackets: ASCII
// only, so Go and JavaScript trim the same characters.
const pathSpace = " \t\r\n"

// segment is one step of a parsed path.
type segment struct {
	key      string
	index    *int
	wildcard bool
}

// CheckPath reports whether path is a valid JSONPath of the supported subset.
func CheckPath(path string) error {
	_, err := parsePath(path)
	return err
}

// parsePath splits a path into its segments.
func parsePath(path string) ([]segment, error) {
	p := strings.Trim(path, pathSpace)
	if p == "" {
		return nil, nil
	}
	if !strings.HasPrefix(p, "$") {
		return nil, fmt.Errorf("path %s must start with $", quote(path))
	}
	p = p[1:]
	var segs []segment
	for len(p) > 0 {
		var seg segment
		var err error
		switch p[0] {
		case '.':
			seg, p, err = parseDotSegment(path, p[1:])
		case '[':
			seg, p, err = parseBracketSegment(path, p[1:])
		default:
			err = fmt.Errorf("path %s: expected . or [ at %s", quote(path), quote(p))
		}
		if err != nil {
			return nil, err
		}
		segs = append(segs, seg)
	}
	return segs, nil
}

// parseDotSegment reads the name after a dot, up to the next . or [.
func parseDotSegment(path, rest string) (segment, string, error) {
	end := strings.IndexAny(rest, ".[")
	if end == -1 {
		end = len(rest)
	}
	name := rest[:end]
	if name == "" {
		return segment{}, "", fmt.Errorf("path %s has an empty name after . (.. is not supported)", quote(path))
	}
	if name == "*" {
		return segment{wildcard: true}, rest[end:], nil
	}
	return segment{key: name}, rest[end:], nil
}

// parseBracketSegment reads ['key'], [n] or [*] after the opening bracket.
func parseBracketSegment(path, rest string) (segment, string, error) {
	end := strings.IndexByte(rest, ']')
	if end == -1 {
		return segment{}, "", fmt.Errorf("path %s has an unclosed [", quote(path))
	}
	inner := strings.Trim(strings.Trim(rest[:end], pathSpace), `'"`)
	rest = rest[end+1:]
	switch inner {
	case "":
		return segment{}, "", fmt.Errorf("path %s has an empty []", quote(path))
	case "*":
		return segment{wildcard: true}, rest, nil
	}
	if n, err := strconv.Atoi(inner); err == nil {
		return segment{index: &n}, rest, nil
	}
	return segment{key: inner}, rest, nil
}

// Eval evaluates path against doc and returns every match.
func Eval(path string, doc any) ([]any, error) {
	segs, err := parsePath(path)
	if err != nil {
		return nil, err
	}
	cur := []any{doc}
	for _, seg := range segs {
		var next []any
		for _, v := range cur {
			next = seg.apply(v, next)
		}
		cur = next
	}
	return cur, nil
}

// apply appends the values seg selects in v to out.
func (seg segment) apply(v any, out []any) []any {
	switch t := v.(type) {
	case []any:
		if seg.wildcard {
			return append(out, t...)
		}
		if seg.index != nil {
			i := *seg.index
			if i < 0 {
				i += len(t)
			}
			if i >= 0 && i < len(t) {
				out = append(out, t[i])
			}
		}
	case map[string]any:
		if seg.wildcard {
			for _, x := range t {
				out = append(out, x)
			}
		} else if x, ok := t[seg.key]; ok && seg.index == nil {
			out = append(out, x)
		}
	}
	return out
}

// EvalOne returns the first match, or nil.
func EvalOne(path string, doc any) any {
	vals, err := Eval(path, doc)
	if err != nil || len(vals) == 0 {
		return nil
	}
	return vals[0]
}

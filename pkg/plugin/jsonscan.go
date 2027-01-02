package plugin

import (
	"encoding/json"
	"errors"
	"strings"
)

// maxJSONDepth is how deep a preview follows nested JSON, counted across
// containers, JSON inside strings and URLs inside URLs.
const maxJSONDepth = 64

var (
	errJSONSyntax  = errors.New("invalid JSON")
	errJSONTooDeep = errors.New("JSON is nested too deeply")
)

type nodeKind int

const (
	nodeLiteral nodeKind = iota // true, false, null
	nodeNumber
	nodeString
	nodeObject
	nodeArray
	nodeRedacted // a number that redaction replaced, in part or whole
)

// jsonNode is a parsed JSON value that keeps what encoding/json drops: member
// order, duplicate keys, and the readable start of a document that breaks off.
type jsonNode struct {
	kind    nodeKind
	text    string       // a string's decoded value; a number or literal as written
	members []jsonMember // of an object
	items   []*jsonNode  // of an array
	open    bool         // the document broke off inside this container
}

type jsonMember struct {
	key   string
	value *jsonNode
}

// jsonScanner reads JSON that was already redacted, in which *** can stand
// where a number was. It returns what it read before an error, up to the last
// complete value.
type jsonScanner struct {
	s   string
	pos int
}

// scanJSON reads every value of a JSON document or stream (NDJSON); depth is
// how deep s itself is nested.
func scanJSON(s string, depth int) ([]*jsonNode, error) {
	p := jsonScanner{s: s}
	var values []*jsonNode
	for p.skipSpace(); p.pos < len(p.s); p.skipSpace() {
		v, err := p.value(depth)
		if v != nil {
			values = append(values, v)
		}
		if err != nil {
			return values, err
		}
	}
	return values, nil
}

// looksLikeJSON reports whether s starts like a JSON object, array or string,
// or like a stream of values that has one after leading primitives.
func looksLikeJSON(s string) bool {
	p := jsonScanner{s: s}
	for {
		p.skipSpace()
		switch p.peek() {
		case '{', '[', '"':
			return true
		}
		if _, err := p.primitive(); err != nil || p.pos == len(s) || !isJSONSpace(s[p.pos]) {
			return false
		}
	}
}

// isPrimitiveStream reports whether s is only numbers, true, false and null,
// which looksLikeJSON leaves to be read as text.
func isPrimitiveStream(s string) bool {
	values, err := scanJSON(s, 0)
	return err == nil && len(values) > 0
}

func (p *jsonScanner) value(depth int) (*jsonNode, error) {
	p.skipSpace()
	switch p.peek() {
	case '{':
		return p.object(depth)
	case '[':
		return p.array(depth)
	case '"':
		text, err := p.quoted()
		if err != nil {
			return nil, err
		}
		return &jsonNode{kind: nodeString, text: text}, nil
	default:
		return p.primitive()
	}
}

func (p *jsonScanner) object(depth int) (*jsonNode, error) {
	if depth >= maxJSONDepth {
		return nil, errJSONTooDeep
	}
	p.pos++
	n := &jsonNode{kind: nodeObject}
	if p.accept('}') {
		return n, nil
	}
	n.open = true
	for {
		if p.skipSpace(); p.peek() != '"' {
			return n, errJSONSyntax
		}
		key, err := p.quoted()
		if err != nil {
			return n, err
		}
		if !p.accept(':') {
			return n, errJSONSyntax
		}
		v, err := p.value(depth + 1)
		if v != nil {
			n.members = append(n.members, jsonMember{key, v})
		}
		if err != nil {
			return n, err
		}
		if p.accept('}') {
			n.open = false
			return n, nil
		}
		if !p.accept(',') {
			return n, errJSONSyntax
		}
	}
}

func (p *jsonScanner) array(depth int) (*jsonNode, error) {
	if depth >= maxJSONDepth {
		return nil, errJSONTooDeep
	}
	p.pos++
	n := &jsonNode{kind: nodeArray}
	if p.accept(']') {
		return n, nil
	}
	n.open = true
	for {
		v, err := p.value(depth + 1)
		if v != nil {
			n.items = append(n.items, v)
		}
		if err != nil {
			return n, err
		}
		if p.accept(']') {
			n.open = false
			return n, nil
		}
		if !p.accept(',') {
			return n, errJSONSyntax
		}
	}
}

// quoted reads a string literal and returns its decoded value.
func (p *jsonScanner) quoted() (string, error) {
	start := p.pos
	escaped := false
	for i := start + 1; i < len(p.s); i++ {
		switch c := p.s[i]; {
		case c == '\\':
			escaped = true
			i++
		case c < ' ':
			return "", errJSONSyntax
		case c == '"':
			p.pos = i + 1
			if !escaped {
				return p.s[start+1 : i], nil
			}
			var text string
			if json.Unmarshal([]byte(p.s[start:p.pos]), &text) != nil {
				return "", errJSONSyntax
			}
			return text, nil
		}
	}
	return "", errJSONSyntax
}

// primitive reads a number, true, false or null, or a number with *** in it.
func (p *jsonScanner) primitive() (*jsonNode, error) {
	end := p.pos
	for end < len(p.s) && !isJSONSpace(p.s[end]) && !strings.ContainsRune(`,:"{}[]`, rune(p.s[end])) {
		end++
	}
	token := p.s[p.pos:end]
	n := &jsonNode{text: token}
	switch {
	case token == "true", token == "false", token == "null":
		n.kind = nodeLiteral
	case json.Valid([]byte(token)):
		n.kind = nodeNumber
	case strings.Contains(token, masked) && strings.Trim(token, "0123456789+-.eE*") == "":
		n.kind = nodeRedacted
	default:
		return nil, errJSONSyntax
	}
	p.pos = end
	return n, nil
}

// accept skips white space and then c, if it is next.
func (p *jsonScanner) accept(c byte) bool {
	p.skipSpace()
	if p.peek() != c {
		return false
	}
	p.pos++
	return true
}

// peek returns the next byte, or 0 at the end.
func (p *jsonScanner) peek() byte {
	if p.pos >= len(p.s) {
		return 0
	}
	return p.s[p.pos]
}

func (p *jsonScanner) skipSpace() {
	for p.pos < len(p.s) && isJSONSpace(p.s[p.pos]) {
		p.pos++
	}
}

func isJSONSpace(c byte) bool {
	return c == ' ' || c == '\t' || c == '\n' || c == '\r'
}

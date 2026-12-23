package manifest

import (
	"fmt"
	"net/http"
	"sort"
	"strings"
)

// Methods a query or health request may use. Queries read data, so methods that
// change upstream state are refused (HTTP-FR-03).
var allowedMethods = map[string]bool{http.MethodGet: true, http.MethodPost: true}

// deniedHeaders can't be set by a manifest: they control routing, sessions,
// Grafana's own identity headers or the connection itself (SEC-FR-04).
var deniedHeaders = map[string]bool{
	"Host":                true,
	"Cookie":              true,
	"Content-Length":      true,
	"Connection":          true,
	"Keep-Alive":          true,
	"Proxy-Authenticate":  true,
	"Proxy-Authorization": true,
	"Proxy-Connection":    true,
	"Te":                  true,
	"Trailer":             true,
	"Transfer-Encoding":   true,
	"Upgrade":             true,
}

// MethodOrDefault returns the request method, upper-cased, defaulting to GET.
func (r *Request) MethodOrDefault() string {
	if r.Method == "" {
		return http.MethodGet
	}
	return strings.ToUpper(r.Method)
}

// CheckMethod reports a method other than GET or POST.
func CheckMethod(method string) error {
	if method == "" || allowedMethods[strings.ToUpper(method)] {
		return nil
	}
	return fmt.Errorf("method %s is not allowed: queries can only use GET or POST", quote(method))
}

// CheckHeader reports a header name a manifest may not set: one that is empty,
// not an HTTP token (RFC 9110, section 5.6.2) or reserved.
func CheckHeader(name string) error {
	if name == "" {
		return fmt.Errorf("header names can't be empty")
	}
	if !isToken(name) {
		return fmt.Errorf("header %s is not a valid header name: use letters, digits and !#$%%&'*+-.^_`|~", quote(name))
	}
	canonical := http.CanonicalHeaderKey(name)
	if deniedHeaders[canonical] || strings.HasPrefix(canonical, "X-Grafana-") {
		return fmt.Errorf("header %s can't be set by a manifest", quote(name))
	}
	return nil
}

// checkPathTemplate rejects request paths that would carry a query string or
// fragment (use request.query) or a full URL (the base URL comes from url).
func checkPathTemplate(path string) error {
	switch {
	case path != "" && !strings.HasPrefix(path, "/"):
		return fmt.Errorf("path %s must start with /", quote(path))
	case strings.ContainsAny(path, "?#"):
		return fmt.Errorf("path %s can't contain ? or #: put query parameters in request.query", quote(path))
	case strings.Contains(path, "\\"):
		return fmt.Errorf("path %s can't contain a backslash", quote(path))
	}
	for _, seg := range strings.Split(path, "/") {
		if seg == "." || seg == ".." {
			return fmt.Errorf("path %s can't contain . or .. segments", quote(path))
		}
	}
	return nil
}

// validateRequest checks one request template against the request rules.
func validateRequest(where string, r *Request) error {
	if err := CheckMethod(r.Method); err != nil {
		return fmt.Errorf("%s: %w", where, err)
	}
	if err := checkPathTemplate(r.Path); err != nil {
		return fmt.Errorf("%s: %w", where, err)
	}
	if err := checkBodyTemplate(r.Body); err != nil {
		return fmt.Errorf("%s: %w", where, err)
	}
	names := make([]string, 0, len(r.Headers))
	for name := range r.Headers {
		names = append(names, name)
	}
	sort.Strings(names) // deterministic: the same manifest always reports the same error
	for _, name := range names {
		if err := CheckHeader(name); err != nil {
			return fmt.Errorf("%s: %w", where, err)
		}
	}
	return nil
}

// validateRequests checks the health request and every query's request.
func (m *Manifest) validateRequests() error {
	if m.Health != nil {
		if err := validateRequest("health", m.Health); err != nil {
			return err
		}
	}
	for i := range m.Queries {
		q := &m.Queries[i]
		if err := validateRequest(fmt.Sprintf("query %s", quote(q.ID)), q.HTTPRequest()); err != nil {
			return err
		}
	}
	return nil
}

// isToken reports whether s is an HTTP token: visible ASCII except delimiters.
func isToken(s string) bool {
	for i := 0; i < len(s); i++ {
		if !isTokenByte(s[i]) {
			return false
		}
	}
	return s != ""
}

func isTokenByte(c byte) bool {
	switch {
	case c >= 'a' && c <= 'z', c >= 'A' && c <= 'Z', c >= '0' && c <= '9':
		return true
	default:
		return strings.IndexByte("!#$%&'*+-.^_`|~", c) >= 0
	}
}

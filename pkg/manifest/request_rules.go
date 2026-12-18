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
	return fmt.Errorf("method %q is not allowed: queries can only use GET or POST", method)
}

// CheckHeader reports a header name a manifest may not set.
func CheckHeader(name string) error {
	canonical := http.CanonicalHeaderKey(strings.TrimSpace(name))
	if canonical == "" {
		return fmt.Errorf("header names can't be empty")
	}
	if deniedHeaders[canonical] || strings.HasPrefix(canonical, "X-Grafana-") {
		return fmt.Errorf("header %q can't be set by a manifest", name)
	}
	return nil
}

// checkPathTemplate rejects request paths that would carry a query string or
// fragment (use request.query) or a full URL (the base URL comes from url).
func checkPathTemplate(path string) error {
	switch {
	case path != "" && !strings.HasPrefix(path, "/"):
		return fmt.Errorf("path %q must start with /", path)
	case strings.ContainsAny(path, "?#"):
		return fmt.Errorf("path %q can't contain ? or #: put query parameters in request.query", path)
	case strings.Contains(path, "\\"):
		return fmt.Errorf("path %q can't contain a backslash", path)
	}
	for _, seg := range strings.Split(path, "/") {
		if seg == "." || seg == ".." {
			return fmt.Errorf("path %q can't contain . or .. segments", path)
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
		if err := validateRequest(fmt.Sprintf("query %q", q.ID), &q.Request); err != nil {
			return err
		}
	}
	return nil
}

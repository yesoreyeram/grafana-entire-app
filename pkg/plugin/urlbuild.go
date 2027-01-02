package plugin

import (
	"errors"
	"fmt"
	"net/url"
	"strings"

	"github.com/yesoreyeram/grafana-entire-app/pkg/manifest"
)

// urlTemplateDenied are characters a connection value can't contribute to a
// template base URL: each could move the request to another host, user, path,
// query or fragment (SEC-FR-03). ":" stays allowed for host:port values; a
// colon anywhere else makes the URL invalid and the scheme is checked after.
const urlTemplateDenied = "/?#@\\%[] \t\r\n"

// basePosition is where values of a template base URL land.
var basePosition = manifest.Position{Kind: manifest.PositionBaseURL}

var errNoBaseURL = errors.New("set the URL in this connection's settings")

// baseURL resolves the base URL from the manifest's URL type and the connection.
func baseURL(m *manifest.Manifest, v vars) (*url.URL, error) {
	raw := v.settings.URL
	switch m.URLType() {
	case "static":
		raw = m.URL.Value
	case "template":
		if err := checkURLTemplateValues(m.URL.Value, v); err != nil {
			return nil, err
		}
		rendered, err := v.render(m.URL.Value, basePosition, nil)
		if err != nil {
			return nil, err
		}
		raw = rendered
	}
	base, err := url.Parse(strings.TrimSpace(raw))
	if err != nil || base.Host == "" {
		if m.URLType() == "input" {
			return nil, errNoBaseURL
		}
		return nil, fmt.Errorf("base URL %q is not valid: fill in the connection fields it uses", raw)
	}
	if base.Scheme != "http" && base.Scheme != "https" {
		return nil, fmt.Errorf("base URL scheme %q is not allowed: use http or https", base.Scheme)
	}
	base.Fragment, base.RawFragment = "", ""
	return base, nil
}

// checkURLTemplateValues rejects connection values that would change the
// structure of a template base URL instead of filling in a part of it.
// Errors name the field, never its value, which someone may have typed a
// secret into.
func checkURLTemplateValues(tmpl string, v vars) error {
	for _, m := range manifest.Placeholder.FindAllStringSubmatch(tmpl, -1) {
		value, err := v.lookup(m[1], basePosition)
		if err != nil {
			return err
		}
		if value == "" {
			return fmt.Errorf("fill in %s: the base URL needs it", m[1])
		}
		if strings.ContainsAny(value, urlTemplateDenied) {
			return fmt.Errorf("the value of %s can't be used in the base URL: it contains /, ?, #, @, \\, %%, brackets or spaces", m[1])
		}
	}
	return nil
}

// renderPath renders a request path template. Every value is encoded as data
// inside one path segment, so it can't add segments, a query or a fragment.
func renderPath(tmpl string, v vars) (string, error) {
	escaped, err := v.render(tmpl, manifest.Position{Kind: manifest.PositionPath}, url.PathEscape)
	if err != nil {
		return "", err
	}
	if err := checkSegments(escaped); err != nil {
		return "", err
	}
	return escaped, nil
}

// checkSegments rejects paths that could leave the base path (. and ..,
// literal or encoded, also inside a value with an encoded slash) and empty
// segments in the middle of the path, which usually mean a missing value.
func checkSegments(escaped string) error {
	segments := strings.Split(escaped, "/")
	for i, seg := range segments {
		decoded, err := url.PathUnescape(seg)
		if err != nil {
			return fmt.Errorf("request path is not valid: %w", err)
		}
		if seg == "" && i > 0 && i < len(segments)-1 {
			return errors.New("request path has an empty segment: fill in the parameters it uses")
		}
		for _, part := range strings.FieldsFunc(decoded, isPathSeparator) {
			if part == "." || part == ".." {
				return errors.New("request path can't contain . or .. segments")
			}
		}
	}
	return nil
}

func isPathSeparator(r rune) bool { return r == '/' || r == '\\' }

// joinPath appends an escaped request path to the base URL's path with exactly
// one slash between them. The result keeps encoded values encoded: a value
// "a/b" stays one segment "a%2Fb" and "a b" is sent as "a%20b".
func joinPath(base *url.URL, escaped string) (*url.URL, error) {
	u := *base
	if escaped == "" {
		return &u, nil
	}
	raw := strings.TrimRight(base.EscapedPath(), "/") + "/" + strings.TrimLeft(escaped, "/")
	decoded, err := url.PathUnescape(raw)
	if err != nil {
		return nil, fmt.Errorf("request path is not valid: %w", err)
	}
	u.Path, u.RawPath = decoded, raw
	return &u, nil
}

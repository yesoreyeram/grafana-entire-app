package manifest

import (
	"regexp"
	"slices"
	"strings"
)

// security adds a change that breaks nothing, but affects where credentials
// go or what requests may omit, so a publisher has to confirm it (AUTH-FR-16).
func (s *ChangeSummary) security(message string) {
	s.Security = append(s.Security, message)
}

// compareRequired flags an input that was required and no longer is: requests
// that were refused without it, such as one missing its tenant, now run.
func (s *ChangeSummary) compareRequired(subject string, prev, next Input) {
	if prev.Required && !next.Required {
		s.security(subject + " is no longer required: requests can run without a value for it")
	}
}

// compareAPIKey lists a change of the header or query parameter that carries
// the API key. A key in the query ends up in URLs and access logs.
func (s *ChangeSummary) compareAPIKey(prev, next *Auth) {
	if !slices.Contains(prev.Types, AuthAPIKey) || !slices.Contains(next.Types, AuthAPIKey) {
		return
	}
	from, to := prev.apiKeyPosition(), next.apiKeyPosition()
	if from.same(to) {
		return
	}
	message := "API key moved from " + from.String() + " to " + to.String()
	if to.Kind == PositionQuery {
		s.security(message + ": keys saved in connections will appear in URLs and access logs")
		return
	}
	s.Changes = append(s.Changes, message)
}

func (a *Auth) apiKeyPosition() Position {
	if a.APIKeyInQuery() {
		return Position{Kind: PositionQuery, Name: a.APIKeyName()}
	}
	return Position{Kind: PositionHeader, Name: a.APIKeyName()}
}

// same reports whether both name one position; header names ignore case.
func (p Position) same(other Position) bool {
	if p.Kind == PositionHeader && other.Kind == PositionHeader {
		return strings.EqualFold(p.Name, other.Name)
	}
	return p.Kind == other.Kind && p.Name == other.Name
}

// offersCredential reports whether connections of the manifest can hold a
// credential that its requests send.
func (m *Manifest) offersCredential() bool {
	if slices.ContainsFunc(m.Auth.Types, func(t string) bool { return t != AuthNone }) {
		return true
	}
	return slices.ContainsFunc(m.Connection.Fields, func(f Input) bool { return len(f.Placement.positions()) > 0 })
}

var (
	// destinationPart is a URL up to its query or fragment. A ? or # inside a
	// ${placeholder} belongs to the placeholder.
	destinationPart = regexp.MustCompile(`^(?:\$\{[^}]+\}|[^?#])*`)
	// defaultPort is a scheme's own port, written out.
	defaultPort = regexp.MustCompile(`^(?:(https://(?:\$\{[^}]+\}|[^/{}])*):443|(http://(?:\$\{[^}]+\}|[^/{}])*):80)(/|$)`)
)

// urlDestination is the part of a base URL, or of its template, that decides
// where requests go: scheme, host, effective port and path. It compares text,
// not rendered URLs, so spellings it doesn't recognize as equal are reported.
func urlDestination(value string) string {
	return defaultPort.ReplaceAllString(destinationPart.FindString(value), "${1}${2}${3}")
}

package plugin

import (
	"net/http"
	"net/textproto"
	"slices"
	"strings"
)

// An upstream can put an issued credential in any header value or name, so
// the response details show only parts that come from fixed lists (RFC 0014
// §6.3, SEC-INSP-04). Extending a list is a reviewed code change, never a
// setting.

// Why a header's value reads ***.
const (
	hiddenCredential = "credential"
	hiddenNotAllowed = "not_allowed"
)

// responseCredentials are the response headers that hand out or ask for
// credentials. They stay masked even if responseValues lists them.
var responseCredentials = headerSet(
	"Set-Cookie", "Set-Cookie2", "Authorization", "Proxy-Authorization", "WWW-Authenticate", "Proxy-Authenticate",
)

// responseNames are the headers shown by name only: that they are there helps
// debugging, but their numbers, dates and text are the upstream's choice.
var responseNames = headerSet(
	"Content-Length", "Content-Range", "Age", "Retry-After", "Date", "Expires", "Last-Modified", "Vary",
	"RateLimit", "RateLimit-Policy", "RateLimit-Limit", "RateLimit-Remaining", "RateLimit-Reset",
)

// headerRenderer returns what may be shown of a header's value, or false when
// the value has anything outside its vocabulary.
type headerRenderer func(value string) (string, bool)

// responseValues are the headers whose value is shown.
var responseValues = map[string]headerRenderer{
	"Content-Type":     renderMediaType,
	"Content-Encoding": vocabulary{words: []string{"gzip", "br", "deflate", "zstd", "compress", "identity"}, limit: 2}.render,
	"Accept-Ranges":    vocabulary{words: []string{"bytes", "none"}, limit: 1}.render,
	"Cache-Control": vocabulary{ // the response directives of RFC 9111
		words: []string{
			"max-age", "must-revalidate", "must-understand", "no-cache", "no-store", "no-transform",
			"private", "proxy-revalidate", "public", "s-maxage",
		},
		limit:         10,
		dropArguments: true,
	}.render,
}

func headerSet(names ...string) map[string]bool {
	set := make(map[string]bool, len(names))
	for _, name := range names {
		set[textproto.CanonicalMIMEHeaderKey(name)] = true
	}
	return set
}

// vocabulary is the closed set of words a list-valued header may show.
type vocabulary struct {
	words         []string
	limit         int  // most words in one value
	dropArguments bool // whether a word may have an argument, which is never shown
}

// render lists the words of value in the vocabulary's order, so neither their
// order nor their spelling carries anything the upstream chose.
func (v vocabulary) render(value string) (string, bool) {
	found := make(map[string]bool, v.limit)
	for item := range strings.SplitSeq(value, ",") {
		word := strings.ToLower(strings.TrimSpace(item))
		if v.dropArguments {
			word, _, _ = strings.Cut(word, "=")
		}
		if found[word] || len(found) == v.limit || !slices.Contains(v.words, word) {
			return "", false
		}
		found[word] = true
	}
	shown := slices.DeleteFunc(slices.Clone(v.words), func(word string) bool { return !found[word] })
	return strings.Join(shown, ", "), true
}

func renderMediaType(value string) (string, bool) {
	return safeMediaType(value), strings.TrimSpace(value) != ""
}

// summarizeResponseHeaders lists the response headers that may be named,
// sorted by name, and counts the others. credential names the headers that
// carry the connection's own credentials, which an upstream can echo.
func summarizeResponseHeaders(h http.Header, credential map[string]bool, redact redactFunc) (shown []headerSummary, others int) {
	names := make([]string, 0, len(h))
	for name := range h {
		names = append(names, name)
	}
	slices.Sort(names)
	for _, name := range names {
		canonical := textproto.CanonicalMIMEHeaderKey(name)
		render, hasValue := responseValues[canonical]
		summary := headerSummary{Name: redact(canonical), Value: masked}
		switch {
		case responseCredentials[canonical], credential[canonical]:
			summary.Hidden = hiddenCredential
		case hasValue:
			if value, ok := renderSingle(h[name], render); ok {
				summary.Value = redact(value)
			} else {
				summary.Hidden = hiddenNotAllowed
			}
		case responseNames[canonical]:
			summary.Hidden = hiddenNotAllowed
		default:
			others++
			continue
		}
		shown = append(shown, summary)
	}
	return shown, others
}

// renderSingle renders a header that was sent as one field line; how often a
// line repeats is the upstream's choice too.
func renderSingle(lines []string, render headerRenderer) (string, bool) {
	if len(lines) != 1 {
		return "", false
	}
	return render(lines[0])
}

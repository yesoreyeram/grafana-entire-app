package plugin

import (
	"net/url"
	"slices"
	"strings"

	"github.com/yesoreyeram/grafana-entire-app/pkg/manifest"
)

// secretForms lists every text a secret can appear as in a request, or in an
// upstream's echo of it: raw and in the encodings a request carries it in
// (query, path and JSON string). Empty values have no forms.
func secretForms(values []string) []string {
	forms := make([]string, 0, 4*len(values))
	for _, v := range values {
		if v != "" {
			forms = append(forms, v, url.QueryEscape(v), url.PathEscape(v), manifest.EscapeJSONString(v))
		}
	}
	slices.Sort(forms)
	return slices.Compact(forms)
}

// containsForm reports whether s contains any of the forms.
func containsForm(s string, forms []string) bool {
	return slices.ContainsFunc(forms, func(form string) bool { return strings.Contains(s, form) })
}

// span is the byte range [start, end) of one secret in a text.
type span struct{ start, end int }

// maskForms replaces every occurrence of the forms with ***. All of them are
// found in the original text before any is replaced, and overlapping ones
// become one ***, so replacing a secret can't hide another that contains or
// overlaps it and leave the rest of that one readable (AUTH-NFR-09).
func maskForms(s string, forms []string) string {
	spans := findForms(s, forms)
	if len(spans) == 0 {
		return s
	}
	var b strings.Builder
	end := 0
	for _, sp := range mergeOverlapping(spans) {
		b.WriteString(s[end:sp.start])
		b.WriteString(masked)
		end = sp.end
	}
	b.WriteString(s[end:])
	return b.String()
}

// findForms lists every occurrence of the forms in s, including those that
// overlap an earlier occurrence of the same form.
func findForms(s string, forms []string) []span {
	var spans []span
	for _, form := range forms {
		for from := 0; ; {
			i := strings.Index(s[from:], form)
			if i < 0 {
				break
			}
			start := from + i
			spans = append(spans, span{start, start + len(form)})
			from = start + 1
		}
	}
	return spans
}

// mergeOverlapping joins the spans that share at least one byte and returns
// them in text order. Spans that only touch stay separate.
func mergeOverlapping(spans []span) []span {
	slices.SortFunc(spans, func(a, b span) int { return a.start - b.start })
	merged := spans[:1]
	for _, sp := range spans[1:] {
		last := &merged[len(merged)-1]
		if sp.start < last.end {
			last.end = max(last.end, sp.end)
			continue
		}
		merged = append(merged, sp)
	}
	return merged
}

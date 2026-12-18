package manifest

import (
	"slices"
	"strings"
	"testing"
)

func TestReferences(t *testing.T) {
	tests := []struct {
		tmpl string
		want []string
	}{
		{"", []string{}},
		{"/plain", []string{}},
		{"/users/${id}", []string{"id"}},
		{"${a}-${config.b}/${__from:ms}", []string{"a", "config.b", "__from:ms"}},
		{"$id ${ } ${", []string{" "}},
	}
	for _, tt := range tests {
		t.Run(tt.tmpl, func(t *testing.T) {
			if got := References(tt.tmpl); !slices.Equal(got, tt.want) {
				t.Fatalf("References(%q) = %q, want %q", tt.tmpl, got, tt.want)
			}
		})
	}
}

func TestValidateReferences(t *testing.T) {
	base := func() Manifest {
		return Manifest{
			Name:       "m",
			Connection: Connection{Fields: []Input{{Key: "region"}}},
			Queries: []QueryType{{
				ID:     "q",
				Params: []Input{{Key: "id"}},
				Request: &Request{
					Path:    "/items/${id}",
					Query:   map[string]string{"from": "${__from}", "to": "${__to:ms}", "r": "${config.region}"},
					Headers: map[string]string{"X-Region": "${config.region}"},
					Body:    `{"id":"${id}","from":"${__from:ms}","to":"${__to}"}`,
				},
			}},
		}
	}
	tests := []struct {
		name   string
		mutate func(m *Manifest)
		err    string
	}{
		{"declared params, fields and built-ins", func(*Manifest) {}, ""},
		{"undeclared param in path", func(m *Manifest) { m.Queries[0].Request.Path = "/x/${nope}" }, `query "q": request.path: unknown reference ${nope}`},
		{"undeclared field in query value", func(m *Manifest) { m.Queries[0].Request.Query["r"] = "${config.zone}" }, `request.query.r: unknown reference ${config.zone}`},
		{"undeclared param in header", func(m *Manifest) { m.Queries[0].Request.Headers["X-Id"] = "${other}" }, `request.headers.X-Id: unknown reference ${other}`},
		{"undeclared param in body", func(m *Manifest) { m.Queries[0].Request.Body = "${x}" }, `request.body: unknown reference ${x}`},
		{"unknown built-in", func(m *Manifest) { m.Queries[0].Request.Path = "/${__now}" }, "unknown reference ${__now}"},
		{"param of another query", func(m *Manifest) {
			m.Queries = append(m.Queries, QueryType{ID: "r", Request: &Request{Path: "/r/${id}"}})
		}, `query "r": request.path: unknown reference ${id}`},
		{"first error in key order", func(m *Manifest) {
			m.Queries[0].Request.Query = map[string]string{"b": "${b}", "a": "${a}"}
		}, "request.query.a: unknown reference ${a}"},
		{"health uses fields and built-ins", func(m *Manifest) {
			m.Health = &Request{Path: "/health", Query: map[string]string{"r": "${config.region}", "t": "${__to}"}}
		}, ""},
		{"health can't use query params", func(m *Manifest) { m.Health = &Request{Path: "/h/${id}"} }, "health.path: unknown reference ${id}"},
		{"template URL with declared field", func(m *Manifest) {
			m.URL = &URL{Type: "template", Value: "https://${config.region}.example.com"}
		}, ""},
		{"template URL with undeclared field", func(m *Manifest) {
			m.URL = &URL{Type: "template", Value: "https://${config.stack}.example.com"}
		}, "url.value: unknown reference ${config.stack}"},
		{"template URL with built-in", func(m *Manifest) {
			m.URL = &URL{Type: "template", Value: "https://x.example.com/${__from}"}
		}, "url.value: unknown reference ${__from}: only ${config.<key>}"},
		{"static URL with a reference", func(m *Manifest) {
			m.URL = &URL{Type: "static", Value: "https://${config.region}.example.com"}
		}, "is only filled in when url.type is template"},
		{"input URL value is not rendered", func(m *Manifest) {
			m.URL = &URL{Type: "input", Placeholder: "https://${x}"}
		}, ""},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			m := base()
			tt.mutate(&m)
			err := m.validateReferences()
			switch {
			case tt.err == "" && err != nil:
				t.Fatalf("validateReferences() unexpected error: %v", err)
			case tt.err != "" && (err == nil || !strings.Contains(err.Error(), tt.err)):
				t.Fatalf("validateReferences() error = %v, want containing %q", err, tt.err)
			}
		})
	}
}

func FuzzReferences(f *testing.F) {
	for _, seed := range []string{"", "/a/${b}", "${config.x}${__to:ms}", "${", "${}}", "$${a}}"} {
		f.Add(seed)
	}
	f.Fuzz(func(t *testing.T, tmpl string) {
		for _, ref := range References(tmpl) {
			if ref == "" || strings.Contains(ref, "}") {
				t.Fatalf("References(%q) returned invalid ref %q", tmpl, ref)
			}
			if !strings.Contains(tmpl, "${"+ref+"}") {
				t.Fatalf("References(%q) returned %q, which is not in the template", tmpl, ref)
			}
		}
	})
}

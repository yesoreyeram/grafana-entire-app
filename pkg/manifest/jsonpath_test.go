package manifest

import (
	"encoding/json"
	"reflect"
	"testing"
)

func mustJSON(t *testing.T, s string) any {
	t.Helper()
	var v any
	if err := json.Unmarshal([]byte(s), &v); err != nil {
		t.Fatal(err)
	}
	return v
}

func TestEval(t *testing.T) {
	doc := mustJSON(t, `{"data":{"items":[{"id":1,"tags":["a","b"]},{"id":2,"tags":["c"]}]},"weird key":"x"}`)
	tests := []struct {
		path    string
		want    []any
		wantErr bool
	}{
		{path: "", want: []any{doc}},
		{path: "$", want: []any{doc}},
		{path: "$.data.items[0].id", want: []any{1.0}},
		{path: "$.data.items[*].id", want: []any{1.0, 2.0}},
		{path: "$['weird key']", want: []any{"x"}},
		{path: "$.data.items[1].tags[0]", want: []any{"c"}},
		{path: "$.missing", want: []any{}},
		{path: " $.data.items[ 1 ].id ", want: []any{2.0}},
		{path: "$.data.items[-1].id", want: []any{2.0}},
		{path: "$.data.items[5].id", want: []any{}},
		{path: "data", wantErr: true},
		{path: "$..id", wantErr: true},
		{path: "$[]", wantErr: true},
		{path: "$[0]id", wantErr: true},
	}
	for _, tt := range tests {
		t.Run(tt.path, func(t *testing.T) {
			got, err := Eval(tt.path, doc)
			if tt.wantErr {
				if err == nil {
					t.Fatalf("Eval(%q) expected error", tt.path)
				}
				return
			}
			if err != nil {
				t.Fatalf("Eval(%q) error: %v", tt.path, err)
			}
			if len(got) == 0 && len(tt.want) == 0 {
				return
			}
			if !reflect.DeepEqual(got, tt.want) {
				t.Errorf("Eval(%q) = %#v, want %#v", tt.path, got, tt.want)
			}
		})
	}
}

func TestEvalOne(t *testing.T) {
	doc := mustJSON(t, `{"a":[{"b":"first"},{"b":"second"}]}`)
	if got := EvalOne("$.a[*].b", doc); got != "first" {
		t.Errorf("EvalOne = %v, want first", got)
	}
	if got := EvalOne("$.nope", doc); got != nil {
		t.Errorf("EvalOne(missing) = %v, want nil", got)
	}
}

func TestCheckPath(t *testing.T) {
	tests := []struct {
		path string
		want string
	}{
		{path: ""},
		{path: " \t"},
		{path: "$"},
		{path: "$.a.b"},
		{path: "$.*"},
		{path: "$[*]"},
		{path: "$['a b'][\"c\"][0][-1]"},
		{path: "$[key]"},
		{path: "a", want: `path "a" must start with $`},
		{path: "$.", want: `path "$." has an empty name after . (.. is not supported)`},
		{path: "$..a", want: `path "$..a" has an empty name after . (.. is not supported)`},
		{path: "$.a[", want: `path "$.a[" has an unclosed [`},
		{path: "$[ '' ]", want: `path "$[ '' ]" has an empty []`},
		{path: "$[0]a", want: `path "$[0]a": expected . or [ at "a"`},
		{path: "$a", want: `path "$a": expected . or [ at "a"`},
	}
	for _, tt := range tests {
		t.Run(tt.path, func(t *testing.T) {
			got := ""
			if err := CheckPath(tt.path); err != nil {
				got = err.Error()
			}
			if got != tt.want {
				t.Errorf("CheckPath(%q) = %q, want %q", tt.path, got, tt.want)
			}
		})
	}
}

func TestValidateFramesNamesTheQueryAndField(t *testing.T) {
	m := &Manifest{Queries: []QueryType{
		{ID: "ok", Frame: Frame{Rows: "$.items", Fields: []Field{{Name: "id", Path: "$.id"}}}},
		{ID: "bad", Frame: Frame{Fields: []Field{{Name: "id", Path: "$.id"}, {Name: "x", Path: "x"}}}},
	}}
	want := `query "bad": frame.fields[1].path: path "x" must start with $`
	if err := m.validateFrames(); err == nil || err.Error() != want {
		t.Fatalf("validateFrames() = %v, want %q", err, want)
	}
}

func FuzzEval(f *testing.F) {
	for _, seed := range []string{"$", "$.a", "$['a'][0]", "$.a[*].b", "$[", "$.a[x]", "$..a", "$[]", "$[0]x"} {
		f.Add(seed)
	}
	doc := map[string]any{"a": []any{map[string]any{"b": 1.0}}}
	f.Fuzz(func(t *testing.T, path string) {
		_, evalErr := Eval(path, doc) // must never panic
		// The validator accepts exactly the paths the runtime can evaluate.
		if checkErr := CheckPath(path); (checkErr == nil) != (evalErr == nil) {
			t.Fatalf("CheckPath(%q) = %v but Eval error = %v", path, checkErr, evalErr)
		}
	})
}

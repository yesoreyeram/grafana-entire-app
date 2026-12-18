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
		{path: "data", wantErr: true},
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

func FuzzEval(f *testing.F) {
	for _, seed := range []string{"$", "$.a", "$['a'][0]", "$.a[*].b", "$[", "$.a[x]"} {
		f.Add(seed)
	}
	doc := map[string]any{"a": []any{map[string]any{"b": 1.0}}}
	f.Fuzz(func(_ *testing.T, path string) {
		_, _ = Eval(path, doc) // must never panic
	})
}

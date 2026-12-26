package manifest

import (
	"errors"
	"fmt"
	"slices"
	"strings"
)

// Input types (MAN-FR-03, MAN-FR-07). Connection fields and query params share
// most of them: a secret only makes sense for a connection, a multi-value input
// only for a query.
const (
	InputString      = "string"
	InputNumber      = "number"
	InputSelect      = "select"
	InputMultiSelect = "multiselect"
	InputSecret      = "secret"
)

var (
	connectionFieldTypes = []string{InputString, InputNumber, InputSelect, InputSecret}
	queryParamTypes      = []string{InputString, InputNumber, InputSelect, InputMultiSelect}
)

// TypeOrDefault returns the input type, defaulting to string.
func (in *Input) TypeOrDefault() string {
	if in.Type == "" {
		return InputString
	}
	return in.Type
}

// builtinPrefix marks the built-in references (${__from}, ${__to}, ...).
const builtinPrefix = "__"

// ReservedParamKey reports whether a query param key is reserved (SEC-FR-11):
// "config." names a connection field and "__" the built-in time range, so a
// param under such a key would shadow them. Manifests can't declare one and
// the runtime refuses a query that sets one.
func ReservedParamKey(key string) bool {
	return strings.HasPrefix(key, configPrefix) || strings.HasPrefix(key, builtinPrefix)
}

// validateInputs checks the connection fields and every query's params.
func (m *Manifest) validateInputs() error {
	if err := validateInputList("connection.fields", m.Connection.Fields, connectionFieldTypes); err != nil {
		return err
	}
	for i := range m.Queries {
		q := &m.Queries[i]
		where := fmt.Sprintf("query %s params", quote(q.ID))
		if err := validateInputList(where, q.Params, queryParamTypes); err != nil {
			return err
		}
		if err := validateParamKeys(where, q.Params); err != nil {
			return err
		}
	}
	return nil
}

// validateParamKeys refuses param keys reserved for connection fields and
// built-ins (SEC-FR-11).
func validateParamKeys(where string, params []Input) error {
	for i := range params {
		if ReservedParamKey(params[i].Key) {
			return fmt.Errorf("%s: key %s is reserved: param keys can't start with %s or %s",
				where, quote(params[i].Key), quote(configPrefix), quote(builtinPrefix))
		}
	}
	return nil
}

// validateInputList checks that keys are present and unique and that each
// input's type, default and options fit together.
func validateInputList(where string, inputs []Input, types []string) error {
	seen := make(map[string]bool, len(inputs))
	for i := range inputs {
		in := &inputs[i]
		if isBlank(in.Key) {
			return fmt.Errorf("%s: every input needs a key", where)
		}
		if seen[in.Key] {
			return fmt.Errorf("%s: key %s is used twice", where, quote(in.Key))
		}
		seen[in.Key] = true
		if err := validateInput(in, types); err != nil {
			return fmt.Errorf("%s: %s: %w", where, quote(in.Key), err)
		}
	}
	return nil
}

func validateInput(in *Input, types []string) error {
	t := in.TypeOrDefault()
	if !slices.Contains(types, t) {
		return fmt.Errorf("type %s is not supported: use %s", quote(in.Type), strings.Join(types, ", "))
	}
	if t == InputSecret && in.Default != nil {
		// A default would be stored in the manifest in plain text (AUTH-FR-03).
		return fmt.Errorf("a secret can't have a default")
	}
	if t == InputNumber {
		if err := in.checkNumberDefault(); err != nil {
			return err
		}
	}
	if (t == InputSelect || t == InputMultiSelect) && len(in.Options) > 0 {
		for _, d := range defaultValues(in.Default) {
			if !slices.Contains(in.Options, d) {
				return fmt.Errorf("default %s is not one of the options", quote(d))
			}
		}
	}
	return nil
}

// checkNumberDefault refuses a number input's default that isn't one number
// (MAN-FR-22): every query would otherwise fail the value check (MAN-FR-19).
// A JSON number or number text such as "10" is accepted, so stored manifests
// that run today keep running.
func (in *Input) checkNumberDefault() error {
	if _, isList := in.Default.([]any); isList {
		return errors.New("default must be one number, not a list")
	}
	if err := in.CheckValue(in.Default, false); err != nil {
		return fmt.Errorf("default %w", err)
	}
	return nil
}

// defaultValues lists a default as text: one value, or each value of a list.
func defaultValues(d any) []string {
	switch t := d.(type) {
	case nil:
		return nil
	case []any:
		out := make([]string, 0, len(t))
		for _, x := range t {
			out = append(out, formatValue(x))
		}
		return out
	default:
		return []string{formatValue(t)}
	}
}

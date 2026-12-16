package plugin

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"regexp"
	"strings"
	"unicode/utf8"

	"openqz/controller/pluginmodel"
)

var fieldName = regexp.MustCompile(`^[A-Za-z][A-Za-z0-9_.-]{0,63}$`)

// ConfigError names the field that failed validation for API callers.
type ConfigError struct {
	Field  string
	Reason string
}

func (e *ConfigError) Error() string { return fmt.Sprintf("%s: %s", e.Field, e.Reason) }

func fieldError(f pluginmodel.ConfigField, why string) error { return &ConfigError{f.Name, why} }

func ValidateConfigSchema(schema []pluginmodel.ConfigField) error {
	if len(schema) > 100 {
		return errors.New("config schema exceeds 100 items")
	}
	names := map[string]bool{}
	for _, f := range schema {
		if len(f.Label) > 256 || len(f.Info) > 4096 {
			return fieldError(f, "label or info is too long")
		}
		if f.ShowInfo != nil && *f.ShowInfo && strings.TrimSpace(f.Info) == "" {
			return fieldError(f, "show_info requires info text")
		}
		switch f.Type {
		case "section", "divider":
			if f.Name != "" || f.Required || len(f.Default) > 0 || f.Pattern != "" || f.MinLength != nil || f.MaxLength != nil || f.Minimum != nil || f.Maximum != nil || len(f.Options) > 0 {
				return fieldError(f, "layout items cannot declare data validation")
			}
			if f.Type == "section" && f.Label == "" {
				return errors.New("section requires a label")
			}
			continue
		case "text", "textarea", "number", "integer", "select", "switch", "password":
		default:
			return fieldError(f, "unknown form component")
		}
		if !fieldName.MatchString(f.Name) || names[f.Name] {
			return fieldError(f, "invalid or duplicate field name")
		}
		names[f.Name] = true
		text := f.Type == "text" || f.Type == "textarea" || f.Type == "password"
		numeric := f.Type == "number" || f.Type == "integer"
		if len(f.Pattern) > 512 || !text && (f.Pattern != "" || f.MinLength != nil || f.MaxLength != nil) || !numeric && (f.Minimum != nil || f.Maximum != nil) {
			return fieldError(f, "rule does not match field type")
		}
		if f.Pattern != "" {
			if _, err := regexp.Compile(f.Pattern); err != nil {
				return fieldError(f, "invalid regular expression (Go RE2)")
			}
		}
		if f.MinLength != nil && *f.MinLength < 0 || f.MaxLength != nil && *f.MaxLength < 0 || f.MinLength != nil && f.MaxLength != nil && *f.MinLength > *f.MaxLength {
			return fieldError(f, "invalid length range")
		}
		if f.Minimum != nil && f.Maximum != nil && *f.Minimum > *f.Maximum {
			return fieldError(f, "invalid numeric range")
		}
		if f.Type == "select" && (len(f.Options) == 0 || len(f.Options) > 100) || f.Type != "select" && len(f.Options) > 0 {
			return fieldError(f, "invalid choices")
		}
		options := map[string]bool{}
		for _, o := range f.Options {
			if o.Value == "" || len(o.Value) > 256 || o.Label == "" || len(o.Label) > 256 || options[o.Value] {
				return fieldError(f, "invalid or duplicate choice")
			}
			options[o.Value] = true
		}
		if len(f.Default) > 0 {
			if err := checkConfigField(f, f.Default); err != nil {
				return err
			}
		}
	}
	return nil
}

func checkConfigField(f pluginmodel.ConfigField, raw json.RawMessage) error {
	if bytes.Equal(bytes.TrimSpace(raw), []byte("null")) {
		return fieldError(f, "use a value of the declared type")
	}
	switch f.Type {
	case "text", "textarea", "password", "select":
		var s string
		if json.Unmarshal(raw, &s) != nil {
			return fieldError(f, "expected text")
		}
		if f.Required && strings.TrimSpace(s) == "" {
			return fieldError(f, "value is required")
		}
		if f.Type == "select" {
			for _, v := range f.Options {
				if s == v.Value {
					return nil
				}
			}
			return fieldError(f, "select a declared option")
		}
		n := utf8.RuneCountInString(s)
		if f.MinLength != nil && n < *f.MinLength {
			return fieldError(f, fmt.Sprintf("minimum length is %d", *f.MinLength))
		}
		if f.MaxLength != nil && n > *f.MaxLength {
			return fieldError(f, fmt.Sprintf("maximum length is %d", *f.MaxLength))
		}
		if f.Pattern != "" {
			ok, err := regexp.MatchString(f.Pattern, s)
			if err != nil || !ok {
				return fieldError(f, "value does not match "+f.Pattern)
			}
		}
	case "number", "integer":
		var n float64
		if f.Type == "integer" {
			var i int64
			if json.Unmarshal(raw, &i) != nil || i > 9007199254740991 || i < -9007199254740991 {
				return fieldError(f, "expected a safe integer")
			}
			n = float64(i)
		} else if json.Unmarshal(raw, &n) != nil {
			return fieldError(f, "expected a number")
		}
		if f.Minimum != nil && n < *f.Minimum {
			return fieldError(f, fmt.Sprintf("minimum is %g", *f.Minimum))
		}
		if f.Maximum != nil && n > *f.Maximum {
			return fieldError(f, fmt.Sprintf("maximum is %g", *f.Maximum))
		}
	case "switch":
		var b bool
		if json.Unmarshal(raw, &b) != nil {
			return fieldError(f, "expected true or false")
		}
	}
	return nil
}

// ApplyConfig supplies declared defaults and optionally checks writes. Existing
// extra keys are preserved for upgrades; each declared key follows its schema.
func ApplyConfig(schema []pluginmodel.ConfigField, data []byte, validate bool) (json.RawMessage, error) {
	var obj map[string]json.RawMessage
	if len(data) > 65536 || json.Unmarshal(data, &obj) != nil || obj == nil {
		return nil, errors.New("config must be a JSON object up to 64 KiB")
	}
	if len(schema) == 0 {
		return data, nil
	}
	for _, f := range schema {
		if f.Type == "section" || f.Type == "divider" {
			continue
		}
		raw, ok := obj[f.Name]
		if !ok && len(f.Default) != 0 {
			raw = f.Default
			obj[f.Name] = raw
			ok = true
		}
		if !validate {
			continue
		}
		if !ok {
			if f.Required {
				return nil, fieldError(f, "value is required")
			}
			continue
		}
		if err := checkConfigField(f, raw); err != nil {
			return nil, err
		}
	}
	out, err := json.Marshal(obj)
	if len(out) > 65536 {
		return nil, errors.New("config with defaults exceeds 64 KiB")
	}
	return out, err
}

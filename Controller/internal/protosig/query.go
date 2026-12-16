package protosig

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"math"
	"net/url"
	"strconv"

	"google.golang.org/protobuf/reflect/protoreflect"
)

// ValidateRequired checks that each contract-required field exists in a message.
// Contract names use the field names from the .proto file.
func ValidateRequired(message protoreflect.MessageDescriptor, required []string) error {
	seen := make(map[protoreflect.Name]bool, len(required))
	for _, name := range required {
		fieldName := protoreflect.Name(name)
		if seen[fieldName] {
			return fmt.Errorf("duplicate required Protobuf field %s", name)
		}
		seen[fieldName] = true
		if message.Fields().ByName(fieldName) == nil {
			return fmt.Errorf("unknown required Protobuf field %s", name)
		}
	}
	return nil
}

// QueryJSON maps URL query parameters to the ProtoJSON representation of a
// message. Scalar fields accept one value; repeated fields accept repeated keys.
func QueryJSON(message protoreflect.MessageDescriptor, values url.Values, required []string) ([]byte, error) {
	if err := ValidateRequired(message, required); err != nil {
		return nil, err
	}
	fields := make(map[string]json.RawMessage, len(values))
	seen := make(map[protoreflect.FieldNumber]bool, len(values))
	for key, input := range values {
		field := message.Fields().ByJSONName(key)
		if field == nil {
			field = message.Fields().ByName(protoreflect.Name(key))
		}
		if field == nil {
			return nil, fmt.Errorf("unknown Protobuf query parameter %s", key)
		}
		if seen[field.Number()] {
			return nil, fmt.Errorf("Protobuf field %s was supplied more than once", field.Name())
		}
		seen[field.Number()] = true
		if len(input) == 0 {
			return nil, fmt.Errorf("query parameter %s has no value", key)
		}
		var encoded json.RawMessage
		var err error
		switch {
		case field.IsMap():
			if len(input) != 1 {
				return nil, fmt.Errorf("map query parameter %s must be supplied once as JSON", key)
			}
			encoded = json.RawMessage(input[0])
			if !json.Valid(encoded) {
				return nil, fmt.Errorf("map query parameter %s must contain JSON", key)
			}
		case field.IsList():
			items := make([]json.RawMessage, 0, len(input))
			for _, value := range input {
				item, itemErr := queryScalar(field, value)
				if itemErr != nil {
					return nil, fmt.Errorf("query parameter %s: %w", key, itemErr)
				}
				items = append(items, item)
			}
			encoded, err = json.Marshal(items)
		default:
			if len(input) != 1 {
				return nil, fmt.Errorf("singular query parameter %s must be supplied once", key)
			}
			encoded, err = queryScalar(field, input[0])
		}
		if err != nil {
			return nil, fmt.Errorf("query parameter %s: %w", key, err)
		}
		fields[string(field.JSONName())] = encoded
	}
	data, err := json.Marshal(fields)
	if err != nil {
		return nil, err
	}
	if err := CheckJSONRequired(message, data, required); err != nil {
		return nil, err
	}
	return data, nil
}

func queryScalar(field protoreflect.FieldDescriptor, value string) (json.RawMessage, error) {
	switch field.Kind() {
	case protoreflect.BoolKind:
		if value != "true" && value != "false" {
			return nil, errors.New("expected true or false")
		}
		return json.RawMessage(value), nil
	case protoreflect.Int32Kind, protoreflect.Sint32Kind, protoreflect.Sfixed32Kind:
		n, err := strconv.ParseInt(value, 10, 32)
		return json.RawMessage(strconv.FormatInt(n, 10)), err
	case protoreflect.Uint32Kind, protoreflect.Fixed32Kind:
		n, err := strconv.ParseUint(value, 10, 32)
		return json.RawMessage(strconv.FormatUint(n, 10)), err
	case protoreflect.Int64Kind, protoreflect.Sint64Kind, protoreflect.Sfixed64Kind:
		n, err := strconv.ParseInt(value, 10, 64)
		if err != nil {
			return nil, err
		}
		return json.Marshal(strconv.FormatInt(n, 10))
	case protoreflect.Uint64Kind, protoreflect.Fixed64Kind:
		n, err := strconv.ParseUint(value, 10, 64)
		if err != nil {
			return nil, err
		}
		return json.Marshal(strconv.FormatUint(n, 10))
	case protoreflect.FloatKind, protoreflect.DoubleKind:
		bits := 64
		if field.Kind() == protoreflect.FloatKind {
			bits = 32
		}
		n, err := strconv.ParseFloat(value, bits)
		if err != nil {
			return nil, err
		}
		if math.IsNaN(n) {
			return json.Marshal("NaN")
		}
		if math.IsInf(n, 1) {
			return json.Marshal("Infinity")
		}
		if math.IsInf(n, -1) {
			return json.Marshal("-Infinity")
		}
		return json.RawMessage(strconv.FormatFloat(n, 'g', -1, bits)), nil
	case protoreflect.EnumKind:
		if field.Enum().Values().ByName(protoreflect.Name(value)) != nil {
			return json.Marshal(value)
		}
		n, err := strconv.ParseInt(value, 10, 32)
		if err != nil {
			return nil, fmt.Errorf("unknown enum value %q", value)
		}
		return json.RawMessage(strconv.FormatInt(n, 10)), nil
	case protoreflect.MessageKind, protoreflect.GroupKind:
		if !json.Valid([]byte(value)) {
			return nil, errors.New("message query value must contain JSON")
		}
		return json.RawMessage(bytes.Clone([]byte(value))), nil
	case protoreflect.StringKind, protoreflect.BytesKind:
		return json.Marshal(value)
	default:
		return nil, fmt.Errorf("unsupported Protobuf field kind %s", field.Kind())
	}
}

// Package protosig implements the schema fingerprint shared by the SDK and kernel.
package protosig

import (
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"slices"
	"strings"

	"google.golang.org/protobuf/encoding/protojson"
	"google.golang.org/protobuf/proto"
	"google.golang.org/protobuf/reflect/protodesc"
	"google.golang.org/protobuf/reflect/protoreflect"
	"google.golang.org/protobuf/types/descriptorpb"
	"google.golang.org/protobuf/types/dynamicpb"
)

func Digest(method protoreflect.MethodDescriptor) string {
	files := make(map[string]*descriptorpb.FileDescriptorProto)
	var visit func(protoreflect.FileDescriptor)
	visit = func(file protoreflect.FileDescriptor) {
		if files[file.Path()] != nil {
			return
		}
		f := protodesc.ToFileDescriptorProto(file)
		f.SourceCodeInfo = nil
		files[file.Path()] = f
		for i := 0; i < file.Imports().Len(); i++ {
			visit(file.Imports().Get(i).FileDescriptor)
		}
	}
	visit(method.ParentFile())
	set := new(descriptorpb.FileDescriptorSet)
	for _, file := range files {
		set.File = append(set.File, file)
	}
	slices.SortFunc(set.File, func(a, b *descriptorpb.FileDescriptorProto) int {
		return strings.Compare(a.GetName(), b.GetName())
	})
	data, err := (proto.MarshalOptions{Deterministic: true}).Marshal(set)
	if err != nil {
		return ""
	}
	digest := sha256.Sum256(data)
	return hex.EncodeToString(digest[:])
}

func CheckJSON(message protoreflect.MessageDescriptor, data []byte) error {
	return protojson.Unmarshal(data, dynamicpb.NewMessage(message))
}

func CheckJSONRequired(message protoreflect.MessageDescriptor, data []byte, required []string) error {
	if err := CheckJSON(message, data); err != nil {
		return err
	}
	if len(required) == 0 {
		return nil
	}
	var fields map[string]json.RawMessage
	if err := json.Unmarshal(data, &fields); err != nil || fields == nil {
		return errors.New("Protobuf input must be a JSON object")
	}
	if err := ValidateRequired(message, required); err != nil {
		return err
	}
	for _, name := range required {
		field := message.Fields().ByName(protoreflect.Name(name))
		jsonName, fieldName := string(field.JSONName()), string(field.Name())
		raw, ok := fields[jsonName]
		if jsonName != fieldName {
			if alias, exists := fields[fieldName]; exists {
				if ok {
					return fmt.Errorf("Protobuf field %s was supplied more than once", name)
				}
				raw, ok = alias, true
			}
		}
		if !ok || bytes.Equal(bytes.TrimSpace(raw), []byte("null")) {
			return fmt.Errorf("required Protobuf field %s is missing", name)
		}
	}
	return nil
}

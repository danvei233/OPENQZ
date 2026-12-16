package sdk

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"mime"
	"net/http"
	"reflect"

	"github.com/gin-gonic/gin"
	"google.golang.org/protobuf/encoding/protojson"
	"google.golang.org/protobuf/proto"
	"google.golang.org/protobuf/reflect/protoreflect"

	"openqz/controller/internal/protosig"
)

// ProtoSignature identifies a unary RPC and the exact descriptor it was built against.
type ProtoSignature struct {
	Method string `json:"method"`
	SHA256 string `json:"sha256"`
}

func Signature(method protoreflect.MethodDescriptor) ProtoSignature {
	return ProtoSignature{Method: string(method.FullName()), SHA256: protosig.Digest(method)}
}

func verifyProto(key string, expected *ProtoSignature, registered map[string]ProtoSignature) error {
	actual, typed := registered[key]
	if expected == nil && !typed || expected != nil && typed && *expected == actual {
		return nil
	}
	return fmt.Errorf("%s: Protobuf declaration and typed SDK registration differ", key)
}

func verifyRouteProto(key string, expected Route, registered map[string]protoRouteBinding) error {
	actual, typed := registered[key]
	if expected.Proto == nil {
		if typed || expected.InputLocation != "" || len(expected.RequiredFields) != 0 {
			return fmt.Errorf("%s: Protobuf declaration and typed SDK registration differ", key)
		}
		return nil
	}
	if !typed || actual.signature != *expected.Proto {
		return fmt.Errorf("%s: Protobuf declaration and typed SDK registration differ", key)
	}
	if len(expected.RequiredFields) != 0 {
		return fmt.Errorf("%s: required fields belong to the Interface contract", key)
	}
	location := expected.InputLocation
	if location == "" {
		location = "body"
	}
	registeredLocation := actual.inputLocation
	if registeredLocation == "" {
		registeredLocation = "body"
	}
	if location != registeredLocation {
		return fmt.Errorf("%s: Protobuf input rules differ from the manifest", key)
	}
	return nil
}

func checkMessages(method protoreflect.MethodDescriptor, in, out proto.Message) error {
	if method == nil || method.IsStreamingClient() || method.IsStreamingServer() {
		return errors.New("expected a unary Protobuf method")
	}
	if in == nil || out == nil || in.ProtoReflect().Descriptor() != method.Input() || out.ProtoReflect().Descriptor() != method.Output() {
		return fmt.Errorf("message types must match %s", method.FullName())
	}
	return nil
}

func typedHandler[I, O proto.Message](method protoreflect.MethodDescriptor, fn func(context.Context, I) (O, error)) (Handler, error) {
	inputType := reflect.TypeFor[I]()
	outputType := reflect.TypeFor[O]()
	if fn == nil || inputType.Kind() != reflect.Pointer || outputType.Kind() != reflect.Pointer {
		return nil, errors.New("expected a typed handler with generated Protobuf message pointers")
	}
	in := reflect.New(inputType.Elem()).Interface().(I)
	out := reflect.New(outputType.Elem()).Interface().(O)
	if err := checkMessages(method, in, out); err != nil {
		return nil, err
	}
	return func(ctx context.Context, raw json.RawMessage) (any, error) {
		req := in.ProtoReflect().New().Interface().(I)
		if err := protojson.Unmarshal(raw, req); err != nil {
			return nil, fmt.Errorf("invalid Protobuf request: %w", err)
		}
		res, err := fn(ctx, req)
		if err != nil {
			return nil, err
		}
		if !res.ProtoReflect().IsValid() {
			return nil, errors.New("Protobuf handler returned a nil response")
		}
		data, err := protojson.Marshal(res)
		return json.RawMessage(data), err
	}, nil
}

// RegisterProtoFunc binds a unary function to its generated message types.
func RegisterProtoFunc[I, O proto.Message](a *App, name string, method protoreflect.MethodDescriptor, fn func(context.Context, I) (O, error)) error {
	handler, err := typedHandler(method, fn)
	if err != nil {
		return err
	}
	signature := Signature(method)
	return a.registerFunc(name, handler, &signature)
}

// HandleProto binds a JSON POST body to the generated request and response.
func HandleProto[I, O proto.Message](a *App, path string, method protoreflect.MethodDescriptor, fn func(context.Context, I) (O, error)) error {
	return HandleProtoWithOptions(a, http.MethodPost, path, method, ProtoRouteOptions{InputLocation: "body"}, fn)
}

// ProtoRouteOptions describes how a typed HTTP route receives its request.
type ProtoRouteOptions struct {
	InputLocation string
}

// HandleProtoWithOptions registers a typed HTTP route using either its JSON
// body or URL query as the Protobuf input.
func HandleProtoWithOptions[I, O proto.Message](a *App, httpMethod, path string, method protoreflect.MethodDescriptor, options ProtoRouteOptions, fn func(context.Context, I) (O, error)) error {
	location := options.InputLocation
	if location == "" {
		location = "body"
	}
	if location != "body" && location != "query" {
		return errors.New("Protobuf input location must be body or query")
	}
	if location == "body" && httpMethod != http.MethodPost {
		return errors.New("Protobuf body binding requires a POST route")
	}
	if method == nil {
		return errors.New("Protobuf method required")
	}
	handler, err := typedHandler(method, fn)
	if err != nil {
		return err
	}
	signature := Signature(method)
	return a.handle(httpMethod, path, func(c *gin.Context) {
		var body []byte
		var requestErr error
		if location == "query" {
			body, requestErr = protosig.QueryJSON(method.Input(), c.Request.URL.Query(), nil)
		} else {
			contentType, _, _ := mime.ParseMediaType(c.GetHeader("Content-Type"))
			if contentType != "application/json" {
				c.Status(http.StatusUnsupportedMediaType)
				return
			}
			body, requestErr = io.ReadAll(http.MaxBytesReader(c.Writer, c.Request.Body, 2<<20))
			if requestErr != nil {
				c.Status(http.StatusRequestEntityTooLarge)
				return
			}
			requestErr = protosig.CheckJSON(method.Input(), body)
		}
		if requestErr != nil {
			c.JSON(http.StatusBadRequest, gin.H{"error": "invalid Protobuf request"})
			return
		}
		reply, err := handler(c.Request.Context(), body)
		if err != nil {
			c.JSON(http.StatusInternalServerError, gin.H{"error": "Protobuf handler failed"})
			return
		}
		c.Data(http.StatusOK, "application/json", reply.(json.RawMessage))
	}, &signature, location)
}

// HandleProtoQuery registers a typed HTTP route whose Protobuf request fields
// come from URL query parameters.
func HandleProtoQuery[I, O proto.Message](a *App, httpMethod, path string, method protoreflect.MethodDescriptor, fn func(context.Context, I) (O, error)) error {
	return HandleProtoWithOptions(a, httpMethod, path, method, ProtoRouteOptions{
		InputLocation: "query",
	}, fn)
}

// CallProto encodes and decodes a function call using its Protobuf message types.
func (a *App) CallProto(ctx context.Context, pkg, name string, method protoreflect.MethodDescriptor, in, out proto.Message) error {
	if err := checkMessages(method, in, out); err != nil {
		return err
	}
	if !in.ProtoReflect().IsValid() || !out.ProtoReflect().IsValid() {
		return errors.New("Protobuf request and response must be non-nil")
	}
	data, err := protojson.Marshal(in)
	if err != nil {
		return err
	}
	var result json.RawMessage
	err = remote(ctx, "call", map[string]any{"package": pkg, "function": name, "input": json.RawMessage(data), "proto": Signature(method)}, &result)
	if err != nil {
		return err
	}
	return protojson.Unmarshal(result, out)
}

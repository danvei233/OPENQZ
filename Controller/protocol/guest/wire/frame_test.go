package wire

import (
	"bytes"
	"errors"
	"io"
	"testing"

	"google.golang.org/protobuf/types/known/wrapperspb"
)

func TestFramesReadConsecutiveMessages(t *testing.T) {
	frames, err := NewFrames(MaxFrameBytes)
	if err != nil {
		t.Fatal(err)
	}
	var data bytes.Buffer
	want := []string{"status", "healthy"}
	for _, text := range want {
		if err := frames.Write(&data, wrapperspb.String(text)); err != nil {
			t.Fatal(err)
		}
	}
	for _, text := range want {
		var got wrapperspb.StringValue
		if err := frames.Read(&data, &got); err != nil || got.GetValue() != text {
			t.Fatalf("read %q, error %v; want %q", got.GetValue(), err, text)
		}
	}
	if err := frames.Read(&data, new(wrapperspb.StringValue)); !errors.Is(err, io.EOF) {
		t.Fatalf("expected clean end of stream, got %v", err)
	}
}

func TestBadFrameLengthIsRejectedBeforePayload(t *testing.T) {
	frames, err := NewFrames(16)
	if err != nil {
		t.Fatal(err)
	}
	for _, length := range [][]byte{{0, 0, 0, 0}, {0xff, 0xff, 0xff, 0xff}} {
		input := bytes.NewReader(append(length, 0xaa))
		if err := frames.Read(input, new(wrapperspb.StringValue)); !errors.Is(err, ErrFrameSize) || input.Len() != 1 {
			t.Fatalf("invalid length consumed a payload or returned the wrong error: %v", err)
		}
	}
	var output bytes.Buffer
	if err := frames.Write(&output, wrapperspb.Bytes(make([]byte, 17))); !errors.Is(err, ErrFrameSize) || output.Len() != 0 {
		t.Fatalf("overlong message wrote bytes or returned the wrong error: %v", err)
	}
	truncated := bytes.NewReader([]byte{0, 0, 0, 2})
	if err := frames.Read(truncated, new(wrapperspb.StringValue)); !errors.Is(err, io.ErrUnexpectedEOF) {
		t.Fatalf("expected truncated frame, got %v", err)
	}
}

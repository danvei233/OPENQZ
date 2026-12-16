// Package wire implements the bounded framing shared by the Guest control
// and file channels.
package wire

import (
	"encoding/binary"
	"errors"
	"fmt"
	"io"

	"google.golang.org/protobuf/proto"
)

const MaxFrameBytes = 256 * 1024

var ErrFrameSize = errors.New("invalid guest frame size")

// Frames encode a nonempty Protobuf message prefixed by a uint32 length in
// network byte order. A failed read or write retires the connection; a caller
// must never attempt to resume parsing in the middle of a frame.
type Frames struct {
	limit uint32
}

// NewFrames allows the handshake to negotiate a smaller limit.
func NewFrames(limit uint32) (Frames, error) {
	if limit == 0 || limit > MaxFrameBytes {
		return Frames{}, fmt.Errorf("%w: limit %d", ErrFrameSize, limit)
	}
	return Frames{limit: limit}, nil
}

func (f Frames) Read(r io.Reader, message proto.Message) error {
	var header [4]byte
	if _, err := io.ReadFull(r, header[:]); err != nil {
		return err
	}
	n := binary.BigEndian.Uint32(header[:])
	if n == 0 || n > f.limit {
		return fmt.Errorf("%w: payload %d exceeds limit %d or is empty", ErrFrameSize, n, f.limit)
	}
	payload := make([]byte, int(n))
	if _, err := io.ReadFull(r, payload); err != nil {
		if errors.Is(err, io.EOF) {
			return io.ErrUnexpectedEOF
		}
		return err
	}
	return (proto.UnmarshalOptions{RecursionLimit: 64}).Unmarshal(payload, message)
}

func (f Frames) Write(w io.Writer, message proto.Message) error {
	n := proto.Size(message)
	if n == 0 || n > int(f.limit) {
		return fmt.Errorf("%w: payload %d, expected 1–%d", ErrFrameSize, n, f.limit)
	}
	payload, err := proto.Marshal(message)
	if err != nil {
		return err
	}
	if len(payload) == 0 || len(payload) > int(f.limit) {
		return fmt.Errorf("%w: encoded payload %d, expected 1–%d", ErrFrameSize, len(payload), f.limit)
	}
	var header [4]byte
	binary.BigEndian.PutUint32(header[:], uint32(len(payload)))
	if err := write(w, header[:]); err != nil {
		return err
	}
	return write(w, payload)
}

func write(w io.Writer, data []byte) error {
	n, err := w.Write(data)
	if err == nil && n != len(data) {
		return io.ErrShortWrite
	}
	return err
}

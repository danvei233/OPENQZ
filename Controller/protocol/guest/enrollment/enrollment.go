// Package enrollment defines the bounded native-channel Guest identity exchange.
package enrollment

import (
	"bytes"
	"encoding/binary"
	"encoding/json"
	"errors"
	"fmt"
	"io"
)

const MaxMessageSize = 128 << 10

type Request struct {
	CSR []byte `json:"csr"`
}

type Response struct {
	Certificate        []byte `json:"certificate"`
	CACertificate      []byte `json:"caCertificate"`
	SigningCertificate []byte `json:"signingCertificate,omitempty"`
	HostCertificate    []byte `json:"hostCertificate"`
	HostName           string `json:"hostName"`
	Error              string `json:"error,omitempty"`
}

func Write(w io.Writer, message any) error {
	data, err := json.Marshal(message)
	if err != nil {
		return err
	}
	if len(data) == 0 || len(data) > MaxMessageSize {
		return errors.New("enrollment message exceeds size limit")
	}
	var size [4]byte
	binary.BigEndian.PutUint32(size[:], uint32(len(data)))
	if err := writeAll(w, size[:]); err != nil {
		return err
	}
	return writeAll(w, data)
}

func writeAll(w io.Writer, data []byte) error {
	for len(data) > 0 {
		n, err := w.Write(data)
		if err != nil {
			return err
		}
		if n == 0 {
			return io.ErrShortWrite
		}
		data = data[n:]
	}
	return nil
}

func Read(r io.Reader, message any) error {
	var size [4]byte
	if _, err := io.ReadFull(r, size[:]); err != nil {
		return err
	}
	n := binary.BigEndian.Uint32(size[:])
	if n == 0 || n > MaxMessageSize {
		return fmt.Errorf("invalid enrollment message size %d", n)
	}
	var data bytes.Buffer
	if _, err := io.CopyN(&data, r, int64(n)); err != nil {
		return err
	}
	if err := json.Unmarshal(data.Bytes(), message); err != nil {
		return fmt.Errorf("decode enrollment message: %w", err)
	}
	return nil
}

package operations

import (
	"bytes"
	"context"
	"io"
	"testing"
	"time"

	guestv1 "openqz/guest-protocol/v1"
)

func TestSlowTerminalKeepsOutputAndReleasesBlockedWriter(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	p := newRecord(1, "", true)
	p.space, p.stopRead = make(chan struct{}, 1), ctx.Done()
	w := p.writer(guestv1.StreamData_KIND_TERMINAL)
	input := bytes.Repeat([]byte("terminal-测试\r\n"), 160000)
	done := make(chan error, 1)
	go func() {
		for pos := 0; pos < len(input); pos += 97 {
			if _, err := w.Write(input[pos:min(pos+97, len(input))]); err != nil {
				done <- err
				return
			}
		}
		done <- nil
	}()
	var cursor, output []byte
	for len(output) < len(input) {
		if ctx.Err() != nil {
			t.Fatal("terminal stalled", len(output))
		}
		batch, err := p.output(cursor)
		if err != nil || batch.Truncated {
			t.Fatal("terminal gap", err)
		}
		for _, chunk := range batch.Chunks {
			if chunk.Offset != uint64(len(output)) {
				t.Fatal("offset mismatch")
			}
			output = append(output, chunk.Data...)
		}
		cursor = batch.NextCursor
		time.Sleep(time.Millisecond)
	}
	if err := <-done; err != nil || !bytes.Equal(input, output) {
		t.Fatal("terminal contents changed", err)
	}
	go func() { _, err := w.Write(input); done <- err }()
	cancel()
	select {
	case err := <-done:
		if err != io.ErrClosedPipe {
			t.Fatal(err)
		}
	case <-time.After(time.Second):
		t.Fatal("writer blocked after close")
	}
}

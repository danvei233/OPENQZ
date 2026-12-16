package operations

import (
	"context"
	"encoding/binary"
	"errors"
	"io"
	"sync"
	"time"

	guestv1 "openqz/guest-protocol/v1"
)

const (
	ChunkBytes = 16 * 1024
	keepChunks = 64
	inputSlots = 8
)

type process interface {
	wait() (int32, error)
	kill() error
}

type terminal interface {
	process
	io.ReadWriteCloser
	resize(rows, cols uint16) error
}

type processRecord struct {
	mu       sync.Mutex
	owner    string
	status   guestv1.ProcessStatus
	stdin    chan inputPacket
	inputEnd bool
	inputPos uint64
	inputErr error
	offsets  map[guestv1.StreamData_Kind]uint64
	chunks   [keepChunks]*guestv1.StreamData
	next     uint64
	// Terminal output is a single-consumer stream. Keep returned chunks
	// immutable until the reader acknowledges them with the next cursor.
	published uint64
	acked     uint64
	space     chan struct{}
	stopRead  <-chan struct{}
	done      chan struct{}
	cancel    context.CancelFunc
	term      terminal
}

type inputPacket struct {
	body []byte
	end  bool
}

func newRecord(id uint32, requestID string, input bool) *processRecord {
	p := &processRecord{
		status: guestv1.ProcessStatus{
			ProcessId: formatID(id), RequestId: requestID, State: "running",
			StartedUnixMillis: uint64(time.Now().UnixMilli()), StreamId: &id,
		},
		offsets: make(map[guestv1.StreamData_Kind]uint64),
		done:    make(chan struct{}),
	}
	if input {
		p.stdin = make(chan inputPacket, inputSlots)
	}
	return p
}

func (p *processRecord) writer(kind guestv1.StreamData_Kind) io.Writer {
	return outputWriter{record: p, kind: kind}
}

type outputWriter struct {
	record *processRecord
	kind   guestv1.StreamData_Kind
}

func (w outputWriter) Write(data []byte) (int, error) {
	p := w.record
	p.mu.Lock()
	defer p.mu.Unlock()
	n := len(data)
	for len(data) > 0 {
		if p.space != nil {
			if p.next > p.published {
				tail := p.chunks[(p.next-1)%keepChunks]
				size := min(len(data), ChunkBytes-len(tail.Data))
				if size > 0 {
					tail.Data = append(tail.Data, data[:size]...)
					p.offsets[w.kind] += uint64(size)
					data = data[size:]
					continue
				}
			}
			for p.next-p.acked >= keepChunks {
				p.mu.Unlock()
				select {
				case <-p.space:
				case <-p.stopRead:
					p.mu.Lock()
					return n - len(data), io.ErrClosedPipe
				}
				p.mu.Lock()
			}
		}
		size := min(len(data), ChunkBytes)
		p.chunks[p.next%keepChunks] = &guestv1.StreamData{
			StreamId: p.status.GetStreamId(), Kind: w.kind, Offset: p.offsets[w.kind], Data: append([]byte(nil), data[:size]...),
		}
		p.next++
		p.offsets[w.kind] += uint64(size)
		data = data[size:]
	}
	return n, nil
}

func (p *processRecord) output(cursor []byte) (*guestv1.OutputBatch, error) {
	from, err := decodeCursor(cursor)
	if err != nil {
		return nil, err
	}
	p.mu.Lock()
	defer p.mu.Unlock()
	if from > p.next {
		return nil, errors.New("output cursor is beyond the current end")
	}
	if p.space != nil && from > p.acked {
		if from > p.published {
			return nil, errors.New("terminal cursor skips unread output")
		}
		p.acked = from
		select {
		case p.space <- struct{}{}:
		default:
		}
	}
	first := p.next - min(p.next, keepChunks)
	out := &guestv1.OutputBatch{Truncated: from < first}
	from = max(first, from)
	for len(out.Chunks) < 8 && from < p.next {
		out.Chunks = append(out.Chunks, p.chunks[from%keepChunks])
		from++
	}
	out.NextCursor = encodeCursor(from)
	p.published = max(p.published, from)
	out.Complete = from == p.next && p.status.State != "running"
	return out, nil
}

func decodeCursor(b []byte) (uint64, error) {
	if len(b) == 0 {
		return 0, nil
	}
	if len(b) != 8 {
		return 0, errors.New("invalid cursor")
	}
	return binary.BigEndian.Uint64(b), nil
}

func encodeCursor(value uint64) []byte { return binary.BigEndian.AppendUint64(nil, value) }

func (p *processRecord) enqueue(data *guestv1.StreamData) *guestv1.Error {
	p.mu.Lock()
	defer p.mu.Unlock()
	// A child may exit after reading its last bytes, before the host sends
	// the separate empty EOF frame. Those bytes were already acknowledged.
	if data.GetKind() == guestv1.StreamData_KIND_STDIN && data.GetEndOfStream() &&
		len(data.GetData()) == 0 && data.GetOffset() == p.inputPos &&
		p.stdin != nil && p.inputErr == nil && (p.inputEnd || p.status.State != "running") {
		return nil
	}
	if p.inputErr != nil {
		return fault("input_failed", p.inputErr)
	}
	if p.stdin == nil || p.inputEnd || p.status.State != "running" {
		return fault("input_closed", errors.New("input stream is closed"))
	}
	if data.GetOffset() != p.inputPos || len(data.GetData()) > ChunkBytes || (len(data.GetData()) == 0 && !data.GetEndOfStream()) {
		return fault("invalid_input", errors.New("invalid input offset or chunk size"))
	}
	select {
	case p.stdin <- inputPacket{append([]byte(nil), data.GetData()...), data.GetEndOfStream()}:
		p.inputPos += uint64(len(data.GetData()))
		p.inputEnd = data.GetEndOfStream()
		return nil
	default:
		return &guestv1.Error{Code: "input_busy", Message: "guest input queue is full", Retryable: true}
	}
}

func (p *processRecord) feed(ctx context.Context, dst io.WriteCloser, closeWhenDone bool) {
	if closeWhenDone {
		defer dst.Close()
	}
	for {
		select {
		case <-ctx.Done():
			return
		case packet := <-p.stdin:
			if len(packet.body) > 0 {
				n, err := dst.Write(packet.body)
				if err == nil && n != len(packet.body) {
					err = io.ErrShortWrite
				}
				if err != nil {
					p.mu.Lock()
					p.inputErr = err
					p.mu.Unlock()
					return
				}
			}
			if packet.end {
				return
			}
		}
	}
}

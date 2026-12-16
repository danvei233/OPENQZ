package hostcontrol

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"io"
	"net"
	"sync"
	"time"

	hostwire "openqz/host-protocol"
)

type consoleTunnel struct {
	conn    net.Conn
	readMu  sync.Mutex
	writeMu sync.Mutex
	timer   *time.Timer
}

// ConsoleTunnels holds connections to the local Hyper-V VMConnect listener.
// Its lifetime follows the managed controller, so all connections close on shutdown.
type ConsoleTunnels struct {
	mu      sync.Mutex
	entries map[string]*consoleTunnel
	dial    func(context.Context, string, string) (net.Conn, error)
}

func NewConsoleTunnels() *ConsoleTunnels {
	d := &net.Dialer{Timeout: 5 * time.Second}
	return &ConsoleTunnels{entries: make(map[string]*consoleTunnel), dial: d.DialContext}
}

func (t *ConsoleTunnels) Close() {
	t.mu.Lock()
	entries := t.entries
	t.entries = make(map[string]*consoleTunnel)
	t.mu.Unlock()
	for _, entry := range entries {
		entry.timer.Stop()
		_ = entry.conn.Close()
	}
}

func (t *ConsoleTunnels) Execute(ctx context.Context, params json.RawMessage) (json.RawMessage, error) {
	var request struct {
		Operation string `json:"operation"`
		ID        string `json:"id"`
		Data      string `json:"data"`
	}
	if err := json.Unmarshal(params, &request); err != nil {
		return nil, err
	}
	if request.Operation == "open" {
		id, err := hostwire.Random()
		if err != nil {
			return nil, err
		}
		conn, err := t.dial(ctx, "tcp", "127.0.0.1:2179")
		if err != nil {
			return nil, err
		}
		t.mu.Lock()
		if len(t.entries) >= 16 {
			t.mu.Unlock()
			conn.Close()
			return nil, errors.New("Hyper-V 控制台连接数已达上限")
		}
		entry := &consoleTunnel{conn: conn}
		entry.timer = time.AfterFunc(2*time.Minute, func() {
			t.mu.Lock()
			if t.entries[id] == entry {
				delete(t.entries, id)
				_ = entry.conn.Close()
			}
			t.mu.Unlock()
		})
		t.entries[id] = entry
		t.mu.Unlock()
		return json.Marshal(map[string]any{"id": id})
	}
	t.mu.Lock()
	entry := t.entries[request.ID]
	if entry != nil {
		entry.timer.Reset(2 * time.Minute)
	}
	t.mu.Unlock()
	if entry == nil {
		return nil, errors.New("Hyper-V 控制台连接不存在或已关闭")
	}
	switch request.Operation {
	case "read":
		entry.readMu.Lock()
		defer entry.readMu.Unlock()
		_ = entry.conn.SetReadDeadline(time.Now().Add(time.Second))
		buf := make([]byte, 32<<10)
		n, err := entry.conn.Read(buf)
		if ne, ok := err.(net.Error); ok && ne.Timeout() {
			err = nil
		}
		if err != nil && !errors.Is(err, io.EOF) {
			return nil, err
		}
		return json.Marshal(map[string]any{"data": base64.StdEncoding.EncodeToString(buf[:n]), "eof": errors.Is(err, io.EOF)})
	case "write":
		data, err := base64.StdEncoding.Strict().DecodeString(request.Data)
		if err != nil || len(data) > 32<<10 {
			return nil, errors.New("控制台数据格式或长度无效")
		}
		entry.writeMu.Lock()
		defer entry.writeMu.Unlock()
		_ = entry.conn.SetWriteDeadline(time.Now().Add(10 * time.Second))
		for len(data) > 0 {
			n, err := entry.conn.Write(data)
			if err != nil {
				return nil, err
			}
			if n == 0 {
				return nil, io.ErrUnexpectedEOF
			}
			data = data[n:]
		}
		return json.RawMessage(`{}`), nil
	case "close":
		t.mu.Lock()
		delete(t.entries, request.ID)
		entry.timer.Stop()
		t.mu.Unlock()
		return json.RawMessage(`{}`), entry.conn.Close()
	default:
		return nil, errors.New("未知控制台通道操作")
	}
}

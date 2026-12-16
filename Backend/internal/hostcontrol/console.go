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
)

type consoleReply struct {
	ID   string `json:"id"`
	Data string `json:"data"`
	EOF  bool   `json:"eof"`
}

func (h *Hub) consoleCall(ctx context.Context, hostID int64, operation, id, data string) (consoleReply, error) {
	var result consoleReply
	raw, err := json.Marshal(map[string]string{"operation": operation, "id": id, "data": data})
	if err != nil {
		return result, err
	}
	outcome, err := h.ConsoleRequest(ctx, hostID, raw)
	if err != nil {
		return result, err
	}
	if outcome.State != "succeeded" {
		return result, errors.New(outcome.Error)
	}
	err = json.Unmarshal(outcome.Result, &result)
	return result, err
}

// BridgeVMConnect forwards one local stream to the Hyper-V listener on an enrolled host.
func (h *Hub) BridgeVMConnect(ctx context.Context, hostID int64, local net.Conn) error {
	ctx, cancel := context.WithCancel(ctx)
	defer cancel()
	defer local.Close()
	opened, err := h.consoleCall(ctx, hostID, "open", "", "")
	if err != nil {
		return err
	}
	if opened.ID == "" {
		return errors.New("控制器未返回控制台连接标识")
	}
	defer func() {
		cleanup, done := context.WithTimeout(context.Background(), 5*time.Second)
		defer done()
		_, _ = h.consoleCall(cleanup, hostID, "close", opened.ID, "")
	}()
	result := make(chan error, 2)
	var workers sync.WaitGroup
	workers.Add(2)
	go func() {
		defer workers.Done()
		for {
			r, err := h.consoleCall(ctx, hostID, "read", opened.ID, "")
			if err != nil {
				result <- err
				return
			}
			data, err := base64.StdEncoding.Strict().DecodeString(r.Data)
			if err != nil {
				result <- err
				return
			}
			if len(data) > 0 {
				if _, err = local.Write(data); err != nil {
					result <- err
					return
				}
			}
			if r.EOF {
				result <- io.EOF
				return
			}
		}
	}()
	go func() {
		defer workers.Done()
		buf := make([]byte, 32<<10)
		for {
			n, err := local.Read(buf)
			if n > 0 {
				_, sendErr := h.consoleCall(ctx, hostID, "write", opened.ID, base64.StdEncoding.EncodeToString(buf[:n]))
				if sendErr != nil {
					result <- sendErr
					return
				}
			}
			if err != nil {
				result <- err
				return
			}
		}
	}()
	var out error
	select {
	case out = <-result:
	case <-ctx.Done():
		out = ctx.Err()
	}
	cancel()
	_ = local.Close()
	workers.Wait()
	if errors.Is(out, io.EOF) {
		return nil
	}
	return out
}

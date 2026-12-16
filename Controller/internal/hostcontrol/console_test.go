package hostcontrol

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"io"
	"net"
	"testing"
)

func TestConsoleTunnelTransfersBothDirections(t *testing.T) {
	tunnels := NewConsoleTunnels()
	defer tunnels.Close()
	host, vmconnect := net.Pipe()
	defer vmconnect.Close()
	tunnels.dial = func(context.Context, string, string) (net.Conn, error) { return host, nil }
	call := func(op, id, data string) map[string]any {
		t.Helper()
		raw, _ := json.Marshal(map[string]string{"operation": op, "id": id, "data": data})
		response, err := tunnels.Execute(context.Background(), raw)
		if err != nil {
			t.Fatal(err)
		}
		var result map[string]any
		if err := json.Unmarshal(response, &result); err != nil {
			t.Fatal(err)
		}
		return result
	}
	id := call("open", "", "")["id"].(string)
	received := make(chan string, 1)
	go func() { b := make([]byte, 4); _, _ = io.ReadFull(vmconnect, b); received <- string(b) }()
	call("write", id, base64.StdEncoding.EncodeToString([]byte("ping")))
	if got := <-received; got != "ping" {
		t.Fatalf("host received %q", got)
	}
	go func() { _, _ = vmconnect.Write([]byte("pong")) }()
	response := call("read", id, "")
	data, err := base64.StdEncoding.DecodeString(response["data"].(string))
	if err != nil || string(data) != "pong" {
		t.Fatalf("read %q, %v", data, err)
	}
	call("close", id, "")
}

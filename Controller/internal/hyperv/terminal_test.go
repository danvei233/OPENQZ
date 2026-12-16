package hyperv

import (
	"context"
	"openqz/controller/internal/guestservice"
	host "openqz/controller/sdk/host/v1"
	"testing"
)

type terminalTestStream struct {
	guestservice.TerminalStream
	reads int
}

func (s *terminalTestStream) Poll(context.Context) (host.GuestChunk, error) {
	s.reads++
	return host.GuestChunk{Data: []byte("only owner")}, nil
}
func TestTerminalHandleBoundToPrincipalAndVM(t *testing.T) {
	stream := &terminalTestStream{}
	n := NativeGuest{terminals: &terminalHub{handles: map[string]*terminalHandle{"h": {owner: "customer:one", vm: "vm-a", stream: stream}}}}
	for _, tc := range []struct{ owner, vm string }{{"customer:two", "vm-a"}, {"customer:one", "vm-b"}} {
		if _, err := n.Terminal(context.Background(), Binding{VMID: tc.vm}, TerminalInput{Owner: tc.owner, Op: "read", Handle: "h"}); err == nil {
			t.Fatalf("accepted unrelated session: %v", tc)
		}
	}
	if stream.reads != 0 {
		t.Fatal("read before authorization")
	}
	if _, err := n.Terminal(context.Background(), Binding{VMID: "vm-a"}, TerminalInput{Owner: "customer:one", Op: "read", Handle: "h"}); err != nil || stream.reads != 1 {
		t.Fatalf("owner read: %v", err)
	}
}

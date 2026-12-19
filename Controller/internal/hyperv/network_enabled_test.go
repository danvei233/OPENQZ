package hyperv

import (
	"context"
	"encoding/json"
	"testing"
)

type nicPlatform struct{}

func (nicPlatform) Execute(_ context.Context, action string, payload any) (json.RawMessage, error) {
	return marshal(map[string]any{"op": action, "params": payload}), nil
}

func TestNetworkEnabledAllowsBandwidthWithoutSwitch(t *testing.T) {
	s := Service{Platform: nicPlatform{}}
	b := Binding{ID: 100, VMID: "8fe0c9d0-f5ce-4116-9b0e-bc6c018e30d4", NICs: []NICBinding{{ID: 30, MAC: "0050565820D2"}}}
	for _, rate := range []uint64{20000000, 0} {
		r := Request{Action: "network.enabled", Params: marshal(map[string]any{"attachmentId": 30, "egressBitsSec": rate})}
		result, err := s.guestAction(context.Background(), b, r)
		if err != nil {
			t.Fatal(err)
		}
		var got struct {
			Op     string
			Params struct {
				VMID, MAC string
				Enabled   *bool
				Egress    *uint64
			}
		}
		if err := json.Unmarshal(result.(json.RawMessage), &got); err != nil {
			t.Fatal(err)
		}
		if got.Op != "nic" || got.Params.VMID != b.VMID || got.Params.MAC != b.NICs[0].MAC ||
			got.Params.Enabled != nil || got.Params.Egress == nil || *got.Params.Egress != rate {
			t.Fatalf("unexpected bandwidth request: %s", result)
		}
	}
	for _, raw := range []string{`{"attachmentId":30}`, `{"attachmentId":30,"enabled":true}`, `{"attachmentId":31,"egressBitsSec":100}`} {
		if _, err := s.guestAction(context.Background(), b, Request{Action: "network.enabled", Params: json.RawMessage(raw)}); err == nil {
			t.Fatalf("accepted invalid NIC change: %s", raw)
		}
	}
}

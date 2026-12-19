package managednode

import (
	"context"
	"encoding/json"
	"testing"

	hostwire "openqz/host-protocol"
	"openqz/internal/master"
)

type bandwidthHub struct {
	recordingHub
	after json.RawMessage
}

func (h *bandwidthHub) Query(ctx context.Context, id int64, op hostwire.Operation) (hostwire.Outcome, error) {
	if len(h.submits) > 0 {
		h.queryBody = h.after
	}
	return h.recordingHub.Query(ctx, id, op)
}

func TestUpdateRunningBandwidthOnly(t *testing.T) {
	for _, tc := range []struct {
		name            string
		network         map[string]any
		before, after   string
		mbps            any
		attachment, bps int64
	}{
		{"NAT primary", map[string]any{"is_nat": true, "_qz_creation_options": map[string]any{"managed_network_id": 30, "managed_nic_id": 17}},
			`{"state":"Running","nics":[{"id":42,"role":"vpc","egress":0},{"id":17,"role":"nat","egress":0}]}`,
			`{"state":"Running","nics":[{"id":17,"role":"nat","egress":23000000}]}`, 23, 17, 23000000},
		{"disconnected imported primary unlimited", map[string]any{"eth1": map[string]any{"mac": "00:11:22:33:44:55"}},
			`{"state":"Running","nics":[{"id":9,"role":"public","mac":"001122334455","egress":7000000},{"id":10,"role":"public","mac":"AABBCCDDEEFF","egress":0}]}`,
			`{"state":"Running","nics":[{"id":9,"role":"public","mac":"001122334455","egress":0}]}`, float64(0), 9, 0},
		{"large rate", nil, `{"state":"Running","nics":[{"id":41,"role":"public","egress":0}]}`,
			`{"state":"Running","nics":[{"id":41,"role":"public","egress":10000000000000}]}`, float64(10000000), 41, 10000000000000},
	} {
		t.Run(tc.name, func(t *testing.T) {
			h := &bandwidthHub{recordingHub: recordingHub{queryBody: json.RawMessage(tc.before)}, after: json.RawMessage(tc.after)}
			i := master.Instance{ControllerHostID: 1, ControllerInstanceID: 2, CPU: 2, MemoryMB: 2048, Network: tc.network}
			op := master.Operation{Action: "update", TaskID: "bandwidth", CPU: 2, MemoryMB: 2048, Configuration: map[string]any{"bandwidth": tc.mbps}}
			result, err := (&Client{Hub: h}).Execute(t.Context(), master.Node{}, i, op)
			if err != nil || result.State != "running" {
				t.Fatalf("bandwidth update: %+v %v", result, err)
			}
			if len(h.submits) != 1 || h.submits[0].Action != "network.enabled" || h.submits[0].InstanceID != 2 || len(h.queries) != 2 || h.queries[1].Action != "get" {
				t.Fatalf("mutations %+v, reads %+v", h.submits, h.queries)
			}
			var p map[string]int64
			if err := json.Unmarshal(h.submits[0].Params, &p); err != nil || len(p) != 2 || p["attachmentId"] != tc.attachment || p["egressBitsSec"] != tc.bps {
				t.Fatalf("unexpected NIC parameters: %s", h.submits[0].Params)
			}
		})
	}
}

func TestBandwidthRejectsMissingOrAmbiguousNICBeforeMutation(t *testing.T) {
	for _, tc := range []struct {
		network map[string]any
		nics    string
	}{
		{nil, `[]`},
		{nil, `[{"id":9,"role":"public"},{"id":10,"role":"public"}]`},
		{nil, `[{"id":9,"role":"vpc"}]`},
		{map[string]any{"_qz_creation_options": map[string]any{"managed_network_id": 99, "managed_nic_id": 14}}, `[{"id":9,"role":"public"}]`},
	} {
		h := &recordingHub{queryBody: json.RawMessage(`{"state":"Off","nics":` + tc.nics + `}`)}
		i := master.Instance{ControllerHostID: 1, ControllerInstanceID: 2, CPU: 2, MemoryMB: 2048, Network: tc.network}
		op := master.Operation{Action: "update", TaskID: "bw", CPU: 4, MemoryMB: 2048, Configuration: map[string]any{"bandwidth": 12}}
		if _, err := (&Client{Hub: h}).Execute(t.Context(), master.Node{}, i, op); err == nil || len(h.submits) != 0 {
			t.Fatalf("invalid primary NIC %s: %v %+v", tc.nics, err, h.submits)
		}
	}
}

func TestBandwidthRequiresExplicitReadbackEvenForUnlimited(t *testing.T) {
	for _, after := range []string{
		`{"state":"Off","nics":[{"id":9,"role":"public","egress":1000000}]}`,
		`{"state":"Off","nics":[{"id":9,"role":"public"}]}`,
		`{"state":"Off","nics":[{"id":10,"role":"public","egress":0}]}`,
	} {
		h := &bandwidthHub{recordingHub: recordingHub{queryBody: json.RawMessage(`{"state":"Off","nics":[{"id":9,"role":"public","egress":1000000}]}`)}, after: json.RawMessage(after)}
		i := master.Instance{ControllerHostID: 1, ControllerInstanceID: 2, CPU: 2, MemoryMB: 2048}
		op := master.Operation{Action: "update", TaskID: "bw", CPU: 2, MemoryMB: 2048, Configuration: map[string]any{"bandwidth": 0}}
		if _, err := (&Client{Hub: h}).Execute(t.Context(), master.Node{}, i, op); err == nil || len(h.submits) != 1 || h.submits[0].Action != "network.enabled" {
			t.Fatalf("readback %s: %v %+v", after, err, h.submits)
		}
	}
}

func TestBandwidthWithCPUChangeRequiresShutdownThenAppliesBoth(t *testing.T) {
	i := master.Instance{ControllerHostID: 1, ControllerInstanceID: 2, CPU: 2, MemoryMB: 2048}
	op := master.Operation{Action: "update", TaskID: "resize", CPU: 4, MemoryMB: 2048, Configuration: map[string]any{"bandwidth": 12}}
	h := &bandwidthHub{recordingHub: recordingHub{queryBody: json.RawMessage(`{"state":"Running","nics":[{"id":9,"role":"public","egress":0}]}`)},
		after: json.RawMessage(`{"state":"Off","nics":[{"id":9,"role":"public","egress":12000000}]}`)}
	c := &Client{Hub: h}
	if _, err := c.Execute(t.Context(), master.Node{}, i, op); err == nil || len(h.submits) > 0 {
		t.Fatalf("partial live resize: %v %+v", err, h.submits)
	}
	h.queryBody = json.RawMessage(`{"state":"Off","nics":[{"id":9,"role":"public","egress":0}]}`)
	result, err := c.Execute(t.Context(), master.Node{}, i, op)
	if err != nil || result.State != "stopped" || len(h.submits) != 2 || h.submits[0].Action != "update" || h.submits[1].Action != "network.enabled" {
		t.Fatalf("incomplete offline resize: %+v %v %+v", result, err, h.submits)
	}
}

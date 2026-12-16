package hyperv

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"testing"
)

type probeGuest struct {
	result json.RawMessage
	err    error
}

func (g probeGuest) Run(context.Context, Binding, string, io.Reader) (json.RawMessage, error) {
	return g.result, g.err
}

func TestProbeCollectsGuestMetricsAndFallsBackOffline(t *testing.T) {
	vm := Observed{State: "Running", CPUUsage: 25}
	service := &Service{Guest: probeGuest{result: json.RawMessage(`{"memoryUsed":400,"memoryTotal":1000,"diskRead":20,"diskWrite":30,"networkRx":40,"networkTx":50}`)}}
	sample := service.probe(context.Background(), Binding{GuestOS: "linux"}, vm)
	if sample.MemoryUsedBytes == nil || *sample.MemoryUsedBytes != 400 || len(sample.Interfaces) != 1 || *sample.Interfaces[0].TxBytesSec != 50 || len(sample.Disks) != 1 || *sample.Disks[0].ReadBytesSec != 20 || len(sample.Unavailable) != 0 {
		t.Fatalf("unexpected sample: %+v", sample)
	}
	service.Guest = probeGuest{err: errors.New("guest offline")}
	sample = service.probe(context.Background(), Binding{GuestOS: "linux"}, vm)
	if sample.MemoryUsedBytes != nil || sample.CPUMilliPercent == nil || *sample.CPUMilliPercent != 25000 || len(sample.Unavailable) != 3 {
		t.Fatalf("unexpected fallback: %+v", sample)
	}
}

package managednode

import (
	"context"
	"encoding/json"
	"openqz/internal/master"
	"testing"
	"time"
)

type historyTestRepo struct {
	samples   []master.MonitorSample
	instances []master.Instance
}

func (r *historyTestRepo) ManagedInstances(context.Context) ([]master.Instance, error) {
	return r.instances, nil
}
func (r *historyTestRepo) SaveMonitorSample(_ context.Context, sample master.MonitorSample) error {
	r.samples = append(r.samples, sample)
	return nil
}
func (r *historyTestRepo) MonitorSamples(context.Context, string, time.Time) ([]master.MonitorSample, error) {
	return r.samples, nil
}
func (r *historyTestRepo) PruneMonitorSamples(context.Context, time.Time) error { return nil }

func TestMonitorHistoryNetworkRatesAndMissingValues(t *testing.T) {
	rx, tx := 2048.0, 1024.0
	repo := &historyTestRepo{samples: []master.MonitorSample{{At: time.Unix(100, 0), NetworkRx: &rx, NetworkTx: &tx}, {At: time.Unix(101, 0), NetworkTx: &tx}}}
	client := &Client{History: repo}
	result, err := client.monitorHistory(context.Background(), "1", "history-network")
	if err != nil {
		t.Fatal(err)
	}
	items := result["items"].([]map[string]any)
	if len(items) != 1 {
		t.Fatalf("unexpected items: %+v", items)
	}
	rates := items[0]["vm_value"].([]float64)
	if rates[0] != 1 || rates[1] != 2 {
		t.Fatalf("unexpected tx/rx rates: %v", rates)
	}
}

func TestMonitorSamplerCollectsBoundController(t *testing.T) {
	repo := &historyTestRepo{instances: []master.Instance{{ID: "1409", ControllerHostID: 100, ControllerInstanceID: 1}}}
	hub := &recordingHub{queryBody: json.RawMessage(`{"cpuMilliPercent":25000,"memoryUsedBytes":400,"memoryMaxBytes":1000,"interfaces":[{"rxBytesSec":1024,"txBytesSec":2048}]}`)}
	client := &Client{History: repo, Hub: hub}
	if err := client.collectMonitorSamples(context.Background()); err != nil {
		t.Fatal(err)
	}
	if len(repo.samples) != 1 {
		t.Fatalf("unexpected samples: %+v", repo.samples)
	}
	sample := repo.samples[0]
	if sample.InstanceID != "1409" || sample.CPU == nil || *sample.CPU != 25 || sample.Memory == nil || *sample.Memory != 40 || sample.NetworkRx == nil || *sample.NetworkRx != 1024 {
		t.Fatalf("unexpected sample: %+v", sample)
	}
}

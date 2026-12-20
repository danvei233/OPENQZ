package hypervpanel

import (
	"context"
	"encoding/json"
	"io"
	"path/filepath"
	"testing"
	"time"

	"openqz/controller/internal/bootstrap"
	"openqz/controller/internal/hyperv"
	"openqz/controller/internal/storage"
	host "openqz/controller/sdk/host/v1"
)

type pveWebGuest struct{}

func (pveWebGuest) Run(context.Context, hyperv.Binding, string, io.Reader) (json.RawMessage, error) {
	return nil, nil
}
func (pveWebGuest) Status(context.Context, hyperv.Binding) (host.GuestStatus, error) {
	return host.GuestStatus{State: host.GuestOnline}, nil
}
func (pveWebGuest) Start(_ context.Context, _ hyperv.Binding, _, local uint16) (uint16, error) {
	return local, nil
}
func (pveWebGuest) Stop(host.ID, uint16) error { return nil }

func TestPVEWebPanelUpdate(t *testing.T) {
	dir := t.TempDir()
	db, err := storage.Open(filepath.Join(dir, "pve.sqlite"))
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	config := hyperv.Config{HostID: 8, VSOCK: map[string]string{"301": "301"}, Instances: []hyperv.Binding{{ID: 77, VMID: "301"}}}
	ledger, err := hyperv.OpenLedger(db.DB(), config)
	if err != nil {
		t.Fatal(err)
	}
	service := &hyperv.Service{Config: config, Ledger: ledger, Guest: pveWebGuest{}, Rescue: pveWebGuest{}}
	m, store, err := bootstrap.Open(filepath.Join(dir, "runtime"))
	if err != nil {
		t.Fatal(err)
	}
	defer store.Close()
	defer m.Close()
	if err := RegisterPVE(m, service, filepath.Join(dir, "pve.json"), dir); err != nil {
		t.Fatal(err)
	}
	if p, err := m.Get("com.openqz.pve.web-proxy"); err != nil || p.WebRevision == "" || len(p.Sidebar) != 1 || len(p.Functions) != 0 {
		t.Fatal("PVE Web proxy is missing or exposes controller operations")
	}
	v, err := m.Get("com.openqz.pve.web-site")
	if err != nil {
		t.Fatal(err)
	}
	call := func(fn, body string) json.RawMessage {
		t.Helper()
		result, err := m.CallWeb(context.Background(), v.Package, v.WebRevision, "actions", fn, json.RawMessage(body))
		if err != nil {
			t.Fatal(fn, err)
		}
		return result
	}
	call("createWebForward", `{"instanceId":77,"taskId":250,"params":{"id":9007199254740999,"name":"one","guestPort":8080,"hostPort":12345}}`)
	raw := call("startOperation", `{"instanceId":"77","operation":"updateWebForward","params":{"id":"9007199254740999","name":"edited","guestPort":8081,"hostPort":12346}}`)
	var submission struct{ TaskID string }
	if err := json.Unmarshal(raw, &submission); err != nil || submission.TaskID == "" {
		t.Fatalf("task submission: %s", raw)
	}
	deadline := time.Now().Add(5 * time.Second)
	for {
		raw = call("operationStatus", `{"taskId":"`+submission.TaskID+`"}`)
		var status struct{ State string }
		if err := json.Unmarshal(raw, &status); err != nil || status.State == "failed" || time.Now().After(deadline) {
			t.Fatalf("task status: %s", raw)
		}
		if status.State == "succeeded" {
			break
		}
		time.Sleep(10 * time.Millisecond)
	}
	raw = call("pageQuery", `{"instanceId":"77","operation":"listWebForwards"}`)
	var rows []struct {
		ID, Name            string
		GuestPort, HostPort int
	}
	if err := json.Unmarshal(raw, &rows); err != nil || len(rows) != 1 || rows[0].ID != "9007199254740999" || rows[0].Name != "edited" || rows[0].GuestPort != 8081 || rows[0].HostPort != 12346 {
		t.Fatalf("unexpected forward after edit: %s", raw)
	}
}

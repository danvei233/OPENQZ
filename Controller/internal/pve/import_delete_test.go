package pve

import (
	"context"
	"encoding/json"
	"fmt"
	"strings"
	"testing"
)

func TestStaticVMDeleteRevalidatesVolumesAndIdentity(t *testing.T) {
	p, m, c, _ := fixture(t)
	deleted := false
	p.run = func(_ context.Context, name string, args ...string) ([]byte, error) {
		if name == "qm" && args[0] == "destroy" && args[1] == "200" {
			deleted = true
			return nil, nil
		}
		if name == "pvesh" {
			switch {
			case strings.HasSuffix(args[1], "/config"):
				return json.Marshal(c)
			case strings.HasSuffix(args[1], "/status/current"):
				return []byte(`{"vmid":200,"status":"stopped","name":"old"}`), nil
			case strings.HasSuffix(args[1], "/qemu"):
				if deleted {
					return []byte("[]"), nil
				}
				return []byte(`[{"vmid":200}]`), nil
			}
		}
		return nil, fmt.Errorf("unexpected %s %v", name, args)
	}
	actual, err := p.current(t.Context(), m)
	if err != nil {
		t.Fatal(err)
	}
	data := map[string]any{"instanceId": m.ID, "vmId": m.UUID, "deleteStorage": true, "importedName": "old", "importedDisks": actual.Disks}
	del := func() error { _, err := p.Execute(t.Context(), "instance.delete", data); return err }
	orig := (*c)["scsi0"]
	for _, v := range []string{"os:201/vm-201-disk-0.qcow2", "os:200/vm-200-disk-2.qcow2"} {
		(*c)["scsi0"] = v
		if del() == nil || deleted {
			t.Fatal("deleted with changed storage")
		}
	}
	(*c)["scsi0"] = orig
	if err := del(); err != nil || !deleted {
		t.Fatalf("owned static VM not deleted: %v", err)
	}
}

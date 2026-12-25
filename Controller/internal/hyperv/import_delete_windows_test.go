package hyperv

import (
	"os"
	"path/filepath"
	"testing"
)

func TestNativeImportedDeleteOnlyAttachedFiles(t *testing.T) {
	dir := filepath.Join(t.TempDir(), "system_vhd", "old")
	if err := os.MkdirAll(dir, 0700); err != nil {
		t.Fatal(err)
	}
	vhd := filepath.Join(dir, "old_os.vhdx")
	other := filepath.Join(dir, "customer.txt")
	for _, f := range []string{vhd, other} {
		if err := os.WriteFile(f, []byte("preserve"), 0600); err != nil {
			t.Fatal(err)
		}
	}
	params := map[string]any{"hostId": 3, "instanceId": 100, "vmId": "8fe0c9d0-f5ce-4116-9b0e-bc6c018e30d4", "importedName": "old", "deleteStorage": true, "importedDisks": []Disk{{Slot: Slot{Controller: "IDE"}, Role: "system", Path: vhd}}}
	const ps = `
function Get-VM {if(!$script:removed){[pscustomobject]@{Id=[guid]$p.vmId; Name='old'; State='Off'}}}
function Get-VMSnapshot {}
function Get-VMHardDiskDrive {
 if(!$script:removed){ [pscustomobject]@{VMId=[guid]$p.vmId;ControllerType='IDE';ControllerNumber=0;ControllerLocation=0;Path=$p.importedDisks[0].path} }
 if($foreign){[pscustomobject]@{VMId=[guid]::Empty;Path=$p.importedDisks[0].path}}
}
function Get-VHD { [pscustomobject]@{ParentPath=$null} }
function Remove-VM { $script:removed=$true }
function Get-NetFirewallRule {}
function Remove-NetFirewallRule {}
`
	if out, err := runProvider(t, ps+"$foreign=$true", "instance.delete", params); err == nil {
		t.Fatalf("accepted shared disk: %s", out)
	}
	if _, err := os.Stat(vhd); err != nil {
		t.Fatal(err)
	}
	if out, err := runProvider(t, ps, "instance.delete", params); err != nil {
		t.Fatalf("delete: %v %s", err, out)
	}
	if _, err := os.Stat(vhd); !os.IsNotExist(err) {
		t.Fatalf("retained attached file: %v", err)
	}
	if _, err := os.Stat(other); err != nil {
		t.Fatal(err)
	}
}

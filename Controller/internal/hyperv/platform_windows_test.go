package hyperv

import (
	"bytes"
	"encoding/base64"
	"encoding/json"
	"os"
	"os/exec"
	"path/filepath"
	"testing"
)

// Run the embedded provider with only local stand-ins for the host cmdlets.
func runProvider(t *testing.T, stubs, op string, params any) ([]byte, error) {
	t.Helper()
	const bootstrap = `[Console]::InputEncoding=[Text.UTF8Encoding]::new($false);& ([ScriptBlock]::Create([Text.Encoding]::UTF8.GetString([Convert]::FromBase64String([Console]::In.ReadLine()))))`
	cmd := exec.Command("powershell.exe", "-NoProfile", "-NonInteractive", "-EncodedCommand", encoded(bootstrap))
	provider := `Import-Module Microsoft.PowerShell.Management,Microsoft.PowerShell.Utility
$PSModuleAutoLoadingPreference='None'
function Import-Module {}
` + stubs + "\n" + script
	var stdin bytes.Buffer
	stdin.WriteString(base64.StdEncoding.EncodeToString([]byte(provider)) + "\n")
	stdin.Write(marshal(map[string]any{"op": op, "params": params}))
	cmd.Stdin = &stdin
	return cmd.CombinedOutput()
}

const mockHost = `
function Get-VMHost {}
function Get-VM {}
function Get-NetIPConfiguration {}
function Get-CimInstance($ClassName) {
  switch ($ClassName) {
    'Win32_OperatingSystem' {[pscustomobject]@{FreePhysicalMemory=13128KB;LastBootUpTime=Get-Date}}
    'Win32_ComputerSystem' {[pscustomobject]@{TotalPhysicalMemory=64GB;NumberOfLogicalProcessors=16}}
    'Win32_PerfFormattedData_BalancerStats_HyperVDynamicMemoryBalancer' {
      if($noCounter){throw 'counter not installed'}
      if($negativeCounter){return [pscustomobject]@{Name='System Balancer';AvailableMemory=[uint32]4294966446}}
      [pscustomobject]@{Name='System Balancer';AvailableMemory=5690}
    }
  }
}
`

func TestHostReportsHyperVStartupMemoryInBytes(t *testing.T) {
	for _, noCounter := range []bool{false, true} {
		stubs := mockHost
		if noCounter {
			stubs += "$noCounter=$true\n"
		}
		out, err := runProvider(t, stubs, "host", nil)
		if err != nil {
			t.Fatalf("host: %v: %s", err, out)
		}
		var host struct{ FreeMemory, HyperVAvailableMemory uint64 }
		if err := json.Unmarshal(out, &host); err != nil || host.FreeMemory != 13128<<20 ||
			(!noCounter && host.HyperVAvailableMemory != 5690<<20) {
			t.Fatalf("host memory: %s (%v)", out, err)
		}
	}
}

const mockCreate = mockHost + `
function New-VM($Name,$Path,$Generation,$MemoryStartupBytes) {
  $script:created=[pscustomobject]@{Name=$Name;Id='8fe0c9d0-f5ce-4116-9b0e-bc6c018e30d4';State='Off';ConfigurationLocation=(Join-Path $Path 'Virtual Machines');MemoryStartup=$MemoryStartupBytes}
  [IO.File]::WriteAllText((Join-Path $p.location 'registered'),$created.Id)
  $created
}
function Get-VM($Id){if($created){$created}}
function Set-VM {}
function Set-VMProcessor {}
function Set-VMMemory {}
function Get-VMHardDiskDrive {}
function Get-VMNetworkAdapter {}
function Remove-VMNetworkAdapter {}
function Get-VMDvdDrive {[pscustomobject]@{Name='dvd'}}
function Rename-VM {}
function Start-VM {throw 'Start-VM failed: insufficient memory'}
function Remove-VM {
  if($input.Id -ne $created.Id){throw 'wrong VM'}
  Remove-Item -LiteralPath (Join-Path $p.location 'registered')
  $script:created=$null
}
function Get-VHD { [pscustomobject]@{Size=32MB;Attached=$sourceAttached} }
function Add-VMHardDiskDrive {}
`

func TestNativeSplitStorage(t *testing.T) {
	const stubs = mockCreate + `
function Set-VMProcessor($Count){$created|Add-Member ProcessorCount $Count}
function New-VHD($Path){[IO.File]::WriteAllText($Path,'disk')}
function Get-VMFirmware {}
function Get-NetFirewallRule {}
function Remove-NetFirewallRule {}
function Get-Volume {[pscustomobject]@{UniqueId='vol';Size=1TB;SizeRemaining=500GB}}
function Get-PhysicalDisk {}
function Get-Disk {[pscustomobject]@{Number=4;BusType='NVMe'}}
function Get-Partition {[pscustomobject]@{DiskNumber=4;AccessPaths=@('vol')}}
$script:mockDrives=@()
function Add-VMHardDiskDrive($Path,$ControllerLocation){$script:mockDrives+=[pscustomobject]@{Path=$Path;ControllerType='SCSI';ControllerNumber=0;ControllerLocation=$ControllerLocation}}
function Get-VMHardDiskDrive {$script:mockDrives}
`
	osRoot, dataRoot := t.TempDir(), t.TempDir()
	dir := filepath.Join(osRoot, "openqz-3-201")
	other := filepath.Join(dataRoot, "openqz-3-201")
	params := map[string]any{
		"hostId": 3, "instanceId": 201, "location": osRoot, "directory": dir, "dataLocation": dataRoot,
		"binding":       Binding{Disks: []DiskBinding{{Role: "system", Slot: Slot{Controller: "SCSI"}}, {Role: "data", Slot: Slot{Controller: "SCSI", Location: 1}}}},
		"config":        CreateParams{Name: "new-vm", Generation: 1, CPU: 1, MemoryBytes: 1 << 30, SystemBytes: 32 << 20, DataBytes: 32 << 20},
		"deleteStorage": true,
	}
	out, err := runProvider(t, stubs, "instance.create", params)
	if err != nil {
		t.Fatalf("create: %v %s", err, out)
	}
	var vm Observed
	if err = json.Unmarshal(out, &vm); err != nil || len(vm.Disks) != 2 {
		t.Fatalf("wrong volumes: %s %v", out, err)
	}
	for i, want := range []string{filepath.Join(dir, "system.vhdx"), filepath.Join(other, "data.vhdx")} {
		actual, e1 := os.Stat(vm.Disks[i].Path)
		expected, e2 := os.Stat(want)
		if e1 != nil || e2 != nil || !os.SameFile(actual, expected) {
			t.Fatalf("disk %d: got %q, want %q: %v %v", i, vm.Disks[i].Path, want, e1, e2)
		}
	}
	out, err = runProvider(t, stubs, "storage.inspect", map[string]any{"paths": []string{osRoot, dataRoot}, "records": []map[string]any{{"id": 201, "directory": dir, "dataLocation": dataRoot}}})
	var storage struct {
		Used, DataUsed map[string]int
		Locations      []StorageLocation
	}
	if err != nil || json.Unmarshal(out, &storage) != nil || storage.Used["201"] != 4 || storage.DataUsed["201"] != 4 || len(storage.Locations) != 2 || !storage.Locations[0].SolidState {
		t.Fatalf("usage: %s %v", out, err)
	}
	marker := filepath.Join(other, ".openqz-owner.json")
	saved, err := os.ReadFile(marker)
	if err != nil {
		t.Fatal(err)
	}
	if err = os.WriteFile(marker, []byte(`{"hostId":3,"instanceId":202}`), 0600); err != nil {
		t.Fatal(err)
	}
	if out, err = runProvider(t, stubs, "instance.delete.check", params); err == nil || !bytes.Contains(out, []byte("ownership")) {
		t.Fatalf("wrong marker: %s %v", out, err)
	}
	if err = os.WriteFile(marker, saved, 0600); err != nil {
		t.Fatal(err)
	}
	if out, err = runProvider(t, stubs, "instance.delete", params); err != nil {
		t.Fatalf("delete: %s %v", out, err)
	}
	for _, path := range []string{dir, other} {
		if _, err = os.Stat(path); !os.IsNotExist(err) {
			t.Fatalf("directory not cleaned: %s %v", path, err)
		}
	}
}

func TestNativeCopyStandaloneSystemImage(t *testing.T) {
	root := t.TempDir()
	dir := filepath.Join(root, "openqz-3-201")
	image := filepath.Join(root, "source.vhdx")
	contents := bytes.Repeat([]byte("disk-image"), 510001)
	if err := os.WriteFile(image, contents, 0600); err != nil {
		t.Fatal(err)
	}
	out, err := runProvider(t, mockCreate+`
function Set-VMProcessor($Count){$created|Add-Member ProcessorCount $Count}
function Get-VMFirmware {}
`, "instance.create", map[string]any{
		"hostId": 3, "instanceId": 201, "location": root, "directory": dir, "image": image, "reportProgress": true,
		"binding": Binding{Disks: []DiskBinding{{Role: "system", Slot: Slot{Controller: "SCSI"}}}},
		"config":  CreateParams{Name: "new-vm", Generation: 1, CPU: 1, MemoryBytes: 1 << 30, SystemBytes: 32 << 20},
	})
	if err != nil || !bytes.Contains(out, []byte("OQZ:copy 0 5100010")) || !bytes.Contains(out, []byte("OQZ:attach")) {
		t.Fatalf("copy: %s %v", out, err)
	}
	got, err := os.ReadFile(filepath.Join(dir, "system.vhdx"))
	if err != nil || !bytes.Equal(got, contents) {
		t.Fatalf("invalid copy: length %d: %v", len(got), err)
	}
}

func TestNativeCreateFailure(t *testing.T) {
	for _, tc := range []struct {
		name, setup, reason string
		memoryMiB           int
		lockImage, keepVM   bool
	}{
		{"preflight", "function New-VM {throw 'too late'}", "5690", 8192, false, false},
		{"wrapped negative available memory", "$negativeCounter=$true", "0 MiB available", 1024, false, false},
		{"late startup failure", "", "Start-VM failed", 1024, false, false},
		{"attached template", "$sourceAttached=$true", "attached", 1024, false, false},
		{"locked template", "function New-VM {throw 'too late'}", "locked", 1024, true, false},
		{"running VM", "function Start-VM {$created.State='Running'; throw 'startup timeout'}", "cleanup failed", 1024, false, true},
		{"changed owner", "function Start-VM {Remove-Item -LiteralPath $root.marker; throw 'startup timeout'}", "cleanup failed", 1024, false, true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			root := t.TempDir()
			directory := filepath.Join(root, "openqz-3-201")
			image := filepath.Join(root, "source.vhdx")
			if err := os.WriteFile(image, []byte("template"), 0600); err != nil {
				t.Fatal(err)
			}
			if tc.lockImage {
				file, err := os.OpenFile(image, os.O_RDWR, 0)
				if err != nil {
					t.Fatal(err)
				}
				defer file.Close()
			}
			params := map[string]any{
				"hostId": 3, "instanceId": 201, "directory": directory, "location": root, "image": image,
				"binding": Binding{Disks: []DiskBinding{{Role: "system"}}},
				"config":  CreateParams{Name: "new-vm", Start: true, Generation: 1, CPU: 1, MemoryBytes: uint64(tc.memoryMiB) << 20, SystemBytes: 32 << 20},
			}
			out, err := runProvider(t, mockCreate+tc.setup, "instance.create", params)
			if err == nil || !bytes.Contains(out, []byte(tc.reason)) {
				t.Fatalf("unexpected create result: %s (%v)", out, err)
			}
			for _, path := range []string{directory, filepath.Join(root, "registered")} {
				if _, err := os.Stat(path); (tc.keepVM && err != nil) || (!tc.keepVM && !os.IsNotExist(err)) {
					t.Fatalf("native resource %q: wanted present=%t: %v: %s", path, tc.keepVM, err, out)
				}
			}
			if data, err := os.ReadFile(image); err != nil || string(data) != "template" {
				t.Fatalf("changed source: %q (%v)", data, err)
			}
		})
	}
}

func TestNICBandwidthPreservesSwitchAndReadsActualRate(t *testing.T) {
	const stubs = `
function Get-VM($Id){[pscustomobject]@{Id=$Id;Generation=2}}
function Get-VMHardDiskDrive {}
function Get-VMFirmware {}
function Get-VMDvdDrive {}
function Get-VMNetworkAdapter { $adapter }
function Connect-VMNetworkAdapter { throw 'unexpected connect' }
function Disconnect-VMNetworkAdapter { throw 'unexpected disconnect' }
function Set-VMNetworkAdapter($MaximumBandwidth){$adapter.BandwidthSetting.MaximumBandwidth=$MaximumBandwidth}
$adapter=[pscustomobject]@{MacAddress='0050565820D2';SwitchName='active';BandwidthSetting=[pscustomobject]@{MaximumBandwidth=0}}
`
	params := map[string]any{"vmId": "8fe0c9d0-f5ce-4116-9b0e-bc6c018e30d4", "mac": "0050565820D2", "switch": "configured", "enabled": nil, "egress": 20000000}
	out, err := runProvider(t, stubs, "nic", params)
	if err != nil {
		t.Fatalf("set rate: %v: %s", err, out)
	}
	var result Observed
	if err := json.Unmarshal(out, &result); err != nil || len(result.NICs) != 1 ||
		result.NICs[0].Switch != "active" || result.NICs[0].Egress != 20000000 {
		t.Fatalf("NIC after rate change: %s (%v)", out, err)
	}
	out, err = runProvider(t, stubs+"function Set-VMNetworkAdapter {}\n", "nic", params)
	if err == nil || !bytes.Contains(out, []byte("readback")) {
		t.Fatalf("unchanged rate was not detected: %s (%v)", out, err)
	}
}

package hyperv

import (
	"context"
	"encoding/json"
	"time"

	host "openqz/controller/sdk/host/v1"
)

type guestProbe struct {
	MemoryUsed  uint64 `json:"memoryUsed"`
	MemoryTotal uint64 `json:"memoryTotal"`
	DiskRead    uint64 `json:"diskRead"`
	DiskWrite   uint64 `json:"diskWrite"`
	NetworkRx   uint64 `json:"networkRx"`
	NetworkTx   uint64 `json:"networkTx"`
}

// probe collects host CPU and augments it with measurements from the guest.
// The virtual machine remains observable when its guest service is offline.
func (s *Service) probe(ctx context.Context, b Binding, v Observed) host.ProbeSample {
	sample := v.probe()
	if s.Guest == nil || b.GuestOS == "" || v.State != "Running" {
		return sample
	}
	script := linuxProbe
	if b.GuestOS == "windows" {
		script = windowsProbe
	}
	guestCtx, cancel := context.WithTimeout(ctx, 12*time.Second)
	defer cancel()
	raw, err := s.Guest.Run(guestCtx, b, script, nil)
	if err != nil {
		return sample
	}
	var metrics guestProbe
	if json.Unmarshal(raw, &metrics) != nil || metrics.MemoryTotal == 0 || metrics.MemoryUsed > metrics.MemoryTotal {
		return sample
	}
	sample.MemoryUsedBytes = &metrics.MemoryUsed
	sample.MemoryMaxBytes = &metrics.MemoryTotal
	sample.Disks = append(sample.Disks, host.DiskProbe{Name: "guest-total", ReadBytesSec: &metrics.DiskRead, WriteBytesSec: &metrics.DiskWrite})
	sample.Interfaces = []host.LinkProbe{{Name: "guest-total", RxBytesSec: &metrics.NetworkRx, TxBytesSec: &metrics.NetworkTx}}
	sample.Unavailable = nil
	return sample
}

const linuxProbe = `set -eu
sample() {
  awk 'NR>2 && $1 != "lo:" {gsub(":", "", $1); rx += $2; tx += $10} END {printf "%.0f %.0f", rx, tx}' /proc/net/dev
  printf ' '
  awk '$3 !~ /^(loop|ram|fd)/ && system("test -d /sys/block/" $3) == 0 {r += $6; w += $10} END {printf "%.0f %.0f\n", r*512, w*512}' /proc/diskstats
}
first=$(sample)
sleep 1
second=$(sample)
set -- $first $second
awk -v rx1="$1" -v tx1="$2" -v r1="$3" -v w1="$4" -v rx2="$5" -v tx2="$6" -v r2="$7" -v w2="$8" '
  /^MemTotal:/ {total=$2*1024}
  /^MemAvailable:/ {available=$2*1024}
  END {printf "{\"memoryUsed\":%.0f,\"memoryTotal\":%.0f,\"diskRead\":%.0f,\"diskWrite\":%.0f,\"networkRx\":%.0f,\"networkTx\":%.0f}\n", total-available,total,(r2>=r1?r2-r1:0),(w2>=w1?w2-w1:0),(rx2>=rx1?rx2-rx1:0),(tx2>=tx1?tx2-tx1:0)}' /proc/meminfo`

const windowsProbe = `$ErrorActionPreference='Stop'
$os=Get-CimInstance Win32_OperatingSystem
$disk=Get-CimInstance Win32_PerfFormattedData_PerfDisk_LogicalDisk | Where-Object Name -eq '_Total' | Select-Object -First 1
$nets=@(Get-CimInstance Win32_PerfFormattedData_Tcpip_NetworkInterface | Where-Object { $_.Name -notmatch 'Loopback' })
$total=[uint64]$os.TotalVisibleMemorySize*1024
$free=[uint64]$os.FreePhysicalMemory*1024
[pscustomobject]@{memoryUsed=($total-$free);memoryTotal=$total;diskRead=[uint64]$disk.DiskReadBytesPersec;diskWrite=[uint64]$disk.DiskWriteBytesPersec;networkRx=[uint64](($nets|Measure-Object BytesReceivedPersec -Sum).Sum);networkTx=[uint64](($nets|Measure-Object BytesSentPersec -Sum).Sum)} | ConvertTo-Json -Compress`

package master

import "time"

// MonitorSample stores the measurements available at a single instant.
type MonitorSample struct {
	InstanceID                        string
	At                                time.Time
	CPU, Memory, NetworkRx, NetworkTx *float64
}

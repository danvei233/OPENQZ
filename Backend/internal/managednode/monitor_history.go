package managednode

import (
	"context"
	"errors"
	"fmt"
	"time"

	"openqz/internal/master"
)

const monitorRetention = 7 * 24 * time.Hour

type MonitorRepository interface {
	ManagedInstances(context.Context) ([]master.Instance, error)
	SaveMonitorSample(context.Context, master.MonitorSample) error
	MonitorSamples(context.Context, string, time.Time) ([]master.MonitorSample, error)
	PruneMonitorSamples(context.Context, time.Time) error
}

// RunMonitorSampler records available values without changing the virtual machine.
func (c *Client) RunMonitorSampler(ctx context.Context, report func(error)) {
	ticker := time.NewTicker(time.Minute)
	defer ticker.Stop()
	for {
		if err := c.collectMonitorSamples(ctx); err != nil && ctx.Err() == nil && report != nil {
			report(err)
		}
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
		}
	}
}

func (c *Client) collectMonitorSamples(ctx context.Context) error {
	if c.History == nil {
		return nil
	}
	instances, err := c.History.ManagedInstances(ctx)
	if err != nil {
		return err
	}
	var failures []error
	for _, instance := range instances {
		if ctx.Err() != nil {
			return ctx.Err()
		}
		if online, ok := c.Hub.(interface{ Online(int64) bool }); ok && !online.Online(instance.ControllerHostID) {
			continue
		}
		probeCtx, cancel := context.WithTimeout(ctx, 12*time.Second)
		values, err := c.PortalOperation(probeCtx, master.Node{}, instance, "monitor", nil)
		cancel()
		if err != nil {
			failures = append(failures, fmt.Errorf("instance %s: %w", instance.ID, err))
			continue
		}
		sample := master.MonitorSample{InstanceID: instance.ID, At: time.Now().UTC()}
		sample.CPU = monitorNumber(values["cpu"])
		sample.Memory = monitorNumber(values["memory"])
		if network, ok := values["NetworkStats"].(map[string]any); ok {
			sample.NetworkRx = monitorNumber(network["BytesReceivedPersec"])
			sample.NetworkTx = monitorNumber(network["BytesSentPersec"])
		}
		if sample.CPU == nil && sample.Memory == nil && sample.NetworkRx == nil && sample.NetworkTx == nil {
			continue
		}
		if err := c.History.SaveMonitorSample(ctx, sample); err != nil {
			failures = append(failures, fmt.Errorf("instance %s: %w", instance.ID, err))
		}
	}
	if err := c.History.PruneMonitorSamples(ctx, time.Now().Add(-monitorRetention)); err != nil {
		failures = append(failures, err)
	}
	return errors.Join(failures...)
}

func monitorNumber(value any) *float64 {
	number, ok := value.(float64)
	if !ok {
		return nil
	}
	return &number
}

func (c *Client) monitorHistory(ctx context.Context, instanceID, action string) (map[string]any, error) {
	samples, err := c.History.MonitorSamples(ctx, instanceID, time.Now().Add(-monitorRetention))
	if err != nil {
		return nil, err
	}
	items := make([]map[string]any, 0, len(samples))
	for _, sample := range samples {
		var value any
		switch action {
		case "history-cpu":
			if sample.CPU != nil {
				value = *sample.CPU
			}
		case "history-memory":
			if sample.Memory != nil {
				value = *sample.Memory
			}
		case "history-network":
			if sample.NetworkTx != nil && sample.NetworkRx != nil {
				value = []float64{*sample.NetworkTx / 1024, *sample.NetworkRx / 1024}
			}
		}
		if value != nil {
			items = append(items, map[string]any{"optime": sample.At.Unix(), "vm_value": value})
		}
	}
	return map[string]any{"items": items, "supported": true}, nil
}

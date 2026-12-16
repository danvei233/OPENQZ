package supervisor

import (
	"context"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"os"
	"os/exec"
	"path/filepath"
	"sync"
	"time"

	"github.com/kardianos/service"
	"openqz/guest/internal/config"
)

const (
	grace    = 4 * time.Second
	maxDelay = 30 * time.Second
)

type Program struct {
	AgentPath  string
	ConfigPath string
	StateDir   string

	mu     sync.Mutex
	cancel context.CancelFunc
	done   chan struct{}
}

func (p *Program) Start(s service.Service) error {
	p.mu.Lock()
	defer p.mu.Unlock()
	if p.cancel != nil {
		return nil
	}
	if _, err := os.Stat(p.AgentPath); err != nil {
		return fmt.Errorf("access guest agent: %w", err)
	}
	if _, err := os.Stat(p.ConfigPath); err != nil {
		return fmt.Errorf("access guest configuration: %w", err)
	}
	if err := os.MkdirAll(p.StateDir, 0700); err != nil {
		return fmt.Errorf("create guest supervisor state: %w", err)
	}
	cfg, err := config.Load(p.ConfigPath)
	if err != nil {
		return err
	}
	self, err := os.Executable()
	if err != nil {
		return err
	}
	if err := cfg.ValidateWorkspace(p.AgentPath, p.ConfigPath, p.StateDir, self); err != nil {
		return err
	}
	if _, err := ReadState(p.StateDir); err != nil {
		return err
	}
	ctx, cancel := context.WithCancel(context.Background())
	p.cancel, p.done = cancel, make(chan struct{})
	done := p.done
	logger, err := s.Logger(nil)
	if err != nil {
		slog.Warn("service logger unavailable", "error", err)
	}
	go func() {
		defer close(done)
		p.run(ctx, logger)
	}()
	return nil
}

func (p *Program) Stop(_ service.Service) error {
	p.mu.Lock()
	defer p.mu.Unlock()
	if p.cancel == nil {
		return nil
	}
	p.cancel()
	select {
	case <-p.done:
		p.cancel, p.done = nil, nil
		return nil
	case <-time.After(grace + 2*time.Second):
		return fmt.Errorf("guest agent stop timed out")
	}
}

func (p *Program) run(ctx context.Context, logger service.Logger) {
	delay := time.Second
	state, err := ReadState(p.StateDir)
	if err != nil {
		slog.Error("read guest supervisor state", "error", err)
		return
	}
	if state.Attempt != nil && state.Attempt.Outcome == "testing" {
		if err := p.clearReleaseIntent(state.Attempt.ID); err != nil {
			slog.Error("clear interrupted guest maintenance intent", "error", err)
			return
		}
		if err := p.recordOutcome(&state, *state.Attempt, "rolled_back", errors.New("supervisor stopped during guest release health checks")); err != nil {
			slog.Error("record interrupted guest rollback", "error", err)
			return
		}
	}
	var candidate *State
	for ctx.Err() == nil {
		started := time.Now()
		configured := p.AgentPath
		if state.Slot != "" {
			configured = slotFile(p.StateDir, state.Slot)
		}
		if candidate != nil {
			configured = slotFile(p.StateDir, candidate.Slot)
		}
		next, err := p.child(ctx, logger, configured, &state, candidate)
		if candidate != nil && state.Slot != candidate.Slot {
			fail := err
			if fail == nil {
				fail = errors.New("candidate exited before completing guest release health checks")
			}
			if saveErr := p.recordOutcome(&state, *candidate.Attempt, "rolled_back", fail); saveErr != nil {
				slog.Error("record guest rollback", "error", saveErr)
			}
		}
		candidate = next
		if ctx.Err() != nil {
			return
		}
		if errors.Is(err, errMaintenance) {
			delay = time.Second
			continue
		}
		if time.Since(started) >= time.Minute {
			delay = time.Second
		}
		message := fmt.Sprintf("guest agent exited (%v), retry in %s", err, delay)
		if logger != nil {
			_ = logger.Warning(message)
		} else {
			slog.Warn(message)
		}
		timer := time.NewTimer(delay)
		select {
		case <-ctx.Done():
			timer.Stop()
		case <-timer.C:
		}
		delay = min(delay*2, maxDelay)
	}
}

var errMaintenance = errors.New("guest maintenance scheduled")

func (p *Program) child(ctx context.Context, logger service.Logger, executable string, state, candidate *State) (*State, error) {
	run, cancel := context.WithCancel(ctx)
	defer cancel()
	var health string
	if candidate != nil {
		health = healthFile(p.StateDir)
		defer os.Remove(health)
	}
	cmd := exec.CommandContext(run, executable, "-config", p.ConfigPath, "-supervised", "-supervisor-state", p.StateDir, "-health-file", health)
	stdin, err := cmd.StdinPipe()
	if err != nil {
		return nil, err
	}
	defer stdin.Close()
	cmd.Cancel = stdin.Close
	cmd.WaitDelay = grace
	if logger != nil && !service.Interactive() {
		cmd.Stdout = logWriter{log: logger.Info}
		cmd.Stderr = logWriter{log: logger.Warning}
	} else {
		cmd.Stdout = os.Stdout
		cmd.Stderr = os.Stderr
	}
	if err := cmd.Start(); err != nil {
		return nil, err
	}
	done := make(chan error, 1)
	go func() { done <- cmd.Wait() }()
	tick := time.NewTicker(250 * time.Millisecond)
	defer tick.Stop()
	expiry := time.NewTimer(75 * time.Second)
	defer expiry.Stop()
	var pulses healthPulses
	for {
		select {
		case err := <-done:
			return nil, err
		case <-ctx.Done():
			cancel()
			<-done
			return nil, ctx.Err()
		case <-expiry.C:
			if candidate != nil {
				cancel()
				<-done
				return nil, errors.New("guest release health check timed out")
			}
		case <-tick.C:
			if candidate != nil {
				info, err := os.Stat(health)
				var pulse time.Time
				if err == nil {
					pulse = info.ModTime()
				}
				if pulses.observe(time.Now(), pulse) {
					if err := writeJSON(p.StateDir, "state.json", *candidate); err != nil {
						cancel()
						<-done
						return nil, err
					}
					*state, candidate = *candidate, nil
				}
				continue
			}
			next, restart, err := p.handleIntent(state)
			if err != nil {
				slog.Warn("guest maintenance rejected", "error", err)
			}
			if restart {
				cancel()
				<-done
				return next, errMaintenance
			}
		}
	}
}

type healthPulses struct {
	first time.Time
	last  time.Time
	count int
}

func (h *healthPulses) observe(now, pulse time.Time) bool {
	if pulse.IsZero() || now.Sub(pulse) > 15*time.Second || pulse.Before(h.last) {
		*h = healthPulses{}
		return false
	}
	if pulse.After(h.last) {
		if pulse.Sub(h.last) > 15*time.Second {
			h.count = 0
			h.first = pulse
		}
		h.last = pulse
		h.count++
	}
	return h.count >= 3 && h.last.Sub(h.first) >= 18*time.Second
}

func (p *Program) handleIntent(state *State) (*State, bool, error) {
	path := filepath.Join(p.StateDir, "intent.json")
	body, err := os.ReadFile(path)
	if errors.Is(err, os.ErrNotExist) {
		return nil, false, nil
	}
	if err != nil {
		return nil, false, err
	}
	i, err := decodeIntent(body)
	if err != nil {
		return nil, false, errors.Join(err, os.Remove(path))
	}
	if i.Action == "restart" {
		err := os.Remove(path)
		return nil, err == nil, err
	}
	id := ReleaseID(i.Manifest)
	if state.Attempt != nil && state.Attempt.ID == id {
		return nil, false, os.Remove(path)
	}
	next, err := p.prepare(i, *state)
	if err != nil {
		if record := p.recordOutcome(state, Attempt{ID: id}, "rejected", err); record != nil {
			return nil, false, errors.Join(err, record)
		}
		return nil, false, errors.Join(err, os.Remove(path))
	}
	if err := p.recordOutcome(state, *next.Attempt, "testing", nil); err != nil {
		return nil, false, err
	}
	if err := os.Remove(path); err != nil {
		return nil, false, errors.Join(err, p.recordOutcome(state, *next.Attempt, "rejected", err))
	}
	return next, true, nil
}

func (p *Program) clearReleaseIntent(id string) error {
	path := filepath.Join(p.StateDir, "intent.json")
	body, err := os.ReadFile(path)
	if errors.Is(err, os.ErrNotExist) {
		return nil
	}
	if err != nil {
		return err
	}
	if i, err := decodeIntent(body); err == nil && i.Action == "update" && ReleaseID(i.Manifest) == id {
		return os.Remove(path)
	}
	return nil
}

func (p *Program) recordOutcome(state *State, attempt Attempt, outcome string, failure error) error {
	attempt.Outcome, attempt.Error = outcome, ""
	if failure != nil {
		attempt.Error = failure.Error()
	}
	next := *state
	next.Attempt = &attempt
	if err := writeJSON(p.StateDir, "state.json", next); err != nil {
		return err
	}
	*state = next
	return nil
}

func (p *Program) prepare(i Intent, state State) (*State, error) {
	cfg, err := config.Load(p.ConfigPath)
	if err != nil {
		return nil, err
	}
	self, err := os.Executable()
	if err != nil {
		return nil, err
	}
	if err := cfg.ValidateWorkspace(p.AgentPath, p.ConfigPath, p.StateDir, self); err != nil {
		return nil, err
	}
	key, err := ReadReleaseKey(cfg.ReleaseKey)
	if err != nil {
		return nil, err
	}
	slot := "a"
	if state.Slot == slot {
		slot = "b"
	}
	r, err := stageRelease(p.StateDir, cfg.FileRoot, slot, i, key, state)
	if err != nil {
		return nil, err
	}
	return &State{Slot: slot, Generation: r.Generation, Version: r.Version,
		Attempt: &Attempt{ID: ReleaseID(i.Manifest), Version: r.Version, Outcome: "installed"}}, nil
}

type logWriter struct {
	log func(...any) error
}

func (w logWriter) Write(data []byte) (int, error) {
	_ = w.log(string(data))
	return len(data), nil
}

var _ io.Writer = logWriter{}

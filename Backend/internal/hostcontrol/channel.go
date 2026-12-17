package hostcontrol

import (
	"context"
	"encoding/json"
	"errors"
	"openqz/domain"
	"strconv"
	"sync"
	"time"

	hostwire "openqz/host-protocol"
)

type Channel interface {
	Send(hostwire.Message) error
	Receive(time.Duration) (hostwire.Message, error)
	Close() error
}

type Hub struct {
	service *Service
	tasks   TaskRepository
	mu      sync.Mutex
	slots   map[int64]*session
}

type session struct {
	channel Channel
	done    chan struct{}
	at      time.Time
	sample  *hostwire.Sample
	queryID string
	reply   chan hostwire.Sample
	pending map[string]chan hostwire.Outcome
}

func NewHub(s *Service, tasks TaskRepository) *Hub {
	return &Hub{service: s, tasks: tasks, slots: map[int64]*session{}}
}

func (h *Hub) Serve(ctx context.Context, ch Channel) error {
	defer ch.Close()
	challenge, err := hostwire.Random()
	if err != nil {
		return err
	}
	if err := ch.Send(hostwire.Message{Kind: "challenge", Version: hostwire.Version, Challenge: challenge, Binding: hostwire.Binding{Master: h.service.id}}); err != nil {
		return err
	}
	msg, err := ch.Receive(8 * time.Second)
	if err != nil {
		return err
	}
	if err := h.service.Authenticate(ctx, msg, challenge); err != nil {
		if errors.Is(err, ErrMissing) || errors.Is(err, ErrAuth) {
			_ = ch.Send(hostwire.Message{Kind: "binding_invalid", Version: hostwire.Version})
		}
		return err
	}
	if msg.Kind == "verify" {
		return ch.Send(hostwire.Message{Kind: "ready", Version: hostwire.Version})
	}
	if msg.Kind == "unbind" {
		if err := h.service.Revoke(ctx, msg.Binding.HostID); err != nil {
			return err
		}
		h.Kick(msg.Binding.HostID)
		return ch.Send(hostwire.Message{Kind: "unbound", Version: hostwire.Version})
	}
	binding := msg.Binding
	id := binding.HostID
	ss := &session{channel: ch, done: make(chan struct{}), pending: map[string]chan hostwire.Outcome{}}
	h.mu.Lock()
	prev := h.slots[id]
	h.slots[id] = ss
	h.mu.Unlock()
	if prev != nil {
		_ = prev.channel.Close()
	}
	defer func() {
		close(ss.done)
		h.mu.Lock()
		defer h.mu.Unlock()
		if h.slots[id] == ss {
			delete(h.slots, id)
		}
	}()
	if err := h.service.Validate(ctx, binding); err != nil {
		return err
	}
	if err := ch.Send(hostwire.Message{Kind: "ready", Version: hostwire.Version}); err != nil {
		return err
	}
	h.mu.Lock()
	ss.at = h.service.now()
	h.mu.Unlock()
	for {
		msg, err := ch.Receive(hostwire.OnlineWindow)
		if err != nil {
			return err
		}
		if msg.Version != hostwire.Version || !validUpdate(msg) {
			return ErrInvalid
		}
		if err := h.service.Validate(ctx, binding); err != nil {
			if errors.Is(err, ErrAuth) || errors.Is(err, ErrMissing) {
				_ = ch.Send(hostwire.Message{Kind: "binding_invalid", Version: hostwire.Version})
			}
			return err
		}
		h.mu.Lock()
		if h.slots[id] != ss {
			h.mu.Unlock()
			return ErrAuth
		}
		ss.at = h.service.now()
		if msg.Kind == "sample" {
			ss.sample = msg.Sample
			if ss.reply != nil && ss.queryID == msg.RequestID {
				select {
				case ss.reply <- *msg.Sample:
				default:
				}
			}
		}
		if msg.Kind == "operation.result" {
			if reply := ss.pending[msg.RequestID]; reply != nil {
				select {
				case reply <- *msg.Outcome:
				default:
				}
			}
		}
		h.mu.Unlock()
		if msg.Kind == "heartbeat" {
			if err := ch.Send(hostwire.Message{Kind: "heartbeat.ack", Version: hostwire.Version}); err != nil {
				return err
			}
		}
	}
}

func validUpdate(msg hostwire.Message) bool {
	switch msg.Kind {
	case "heartbeat":
		return true
	case "sample":
		return validSample(msg.Sample)
	case "operation.result":
		_, err := hostwire.Decode(msg.RequestID, 32)
		return err == nil && msg.Outcome != nil && msg.Outcome.Valid()
	}
	return false
}

func (h *Hub) Close() {
	h.mu.Lock()
	channels := make([]Channel, 0, len(h.slots))
	for _, ss := range h.slots {
		channels = append(channels, ss.channel)
	}
	h.mu.Unlock()
	for _, ch := range channels {
		_ = ch.Close()
	}
}

func validSample(s *hostwire.Sample) bool {
	if s == nil || s.At.IsZero() || len(s.HostError) > 8192 || len(s.VMsError) > 8192 {
		return false
	}
	for i, v := range []json.RawMessage{s.Host, s.Instances} {
		first := []byte{'{', '['}[i]
		if len(v) > 0 && (!json.Valid(v) || v[0] != first) {
			return false
		}
	}
	return true
}

func (h *Hub) CheckPlacement(ctx context.Context, id int64, node, platform string) error {
	v, e := h.service.repo.ActiveHost(ctx, id)
	if e != nil || v.Platform != platform || v.NodeID <= 0 || strconv.FormatInt(v.NodeID, 10) != node || !h.Online(id) {
		return domain.ErrPlacement
	}
	_, line, e := h.service.repo.PlacementNode(ctx, v.NodeID)
	if e != nil || line == 0 || v.LineID != line {
		return domain.ErrPlacement
	}
	return nil
}

func (h *Hub) Online(id int64) bool {
	h.mu.Lock()
	defer h.mu.Unlock()
	ss := h.slots[id]
	return ss != nil && h.service.now().Sub(ss.at) < hostwire.OnlineWindow
}

func (h *Hub) Kick(id int64) {
	h.mu.Lock()
	ss := h.slots[id]
	h.mu.Unlock()
	if ss != nil {
		_ = ss.channel.Close()
	}
}

func (h *Hub) Sample(ctx context.Context, id int64, refresh bool) (*hostwire.Sample, error) {
	if _, err := h.service.repo.ActiveHost(ctx, id); err != nil {
		return nil, err
	}
	h.mu.Lock()
	ss := h.slots[id]
	if ss == nil || h.service.now().Sub(ss.at) >= hostwire.OnlineWindow {
		h.mu.Unlock()
		return nil, ErrOffline
	}
	if !refresh {
		res := ss.sample
		h.mu.Unlock()
		return res, nil
	}
	if ss.reply != nil {
		h.mu.Unlock()
		return nil, ErrLimit
	}
	request, err := hostwire.Random()
	if err != nil {
		h.mu.Unlock()
		return nil, err
	}
	reply := make(chan hostwire.Sample, 1)
	ss.queryID, ss.reply = request, reply
	h.mu.Unlock()
	defer func() {
		h.mu.Lock()
		ss.queryID, ss.reply = "", nil
		h.mu.Unlock()
	}()
	if err := ss.channel.Send(hostwire.Message{Kind: "sample.request", Version: hostwire.Version, RequestID: request}); err != nil {
		return nil, err
	}
	select {
	case <-ctx.Done():
		return nil, ctx.Err()
	case <-ss.done:
		return nil, ErrOffline
	case v := <-reply:
		return &v, nil
	}
}

// call correlates one response with one authenticated connection. An outcome is
// a provider result. Transport errors are returned separately for task retries.
func (h *Hub) call(ctx context.Context, id int64, op hostwire.Operation) (hostwire.Outcome, error) {
	request, err := hostwire.Random()
	if err != nil {
		return hostwire.Outcome{}, err
	}
	reply := make(chan hostwire.Outcome, 1)
	h.mu.Lock()
	ss := h.slots[id]
	if ss == nil || h.service.now().Sub(ss.at) >= hostwire.OnlineWindow {
		h.mu.Unlock()
		return hostwire.Outcome{}, ErrOffline
	}
	if len(ss.pending) >= 16 {
		h.mu.Unlock()
		return hostwire.Outcome{}, ErrLimit
	}
	ss.pending[request] = reply
	h.mu.Unlock()
	defer func() {
		h.mu.Lock()
		delete(ss.pending, request)
		h.mu.Unlock()
	}()
	if err := ss.channel.Send(hostwire.Message{Kind: "operation", Version: hostwire.Version, RequestID: request, Operation: &op}); err != nil {
		return hostwire.Outcome{}, err
	}
	select {
	case <-ctx.Done():
		return hostwire.Outcome{}, ctx.Err()
	case <-ss.done:
		return hostwire.Outcome{}, ErrOffline
	case result := <-reply:
		return result, nil
	}
}

func (h *Hub) Query(ctx context.Context, id int64, op hostwire.Operation) (hostwire.Outcome, error) {
	action, err := op.Validate()
	if err != nil {
		return hostwire.Outcome{}, errors.Join(ErrInvalid, err)
	}
	if op.Action == "panel.request" || op.Action == "console.tunnel" {
		return hostwire.Outcome{}, errors.Join(ErrInvalid, errors.New("panel requests require a panel session"))
	}
	if action.Mutation {
		return hostwire.Outcome{}, errors.Join(ErrInvalid, errors.New("submit mutations through the host tasks endpoint"))
	}
	if _, err := h.service.repo.ActiveHost(ctx, id); err != nil {
		return hostwire.Outcome{}, err
	}
	return h.call(ctx, id, op)
}

// ConsoleRequest is called after the VM console session is authorized.
func (h *Hub) ConsoleRequest(ctx context.Context, id int64, params json.RawMessage) (hostwire.Outcome, error) {
	op := hostwire.Operation{Action: "console.tunnel", Params: params}
	if _, err := op.Validate(); err != nil {
		return hostwire.Outcome{}, errors.Join(ErrInvalid, err)
	}
	if _, err := h.service.repo.ActiveHost(ctx, id); err != nil {
		return hostwire.Outcome{}, err
	}
	return h.call(ctx, id, op)
}

// PanelRequest is invoked after the HTTP panel session has been authorized.
func (h *Hub) PanelRequest(ctx context.Context, id int64, params json.RawMessage) (hostwire.Outcome, error) {
	op := hostwire.Operation{Action: "panel.request", Params: params}
	if _, err := op.Validate(); err != nil {
		return hostwire.Outcome{}, errors.Join(ErrInvalid, err)
	}
	if _, err := h.service.repo.ActiveHost(ctx, id); err != nil {
		return hostwire.Outcome{}, err
	}
	return h.call(ctx, id, op)
}

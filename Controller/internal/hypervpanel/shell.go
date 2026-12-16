package hypervpanel

import (
	"crypto/rand"
	"encoding/hex"
	"errors"
	"io"
	"sync"
	"time"
)

const (
	shellLimit       = 4
	shellIdleTimeout = 30 * time.Minute
	shellOutputLimit = 256 << 10
	shellChunk       = 12 << 10
)

type interactiveConsole interface {
	io.ReadWriteCloser
	Resize(int, int) error
}
type shellSession struct {
	mu       sync.Mutex
	console  interactiveConsole
	output   []byte
	closed   bool
	lastUsed time.Time
	space    *sync.Cond
	once     sync.Once
}
type shellManager struct {
	mu       sync.Mutex
	sessions map[string]*shellSession
}

func (m *shellManager) start() (string, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.expireLocked()
	if len(m.sessions) >= shellLimit {
		return "", errors.New("宿主机 Shell 会话已达到上限，请先关闭一个会话")
	}

	var random [24]byte
	if _, err := rand.Read(random[:]); err != nil {
		return "", err
	}
	id := hex.EncodeToString(random[:])
	c, err := newInteractiveConsole()
	if err != nil {
		return "", err
	}
	v := &shellSession{console: c, lastUsed: time.Now()}
	v.space = sync.NewCond(&v.mu)
	if m.sessions == nil {
		m.sessions = make(map[string]*shellSession)
	}
	m.sessions[id] = v
	go v.pump()
	go func() {
		ticker := time.NewTicker(time.Minute)
		defer ticker.Stop()
		for range ticker.C {
			m.mu.Lock()
			if m.sessions[id] != v {
				m.mu.Unlock()
				return
			}
			m.expireLocked()
			m.mu.Unlock()
		}
	}()
	return id, nil
}
func (s *shellSession) pump() {
	buf := make([]byte, 8192)
	for {
		n, e := s.console.Read(buf)
		s.mu.Lock()
		for !s.closed && len(s.output)+n > shellOutputLimit {
			s.space.Wait()
		}
		if !s.closed {
			s.output = append(s.output, buf[:n]...)
		}
		done := s.closed || e != nil
		if done {
			s.closed = true
		}
		s.mu.Unlock()
		if done {
			return
		}
	}
}
func (m *shellManager) lookup(id string) (*shellSession, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.expireLocked()
	session := m.sessions[id]
	if session == nil {
		return nil, errors.New("宿主机 Shell 会话已关闭或过期")
	}
	session.mu.Lock()
	session.lastUsed = time.Now()
	session.mu.Unlock()
	return session, nil
}

func (m *shellManager) expireLocked() {
	now := time.Now()
	for id, session := range m.sessions {
		session.mu.Lock()
		expired := now.Sub(session.lastUsed) >= shellIdleTimeout
		session.mu.Unlock()
		if expired {
			delete(m.sessions, id)
			session.stop()
		}
	}
}

func (s *shellSession) write(input string) error {
	if len(input) > 8192 {
		return errors.New("Shell 输入过长")
	}
	_, e := io.WriteString(s.console, input)
	return e
}
func (s *shellSession) read() ([]byte, bool) {
	s.mu.Lock()
	defer s.mu.Unlock()
	n := min(shellChunk, len(s.output))
	b := append([]byte{}, s.output[:n]...)
	s.output = s.output[n:]
	s.space.Broadcast()
	return b, s.closed && len(s.output) == 0
}
func (s *shellSession) stop() {
	s.once.Do(func() { s.mu.Lock(); s.closed = true; s.space.Broadcast(); s.mu.Unlock(); _ = s.console.Close() })
}
func (m *shellManager) close(id string) {
	m.mu.Lock()
	session := m.sessions[id]
	delete(m.sessions, id)
	m.mu.Unlock()
	if session != nil {
		session.stop()
	}
}

func (m *shellManager) closeAll() {
	m.mu.Lock()
	sessions := m.sessions
	m.sessions = nil
	m.mu.Unlock()
	for _, session := range sessions {
		session.stop()
	}
}

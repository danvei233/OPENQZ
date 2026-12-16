package master

import (
	"context"
	"sync"
	"sync/atomic"
	"testing"
	"time"
)

func TestPortSnapshotCoalescesAndDiscardsLateReplies(t *testing.T) {
	s := New(nil, nil)
	var calls atomic.Int32
	block, entered := make(chan struct{}), make(chan struct{})
	read := func(context.Context, int64) (int, int, []int, error) {
		n := calls.Add(1)
		if n == 1 {
			close(entered)
			<-block
		}
		return 3000, 4000, []int{3000 + int(n)}, nil
	}
	done := make(chan struct{})
	go func() { defer close(done); _, _ = s.readPortRange(context.Background(), 1, read) }()
	<-entered
	s.invalidatePorts(Node{}, Instance{ControllerHostID: 1, ControllerInstanceID: 2})
	var wg sync.WaitGroup
	for range 40 {
		wg.Add(1)
		go func() {
			defer wg.Done()
			r, err := s.readPortRange(context.Background(), 1, read)
			if err != nil || !r.occupied[3002] {
				t.Errorf("snapshot=%v err=%v", r, err)
			}
		}()
	}
	wg.Wait()
	close(block)
	<-done
	r, err := s.readPortRange(context.Background(), 1, read)
	if err != nil || !r.occupied[3002] || calls.Load() != 2 {
		t.Fatalf("snapshot=%v, calls=%d", r, calls.Load())
	}
	s.Now = func() time.Time { return time.Now().Add(5 * time.Second) }
	if _, err = s.readPortRange(context.Background(), 1, read); err != nil || calls.Load() != 3 {
		t.Fatal("expired snapshot reused")
	}
}

package cron

import (
	"context"
	"sync/atomic"
	"testing"
	"time"
)

// A job slower than its interval is not started again on top of itself.
func TestJobDoesNotOverlapItself(t *testing.T) {
	s := NewScheduler(context.Background())
	var running, max, runs int32
	if _, err := s.AddFunc("@every 1s", func() {
		n := atomic.AddInt32(&running, 1)
		atomic.AddInt32(&runs, 1)
		for {
			m := atomic.LoadInt32(&max)
			if n <= m || atomic.CompareAndSwapInt32(&max, m, n) {
				break
			}
		}
		time.Sleep(2500 * time.Millisecond)
		atomic.AddInt32(&running, -1)
	}); err != nil {
		t.Fatal(err)
	}
	s.Start()
	time.Sleep(4200 * time.Millisecond)
	s.Shutdown()

	if got := atomic.LoadInt32(&max); got != 1 {
		t.Fatalf("%d copies of one job ran at once", got)
	}
	// It is skipped while busy, not stopped: it runs again once free.
	if got := atomic.LoadInt32(&runs); got < 2 {
		t.Fatalf("job ran %d times in four seconds, want it to run again after finishing", got)
	}
}

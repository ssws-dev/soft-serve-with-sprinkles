package test

import (
	"fmt"
	"net"
	"sync"
	"testing"
)

// TestReservePortsAreExclusive: concurrent reservations never share a port,
// every port can be bound, and a released block can be reserved again.
func TestReservePortsAreExclusive(t *testing.T) {
	const workers, perWorker = 16, 20
	var mu sync.Mutex
	held := map[int]bool{}
	var wg sync.WaitGroup
	for w := 0; w < workers; w++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			for i := 0; i < perWorker; i++ {
				ports, release, err := ReservePorts(4)
				if err != nil {
					t.Error(err)
					return
				}
				mu.Lock()
				for _, p := range ports {
					if held[p] {
						t.Errorf("port %d reserved twice", p)
					}
					held[p] = true
				}
				mu.Unlock()
				for _, p := range ports {
					if p < blockBase || p >= blockLimit {
						t.Errorf("port %d outside the reserved range", p)
					}
					l, err := net.Listen("tcp", fmt.Sprintf("127.0.0.1:%d", p))
					if err != nil {
						t.Errorf("reserved port %d cannot be bound: %v", p, err)
						continue
					}
					l.Close() //nolint:errcheck
				}
				mu.Lock()
				for _, p := range ports {
					delete(held, p)
				}
				mu.Unlock()
				release()
			}
		}()
	}
	wg.Wait()

	if _, _, err := ReservePorts(0); err == nil {
		t.Error("ReservePorts(0) should fail")
	}
	if _, _, err := ReservePorts(blockSize); err == nil {
		t.Error("asking for a whole block should fail: one port is the lock")
	}
}

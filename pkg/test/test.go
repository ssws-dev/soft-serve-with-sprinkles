package test

import (
	"errors"
	"fmt"
	"math/rand/v2"
	"net"
	"sync"
)

var (
	used = map[int]struct{}{}
	lock sync.Mutex
)

// RandomPort returns a random port number.
// This is mainly used for testing.
func RandomPort() int {
	addr, _ := net.Listen("tcp", ":0") //nolint:gosec,noctx
	_ = addr.Close()
	port := addr.Addr().(*net.TCPAddr).Port
	lock.Lock()

	if _, ok := used[port]; ok {
		lock.Unlock()
		return RandomPort()
	}

	used[port] = struct{}{}
	lock.Unlock()
	return port
}

// Port blocks. ReservePorts hands out ports that no other test process on
// the machine will be given while the reservation is held.
//
// RandomPort asks the kernel for a free port and releases it before the
// server under test binds it. Nothing owns the port in between, so another
// process can take it: a second test run sharing the host's network (CI runs
// its jobs that way), or any outgoing connection, since the kernel hands out
// the same range for those. The test then talks to somebody else's listener
// and fails with errors such as "ssh: handshake failed: EOF".
//
// A reservation is a block of consecutive ports below the kernel's ephemeral
// range (32768 and up on Linux), so outgoing connections never land in it.
// The first port of the block is bound and held for as long as the
// reservation lives: the kernel refuses a second bind, which is what keeps
// two processes from picking the same block. The remaining ports are the
// ones returned.
const (
	blockBase  = 20000
	blockLimit = 32000
	// blockSize is one lock port plus the most ports a caller may ask for.
	blockSize = 8
)

// ReservePorts returns n free ports and a function that releases them. Call
// release when the servers using the ports have stopped.
func ReservePorts(n int) (ports []int, release func(), err error) {
	if n < 1 || n >= blockSize {
		return nil, nil, fmt.Errorf("test: can reserve 1 to %d ports, not %d", blockSize-1, n)
	}
	blocks := (blockLimit - blockBase) / blockSize
	for attempt := 0; attempt < 4*blocks; attempt++ {
		first := blockBase + rand.IntN(blocks)*blockSize                   //nolint:gosec
		hold, err := net.Listen("tcp", fmt.Sprintf("127.0.0.1:%d", first)) //nolint:gosec,noctx
		if err != nil {
			continue // another process holds this block
		}
		ports = ports[:0]
		for p := first + 1; p <= first+n; p++ {
			// Something unrelated may already listen inside the block.
			l, err := net.Listen("tcp", fmt.Sprintf("127.0.0.1:%d", p)) //nolint:gosec,noctx
			if err != nil {
				break
			}
			_ = l.Close()
			ports = append(ports, p)
		}
		if len(ports) != n {
			_ = hold.Close()
			continue
		}
		return ports, func() { _ = hold.Close() }, nil
	}
	return nil, nil, errors.New("test: no free port block")
}

package git

import (
	"bytes"
	"context"
	"strings"
	"testing"
	"time"
)

func TestClientGone(t *testing.T) {
	gone, cancel := context.WithCancel(context.Background())
	cancel()
	if !ClientGone(gone) {
		t.Error("a cancelled context is a client that went away")
	}

	// The connection closing a moment after git failed still counts.
	soon, cancelSoon := context.WithCancel(context.Background())
	defer cancelSoon()
	time.AfterFunc(clientGoneGrace/5, cancelSoon)
	if !ClientGone(soon) {
		t.Error("a context that ends within the grace period was not seen")
	}

	start := time.Now()
	if ClientGone(context.Background()) {
		t.Error("a live connection was reported as gone")
	}
	if waited := time.Since(start); waited < clientGoneGrace || waited > 4*clientGoneGrace {
		t.Errorf("waited %v for a live connection, want about %v", waited, clientGoneGrace)
	}
}

func TestHangupWatcher(t *testing.T) {
	var out bytes.Buffer
	h := &HangupWatcher{W: &out}
	if h.HungUp() {
		t.Fatal("nothing written yet")
	}
	// Other failures are not hang-ups, however much is written.
	for i := 0; i < 200; i++ {
		h.Write([]byte("error: object file is empty\nfatal: loose object is corrupt\n")) //nolint:errcheck
	}
	if h.HungUp() {
		t.Fatal("a corrupt repository was taken for a hang-up")
	}
	// The message may arrive in pieces, after a lot of other output.
	h.Write([]byte("fatal: the remote end ")) //nolint:errcheck
	h.Write([]byte("hung up unexpectedly\n")) //nolint:errcheck
	if !h.HungUp() {
		t.Fatal("git's hang-up message was not noticed")
	}
	if !strings.HasSuffix(out.String(), "fatal: the remote end hung up unexpectedly\n") || out.Len() < 10000 {
		t.Fatal("stderr was not passed through whole")
	}
}

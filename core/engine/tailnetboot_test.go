package engine

import (
	"bytes"
	"context"
	"testing"
	"time"
)

// What `tailscale status --json` says just after boot, before the network
// is up: no error, no peers, no suffix.
const tailnetNoState = `{"Version":"1.106.6","BackendState":"NoState","MagicDNSSuffix":"","CurrentTailnet":null,"Self":{"DNSName":"","HostName":"box","TailscaleIPs":null},"Peer":null}`

// The first poll after boot can come before tailscaled is up. Its empty
// status must not replace the known tailnet: that took the device names out
// of the config until the next poll, a minute later.
func TestTailnetStartingKeepsConfig(t *testing.T) {
	h := newHarness(t)
	ctx := context.Background()
	status, _ := h.tailnet.Status(ctx)
	h.apply("initial")
	if r, err := h.e.RefreshTailnet(ctx); err != nil || len(r.Tailnet.Peers) == 0 {
		t.Fatalf("setup: %+v %v", r, err)
	}
	disk := h.disk()
	hist, _ := h.history()
	want, _ := h.e.cachedTailnet()

	for _, state := range []string{"NoState", "Starting"} {
		h.tailnet.set(bytes.Replace([]byte(tailnetNoState), []byte("NoState"), []byte(state), 1))
		r, err := h.e.RefreshTailnet(ctx)
		if err != nil || r.Changed || r.Apply != nil {
			t.Errorf("%s: %+v %v", state, r, err)
		}
		if len(r.Tailnet.Peers) != len(want.PeerShortNames) || r.Tailnet.Suffix != want.MagicDNSSuffix {
			t.Errorf("%s: reported tailnet %+v", state, r.Tailnet)
		}
		if got, _ := h.e.cachedTailnet(); !sameTailnet(got, want) {
			t.Errorf("%s: cache replaced: %+v", state, got)
		}
	}
	// Up again with the same tailnet: still nothing to do.
	h.tailnet.set(status)
	if r, err := h.e.RefreshTailnet(ctx); err != nil || r.Changed {
		t.Errorf("running again: %+v %v", r, err)
	}
	if !bytes.Equal(h.disk(), disk) {
		t.Error("config rewritten")
	}
	if now, _ := h.history(); len(now) != len(hist) {
		t.Errorf("%d history entries, had %d", len(now), len(hist))
	}
}

// Stopped is a lasting state (the user turned Tailscale off), not a start.
func TestTailnetStoppedIsNotStarting(t *testing.T) {
	h := newHarness(t)
	h.tailnet.set(bytes.Replace([]byte(tailnetNoState), []byte("NoState"), []byte("Stopped"), 1))
	if _, starting, err := h.e.refreshTailnet(context.Background()); err != nil || starting {
		t.Errorf("starting=%v %v", starting, err)
	}
}

// An apply with no cache yet, while tailscaled is starting, must not leave
// an empty tailnet in the cache.
func TestTailnetStartingNotCachedByApply(t *testing.T) {
	h := newHarness(t)
	h.tailnet.set([]byte(tailnetNoState))
	h.apply("initial")
	if info, ok := h.e.cachedTailnet(); ok {
		t.Errorf("cached %+v", info)
	}
}

// The loop asks a starting tailscaled again soon, not a poll interval (60 s)
// later.
func TestTailnetPollRetriesWhileStarting(t *testing.T) {
	h := newHarness(t)
	status, _ := h.tailnet.Status(context.Background())
	h.tailnet.set([]byte(tailnetNoState))
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan struct{})
	go func() { defer close(done); h.e.pollTailnet(ctx, 5*time.Millisecond) }()
	defer func() { cancel(); <-done }()

	polled := func(what string, ok func() bool) {
		t.Helper()
		for end := time.Now().Add(10 * time.Second); !ok(); time.Sleep(2 * time.Millisecond) {
			if time.Now().After(end) {
				t.Fatal(what)
			}
		}
	}
	polled("no poll while starting", func() bool {
		h.e.mu.Lock()
		defer h.e.mu.Unlock()
		return !h.e.tailnet.LastPoll.IsZero()
	})
	if _, ok := h.e.cachedTailnet(); ok {
		t.Error("the starting status was cached")
	}
	h.tailnet.set(status)
	polled("not asked again", func() bool { _, ok := h.e.cachedTailnet(); return ok })
}

func TestTailnetWait(t *testing.T) {
	const s = time.Second
	for i, want := range []time.Duration{2 * s, 4 * s, 8 * s, 16 * s, 32 * s, 60 * s, 60 * s} {
		if got := tailnetWait(60*s, tailnetRetryFirst, i); got != want {
			t.Errorf("retry %d: %v, want %v", i, got, want)
		}
	}
	if got := tailnetWait(s, tailnetRetryFirst, 0); got != s {
		t.Errorf("short interval: %v", got)
	}
	if got := tailnetWait(60*s, tailnetRetryFirst, 1<<30); got != 60*s {
		t.Errorf("many retries: %v", got)
	}
}

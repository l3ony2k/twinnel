package engine

import (
	"bytes"
	"context"
	"encoding/json"
	"slices"
	"strings"
	"time"

	"github.com/l3ony2k/twinnel/core/config"
	"github.com/l3ony2k/twinnel/core/rpc"
	"github.com/l3ony2k/twinnel/core/store"
)

const tailnetCache = "tailnet.json"

func (e *Engine) cachedTailnet() (config.TailnetInfo, bool) {
	var info config.TailnetInfo
	if err := e.Store.ReadJSON(tailnetCache, &info); err != nil {
		return config.TailnetInfo{}, false
	}
	return info, true
}

func (e *Engine) saveTailnet(info config.TailnetInfo) {
	info.Resolver = "" // comes from settings at compose time
	if err := e.Store.WriteJSON(tailnetCache, info); err != nil {
		e.log().Warn("save tailnet cache", "err", err)
	}
}

// sameTailnet compares the whole value through its JSON form (the form it
// is cached in), so fields added to TailnetInfo later are covered too.
func sameTailnet(a, b config.TailnetInfo) bool {
	a.Resolver, b.Resolver = "", ""
	ja, err1 := json.Marshal(a)
	jb, err2 := json.Marshal(b)
	return err1 == nil && err2 == nil && bytes.Equal(ja, jb)
}

// tailnetIface looks up the Tailscale interface. Only utun* names count:
// while tailscaled is down the route to 100.100.100.100 follows the default
// route (en0), which must not be used. On failure prev is kept, so a
// transient lookup error doesn't re-apply the config.
func (e *Engine) tailnetIface(ctx context.Context, prev string) string {
	if e.TailnetInterface == nil {
		return ""
	}
	ctx, cancel := context.WithTimeout(ctx, 5*time.Second)
	defer cancel()
	name, err := e.TailnetInterface(ctx)
	name = strings.TrimSpace(name)
	if err != nil || !isTunnelIface(name) {
		if err != nil {
			e.log().Debug("tailnet interface lookup", "err", err)
		}
		return prev
	}
	return name
}

// maxSearchDomains is how many search domains are remembered.
const maxSearchDomains = 8

// searchDomains adds the current network's search domains to the ones seen
// before. Those are kept, so going back and forth between two networks does
// not re-apply the config each time; the oldest go first when full.
func (e *Engine) searchDomains(ctx context.Context, seen []string) []string {
	if e.SearchDomains == nil {
		return seen
	}
	ctx, cancel := context.WithTimeout(ctx, 5*time.Second)
	defer cancel()
	now, err := e.SearchDomains(ctx)
	if err != nil {
		e.log().Debug("search domains", "err", err)
		return seen
	}
	now = config.CleanSearchDomains(now)
	if len(now) > maxSearchDomains {
		now = now[:maxSearchDomains]
	}
	out := config.CleanSearchDomains(slices.Concat(seen, now))
	for i := 0; len(out) > maxSearchDomains; {
		if slices.Contains(now, out[i]) {
			i++
			continue
		}
		out = slices.Delete(out, i, i+1)
	}
	return out
}

func isTunnelIface(name string) bool {
	// utunN on macOS, tailscale0 on Linux, "Tailscale" on Windows.
	return strings.HasPrefix(name, "utun") || strings.HasPrefix(name, "tailscale") || name == "Tailscale"
}

// RefreshTailnet reads `tailscale status --json`. When the peers or the
// MagicDNS suffix changed, the cache is updated and, with coexist and
// auto-apply on, the config is composed and applied again. Auto-apply only
// re-applies: before Twinnel has applied anything (no history) a change is
// recorded but nothing is applied, so the first poll of a new helper, which
// always reports a change (there is no cache yet), never applies a config
// on its own, possibly half-way through the user's setup.
// While tailscaled is starting its status is empty: nothing changes then.
func (e *Engine) RefreshTailnet(ctx context.Context) (rpc.TailnetRefreshResult, error) {
	out, _, err := e.refreshTailnet(ctx)
	return out, err
}

// refreshTailnet is RefreshTailnet; starting says that tailscaled was still
// starting, so the caller should ask again soon.
func (e *Engine) refreshTailnet(ctx context.Context) (out rpc.TailnetRefreshResult, starting bool, err error) {
	if e.Tailnet == nil {
		return out, false, rpc.Errorf(rpc.CodeFailed, "no tailscale status source")
	}
	raw, err := e.Tailnet.Status(ctx)
	now := e.now().UTC()
	var info config.TailnetInfo
	if err == nil {
		info, err = config.TailnetInfoFromStatus(raw)
	}
	if err != nil {
		e.mu.Lock()
		e.tailnet.LastPoll, e.tailnet.Error = now, err.Error()
		e.mu.Unlock()
		return out, false, err
	}
	if config.TailnetStarting(raw) {
		return e.keepTailnet(now)
	}
	e.tailnetMu.Lock()
	old, had := e.cachedTailnet()
	info.Interface = e.tailnetIface(ctx, old.Interface)
	info.SearchDomains = e.searchDomains(ctx, old.SearchDomains)
	out.Changed = !had || !sameTailnet(old, info)
	if out.Changed {
		e.saveTailnet(info)
	}
	e.tailnetMu.Unlock()
	// Decide about the auto-apply before the poll shows in status.get, so
	// a client that saw this poll knows it can no longer start an apply.
	st, serr := e.Store.Settings()
	if serr != nil {
		return out, false, serr
	}
	_, active := st.ActiveSubscription()
	autoApply := out.Changed && active && st.Tailscale.Coexist && *st.AutoApply && st.Drift == nil && e.appliedBefore()
	out.Tailnet = rpc.TailnetStatus{Peers: info.PeerShortNames, Suffix: info.MagicDNSSuffix, Interface: info.Interface, LastPoll: now}
	e.mu.Lock()
	e.tailnet = out.Tailnet
	e.mu.Unlock()
	out.Tailnet.Coexist = st.Tailscale.Coexist
	if out.Changed {
		e.publish(rpc.EventTailnetChanged, out.Tailnet)
		ap := rpc.ApplyParams{Reason: "tailnet changed", ReasonCode: store.ReasonTailnet}
		if autoApply && !e.adopting.Load() && !e.holdAutoApply(ctx, ap) {
			r, _ := e.Apply(ctx, ap)
			out.Apply = r
		}
	}
	return out, false, nil
}

// keepTailnet answers a poll made while tailscaled was starting with the
// tailnet known from before.
func (e *Engine) keepTailnet(now time.Time) (out rpc.TailnetRefreshResult, starting bool, err error) {
	st, err := e.Store.Settings()
	if err != nil {
		return out, true, err
	}
	e.tailnetMu.Lock()
	info, _ := e.cachedTailnet()
	e.tailnetMu.Unlock()
	out.Tailnet = rpc.TailnetStatus{Peers: info.PeerShortNames, Suffix: info.MagicDNSSuffix, Interface: info.Interface, LastPoll: now}
	e.mu.Lock()
	e.tailnet = out.Tailnet
	e.mu.Unlock()
	out.Tailnet.Coexist = st.Tailscale.Coexist
	return out, true, nil
}

// appliedBefore: Twinnel has written a config before (any history entry).
func (e *Engine) appliedBefore() bool {
	_, ok, err := e.Store.LatestHistory()
	return ok && err == nil
}

// tailnetRetryFirst is the first wait before asking a starting tailscaled
// again. It is usually up within seconds of the network.
const tailnetRetryFirst = 2 * time.Second

// tailnetWait is how long the poll loop waits: the poll interval, or while
// tailscaled is starting first, doubled for each earlier retry, up to the
// interval (it stays in that state for as long as there is no network).
func tailnetWait(interval, first time.Duration, retries int) time.Duration {
	wait := first
	for ; retries > 0 && wait < interval; retries-- {
		wait *= 2
	}
	return min(wait, interval)
}

func (e *Engine) tailnetLoop(ctx context.Context) { e.pollTailnet(ctx, tailnetRetryFirst) }

func (e *Engine) pollTailnet(ctx context.Context, retryFirst time.Duration) {
	if e.Tailnet == nil {
		return
	}
	retries := 0
	for {
		st, err := e.Store.Settings()
		interval := time.Minute
		if err == nil {
			interval = time.Duration(st.Tailscale.PollSeconds) * time.Second
			if st.Tailscale.Coexist {
				_, starting, err := e.refreshTailnet(ctx)
				if err != nil && ctx.Err() == nil {
					e.log().Debug("tailnet poll", "err", err)
				}
				if starting {
					interval = tailnetWait(interval, retryFirst, retries)
					retries++
				} else {
					retries = 0
				}
			}
		}
		select {
		case <-ctx.Done():
			return
		case <-time.After(interval):
		}
	}
}

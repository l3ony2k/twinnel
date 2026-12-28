package main

import (
	"net/netip"
	"testing"
	"time"

	"github.com/egoist/mygo/ui"

	"github.com/l3ony2k/twinnel/core/i18n"
	"github.com/l3ony2k/twinnel/core/status"
)

// A value that can't be read leaves its label on the card, never a hole:
// the DNS mode without the helper says what it needs.
func TestOverviewRowsKeepTheirLabels(t *testing.T) {
	i18n.Set("zh-Hans")
	resetFlags()
	a, _ := layoutApp(t)
	snap := a.shotSnap
	a.shotSnap = func(s *status.Snapshot) {
		snap(s)
		s.Helper = status.Helper{State: status.HelperNotInstalled}
		s.Mihomo.DNSMode, s.Mihomo.Process, s.Tailscale.Process = "", nil, nil
		s.Tailscale.State.KeyExpiry = nil
	}
	var m, ts ovRows
	tr := ui.NewTester(func(c *ui.Context) {
		s := a.mon.Snapshot()
		a.shotSnap(&s)
		m, ts = a.mihomoRows(c, s), a.tsCardRows(c, s)
		m[slotDNS]()
	}, 400, 200)
	tr.Frame()
	for _, k := range []ovSlot{slotState, slotProcess, slotUptime, slotExit, slotDNS, slotAddr} {
		if m[k] == nil || ts[k] == nil {
			t.Errorf("slot %d: mihomo %v, tailscale %v", k, m[k] != nil, ts[k] != nil)
		}
	}
	if !tr.HasText(i18n.T.OvDNS) || !tr.HasText(i18n.T.NeedsHelper) {
		t.Error("the DNS row does not say it needs the helper")
	}
}

// The two cards have as many rows whether or not the Tailscale key
// expires; one about to is said on 状态, with the way to renew it.
func TestOverviewKeyExpiryKeepsRowsLevel(t *testing.T) {
	i18n.Set("zh-Hans")
	resetFlags()
	a, base := layoutApp(t)
	for _, tc := range []struct {
		name string
		left time.Duration // 0: never expires
		warn bool
	}{{"never", 0, false}, {"far", 90 * 24 * time.Hour, false}, {"soon", 3*24*time.Hour + time.Hour, true}} {
		s := base
		s.Tailscale.State.KeyExpiry = nil
		if tc.left > 0 {
			exp := s.Time.Add(tc.left)
			s.Tailscale.State.KeyExpiry = &exp
		}
		s.Tailscale.State.Self.IPs = []netip.Addr{netip.MustParseAddr("100.64.0.1")}
		var m, ts ovRows
		tr := ui.NewTester(func(c *ui.Context) {
			m, ts = a.mihomoRows(c, s), a.tsCardRows(c, s)
			ts[slotState]()
		}, 260, 100)
		tr.Frame()
		if len(m) != len(ts) {
			t.Errorf("%s: %d mihomo rows, %d Tailscale rows", tc.name, len(m), len(ts))
		}
		if got := tr.HasText("密钥 3 天后过期") && tr.HasText(i18n.T.TSLRelogin); got != tc.warn {
			t.Errorf("%s: warning %v, want %v (%q)", tc.name, got, tc.warn, tr.Texts())
		}
	}
}

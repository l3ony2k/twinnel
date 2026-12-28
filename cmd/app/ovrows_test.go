package main

import (
	"testing"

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

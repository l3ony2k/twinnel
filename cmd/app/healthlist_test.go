package main

import (
	"testing"
	"time"

	"github.com/egoist/mygo/ui"

	"github.com/l3ony2k/twinnel/core/health"
	"github.com/l3ony2k/twinnel/core/i18n"
	"github.com/l3ony2k/twinnel/core/status"
)

// healthTester draws the health page of a report holding checks, on
// goos's platform.
func healthTester(t *testing.T, goos string, checks []health.CheckReport, open ...string) *ui.Tester {
	t.Helper()
	usePlat(t, goos)
	a, snap := layoutApp(t)
	rep := *snap.Health.Report
	rep.Checks = checks
	for _, k := range open {
		a.healthOpen[k] = true
	}
	snap.Health.Report = &rep
	tr := ui.NewTester(func(c *ui.Context) {
		ui.Column(c).Fill().Children(func() { a.healthPage(c, snap) })
	}, 1000, 1400)
	tr.Frame()
	tr.Frame()
	return tr
}

func okCheck(id string) health.CheckReport {
	return health.CheckReport{ID: id, Title: "check " + id, Result: health.Result{Status: health.StatusOK, Summary: "fine"}}
}

// 6.1: the passed checks' group is 其他检查 only after another group;
// alone it is 全部检查.
func TestHealthPassedGroupTitle(t *testing.T) {
	defer i18n.Set("zh")
	i18n.Set("zh")
	T := i18n.T
	all := []health.CheckReport{okCheck("a"), okCheck("b")}
	tr := healthTester(t, "windows", all)
	if !tr.HasText(T.HealthAll) || tr.HasText(T.HealthPassed) {
		t.Errorf("all passing: %q", tr.Texts())
	}
	warn := okCheck("w")
	warn.Status, warn.Summary = health.StatusWarn, "not fine"
	tr = healthTester(t, "windows", append(all, warn))
	if tr.HasText(T.HealthAll) || !tr.HasText(T.HealthPassed) {
		t.Errorf("with a problem: %q", tr.Texts())
	}
}

// 6.2/6.3: on Windows a check's title is in the body weight and a skipped
// check's reason is plain secondary text, no bordered chip; macOS keeps
// the medium title and the chip.
func TestHealthRowFluent(t *testing.T) {
	defer i18n.Set("zh")
	i18n.Set("zh")
	skip := okCheck("s")
	skip.Status, skip.Summary = health.StatusSkip, "skipped-reason"
	for goos, want := range map[string]struct {
		weight int
		chip   bool
	}{"windows": {400, false}, "darwin": {500, true}} {
		tr := healthTester(t, goos, []health.CheckReport{okCheck("a"), skip}, "area:"+areaNetwork)
		if got := healthRowWeight(); got != want.weight {
			t.Errorf("%s: title weight %d", goos, got)
		}
		r, ok := tr.Find("skipped-reason")
		if !ok {
			t.Fatalf("%s: no reason in %q", goos, tr.Texts())
		}
		// A chip's padding and border sit just right of the text, where
		// no glyph draws (looking above the text is font-dependent: a
		// fallback font's ascenders reach above the box, and the skip
		// glyph sits to its left). Compare with the row further right.
		img := tr.Image()
		mid := r.Y + r.H/2
		end := r.X + r.W
		bg := pixel(img, end+24, mid)
		chip := false
		for x := end + 1; x < end+9; x++ {
			if p := pixel(img, x, mid); contrast(p, bg) > 1.15 {
				chip = true
			}
		}
		if chip != want.chip {
			t.Errorf("%s: chip %v, want %v", goos, chip, want.chip)
		}
	}
}

// The page unfolds step by step: closed, a problem is a plain sentence and
// a passing area one row; how to fix it, the check's own words and the
// evidence each come with one more click.
func TestHealthUnfolds(t *testing.T) {
	defer i18n.Set("zh")
	i18n.Set("zh")
	T := i18n.T
	bad := health.CheckReport{ID: "vpn-conflict", Title: "vpn", Result: health.Result{Status: health.StatusFail,
		Summary: "own-words", Evidence: []string{"raw-evidence"}, Reasons: []string{health.ReasonVPNOther}}}
	good := okCheck((health.MagicDNS{}).ID())
	fix := rowFixes(bad, reportPlatform(status.Snapshot{}))[0].text // the report names no platform: this one's words
	tr := healthTester(t, "darwin", []health.CheckReport{bad, good})
	see := func(when string, yes, no []string) {
		t.Helper()
		for _, s := range yes {
			if !tr.HasText(s) {
				t.Errorf("%s: no %q in %q", when, s, tr.Texts())
			}
		}
		for _, s := range no {
			if tr.HasText(s) {
				t.Errorf("%s: %q shown", when, s)
			}
		}
	}
	click := func(s string) {
		t.Helper()
		if err := tr.Click(s); err != nil {
			t.Fatal(err)
		}
		tr.Advance(time.Second) // the row's expansion
		tr.Frame()
	}
	see("closed", []string{"vpn", fix.Plain, T.HealthAreaDNS, i18n.F(T.HealthAreaOK, 1)}, []string{fix.How, T.HealthDetails, "own-words", "raw-evidence", good.Title})
	click("vpn")
	see("opened", []string{fix.Plain, fix.How, T.HealthDetails}, []string{"own-words", "raw-evidence"})
	click(T.HealthDetails)
	see("details", []string{"own-words", "raw-evidence"}, nil)
	click(T.HealthAreaDNS)
	see("area", []string{good.Title}, []string{good.Summary})
}

// Every check has an area of its own choosing, not the fallback's.
func TestEveryCheckHasAnArea(t *testing.T) {
	for _, c := range health.DefaultRegistry().Checks() {
		if _, ok := checkAreas[c.ID()]; !ok {
			t.Errorf("%s has no area", c.ID())
		}
	}
}

// A warning can be ignored from its row, and brought back from the end of
// the page; a severe failure offers no such button.
func TestHealthIgnore(t *testing.T) {
	defer i18n.Set("zh")
	i18n.Set("zh")
	usePlat(t, "darwin")
	T := i18n.T
	a, snap := layoutApp(t)
	raw := *snap.Health.Report
	raw.Checks = []health.CheckReport{
		{ID: "controller-security", Title: "ctl", Result: health.Result{Status: health.StatusWarn, Summary: "s", Reasons: []string{health.ReasonCtlNoSecret}}},
		okCheck("a")}
	tr := ui.NewTester(func(c *ui.Context) {
		s := snap
		s.Health.Report = health.Ignore(&raw, a.cfg.Ignored)
		ui.Column(c).Fill().Children(func() { a.healthPage(c, s) })
	}, 1000, 1400)
	click := func(s string) {
		t.Helper()
		if err := tr.Click(s); err != nil {
			t.Fatal(err)
		}
		tr.Advance(time.Second)
		tr.Frame()
	}
	tr.Frame()
	click("ctl")
	click(T.Ignore)
	if len(a.cfg.Ignored) != 1 || tr.HasText(T.HealthProblems) || !tr.HasText(T.HealthIgnored) {
		t.Fatalf("ignored %v: %q", a.cfg.Ignored, tr.Texts())
	}
	click(T.HealthIgnored)
	click(T.Unignore)
	if len(a.cfg.Ignored) != 0 || !tr.HasText(T.HealthProblems) || tr.HasText(T.HealthIgnored) {
		t.Fatalf("brought back %v: %q", a.cfg.Ignored, tr.Texts())
	}
	raw.Checks[0].Status, raw.Checks[0].Reasons = health.StatusFail, []string{health.ReasonCtlExposed}
	tr.Frame()
	if !tr.HasText(T.HealthDetails) || tr.HasText(T.Ignore) {
		t.Errorf("severe failure: %q", tr.Texts())
	}
}

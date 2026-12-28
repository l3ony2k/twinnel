package main

import (
	"slices"

	"github.com/egoist/mygo"
	"github.com/egoist/mygo/ui"

	"github.com/l3ony2k/twinnel/core/health"
	"github.com/l3ony2k/twinnel/core/i18n"
	"github.com/l3ony2k/twinnel/core/status"
)

// The health page unfolds step by step (owner, 2026-12-28): the state in a
// few words; each problem as one plain sentence with one button; the checks
// that pass as one row per area; a check's own words when it is opened; the
// raw evidence only under 技术细节. Nothing starts open.

// healthIndent lines a row's opened part up with its title.
const healthIndent = 26

// area is a part of the setup the checks are shown under.
type area struct{ id, title string }

const (
	areaTailnet = "tailnet"
	areaDNS     = "dns"
	areaNetwork = "network"
	areaPrivacy = "privacy"
)

func healthAreas() []area {
	T := i18n.T
	return []area{{areaTailnet, T.HealthAreaTailnet}, {areaDNS, T.HealthAreaDNS}, {areaNetwork, T.HealthAreaNetwork}, {areaPrivacy, T.HealthAreaPrivacy}}
}

var checkAreas = map[string]string{
	health.TailnetRoute{}.ID():         areaTailnet,
	health.TUNExclude{}.ID():           areaTailnet,
	health.TailscaleRules{}.ID():       areaTailnet,
	health.PeerNames{}.ID():            areaTailnet,
	health.MagicDNS{}.ID():             areaDNS,
	health.ResolverBinding{}.ID():      areaDNS,
	health.FakeIPMode{}.ID():           areaDNS,
	health.SystemDNS{}.ID():            areaDNS,
	health.VPNConflict{}.ID():          areaNetwork,
	health.CompetitorAutostart{}.ID():  areaNetwork,
	health.TUNDataplane{}.ID():         areaNetwork,
	health.ControllerOwnerCheck{}.ID(): areaNetwork,
	health.LeakGuard{}.ID():            areaPrivacy,
	health.LeakEgress{}.ID():           areaPrivacy,
	health.Controller{}.ID():           areaPrivacy,
	health.BinaryIntegrity{}.ID():      areaPrivacy,
}

// healthArea is a check's area; one it does not know is about the network.
func healthArea(id string) string {
	if g, ok := checkAreas[id]; ok {
		return g
	}
	return areaNetwork
}

func problemCheck(cr health.CheckReport) bool {
	return cr.Status == health.StatusWarn || cr.Status == health.StatusFail
}

// showCheck opens a check on the health page, with its area.
func (a *app) showCheck(id string) {
	a.healthOpen[id] = true
	delete(a.healthOpen, "area:"+healthArea(id))
}

// healthAreaRow is one area whose checks pass (or were skipped): how many,
// and the checks when opened. It opens by itself for a check shown with
// showCheck.
func (a *app) healthAreaRow(c *ui.Context, g area, crs []health.CheckReport, s status.Snapshot) {
	t := c.Theme()
	T := i18n.T
	open, set := a.healthOpen["area:"+g.id]
	if !set {
		open = slices.ContainsFunc(crs, func(cr health.CheckReport) bool { return a.healthOpen[cr.ID] })
	}
	passed := 0
	for _, cr := range crs {
		if cr.Status == health.StatusOK {
			passed++
		}
	}
	icon, col, text := iconOK, t.Success, i18n.F(T.HealthAreaOK, passed)
	if passed == 0 {
		icon, col, text = iconSkip, t.TextMuted, T.HealthAreaNone
	}
	ui.Column(c).PaddingY(listRowPadY).Gap(4).Clip().Transition(expandFor(open)).Children(func() {
		head := ui.Row(c.Key("head")).Gap(10).AlignItems(ui.Center).MinHeight(24).
			Focusable().Role(ui.RoleDisclosure).Expanded(open).Label(g.title + T.LabelSep + text)
		head.Children(func() {
			ui.Icon(c, icon).FontSize(iconNav).TextColor(col).Shrink(0).AccessHidden(true)
			ui.Text(c, g.title).FontWeight(healthRowWeight()).SingleLine().Shrink(1)
			ui.Spacer(c)
			num(small(c, text)).SingleLine().Shrink(0)
			disclosure(c, open).Shrink(0)
		})
		if head.Clicked() {
			a.healthOpen["area:"+g.id] = !open
		}
		if open {
			ui.Column(c).MarginStart(healthIndent).Children(func() {
				for _, cr := range crs {
					a.healthCheckRow(c.Key("check:"+cr.ID), cr, s)
				}
			})
		}
	})
}

// healthIgnoredRow is what the user ignored, folded at the end of the
// page: health checks and the overview's reasons, each with the way back.
func (a *app) healthIgnoredRow(c *ui.Context, crs []health.CheckReport, s status.Snapshot) {
	n := len(crs) + len(s.IgnoredReasons)
	if n == 0 {
		return
	}
	t := c.Theme()
	T := i18n.T
	open := a.healthOpen["ignored"]
	row := func(key, title, tip string, keys []string) {
		ui.Row(c.Key(key)).Gap(10).AlignItems(ui.Center).PaddingY(4).Children(func() {
			ui.Text(c, title).SingleLine().Shrink(1).Tooltip(tip)
			ui.Spacer(c)
			if pushButton(c.Key("back"), T.Unignore).Shrink(0).Clicked() {
				a.setIgnored(keys, false)
			}
		})
	}
	ui.Column(c).PaddingY(listRowPadY).Gap(4).Clip().Transition(expandFor(open)).Children(func() {
		count := i18n.F(T.HealthIgnoredN, n)
		head := ui.Row(c.Key("head")).Gap(10).AlignItems(ui.Center).MinHeight(24).
			Focusable().Role(ui.RoleDisclosure).Expanded(open).Label(T.HealthIgnored + T.LabelSep + count)
		head.Children(func() {
			ui.Icon(c, iconSkip).FontSize(iconNav).TextColor(t.TextMuted).Shrink(0).AccessHidden(true)
			ui.Text(c, T.HealthIgnored).FontWeight(healthRowWeight()).SingleLine().Shrink(1)
			ui.Spacer(c)
			num(small(c, count)).SingleLine().Shrink(0)
			disclosure(c, open).Shrink(0)
		})
		if head.Clicked() {
			a.healthOpen["ignored"] = !open
		}
		if open {
			ui.Column(c).MarginStart(healthIndent).Children(func() {
				for _, cr := range crs {
					// Every key it may be under: ignored failing, now a warning.
					warn, fail := cr, cr
					warn.Was, fail.Was = health.StatusWarn, health.StatusFail
					row("check:"+cr.ID, cr.Title, cr.Summary, append(health.IgnoreKeys(warn), health.IgnoreKeys(fail)...))
				}
				for _, r := range s.IgnoredReasons {
					row(r.Key, r.Text, r.Text, []string{r.Key})
				}
			})
		}
	})
}

// checkMenu is a check row's context menu.
func (a *app) checkMenu(c *ui.Context, row ui.Element, cr health.CheckReport) {
	T := i18n.T
	row.ContextMenu(func(m *ui.Menu) {
		if m.Item(T.HealthCopySummary).Chosen() {
			copyText(c, checkText(cr))
		}
		if f := cr.Fix; f != nil && f.Command != "" && m.Item(T.CopyCmd).Chosen() {
			copyText(c, f.Command)
		}
		if health.CanIgnore(cr) && m.Item(T.Ignore).Chosen() {
			a.setIgnored(health.IgnoreKeys(cr), true)
		}
	})
}

// healthProblemRow is a failing or warning check: what is wrong in one
// plain sentence and the one thing to do about it. Opened: how it is fixed,
// any further reason, and the technical details.
func (a *app) healthProblemRow(c *ui.Context, cr health.CheckReport, s status.Snapshot, demote bool) {
	t := c.Theme()
	T := i18n.T
	open := a.healthOpen[cr.ID]
	fixes := rowFixes(cr, reportPlatform(s))
	line := cr.Summary
	if len(fixes) > 0 {
		line = fixes[0].text.Plain
	}
	// A failure keeps its ⊗ shape; before takeover it wears the
	// warning's color, as the banner rates it (R-kubai-6).
	icon, col, stateText := healthStatusLook(t, cr.Status)
	if demote && cr.Status == health.StatusFail {
		_, col, _ = healthStatusLook(t, health.StatusWarn)
	}
	egress := cr.ID == (health.LeakEgress{}).ID()
	ui.Column(c).PaddingY(listRowPadY).Gap(10).Clip().Transition(expandFor(open)).Children(func() {
		head := ui.Row(c.Key("head")).Gap(10).AlignItems(ui.Center).
			Focusable().Role(ui.RoleDisclosure).Expanded(open).Label(stateText + T.LabelSep + cr.Title + T.LabelSep + line)
		a.checkMenu(c, head, cr)
		head.Children(func() {
			ui.Icon(c, icon).FontSize(iconNav).TextColor(col).Shrink(0).AccessHidden(true)
			ui.Column(c).Gap(2).Grow(1).Shrink(1).MinWidth(0).Children(func() {
				ui.Text(c, cr.Title).FontWeight(healthRowWeight()).SingleLine()
				ui.Text(c, line).TextColor(t.TextMuted).Wrap().LineHeight(lineText)
			})
			if len(fixes) > 0 {
				a.fixControl(c.Key("fix"), cr, fixes[0], s)
			} else if act := a.fixAction(cr, s); act != nil {
				if busyButton(c.Key("fix"), act.label, false, a.hd.busy == act.label, act.off).Clicked() {
					act.run()
				}
			}
			disclosure(c, open).Shrink(0)
		})
		if head.Clicked() {
			a.healthOpen[cr.ID] = !open
		}
		if egress && a.egress.err != "" {
			a.egressFailed(c)
		}
		if !open {
			return
		}
		ui.Column(c).Gap(12).MarginStart(healthIndent).Children(func() {
			for i, rf := range fixes {
				ui.Column(c.Key("how:" + rf.reason)).Gap(6).Children(func() {
					if i > 0 {
						ui.Text(c, rf.text.Plain).Wrap().LineHeight(lineText).Selectable()
					}
					ui.Text(c, rf.text.How).TextColor(t.TextMuted).Wrap().LineHeight(lineText).Selectable()
					if rf.spec.Kind == health.FixManual && cr.Fix != nil && cr.Fix.Command != "" {
						commandBox(c, cr.Fix.Command)
					}
					if i > 0 {
						ui.Row(c).Children(func() { a.fixControl(c.Key("fix"), cr, rf, s) })
					}
				})
			}
			if len(fixes) == 0 && cr.Fix != nil && cr.Fix.Text != "" {
				ui.Text(c, cr.Fix.Text).TextColor(t.TextMuted).Wrap().LineHeight(lineText).Selectable()
				if cr.Fix.Command != "" {
					commandBox(c, cr.Fix.Command)
				}
			}
			a.fixUndoButton(c, cr, s)
			if egress {
				if cr.Egress != nil {
					egressIPs(c, cr.Egress)
				}
				a.egressControls(c, cr, s)
			}
			a.healthDetails(c, cr, len(fixes) > 0)
			if health.CanIgnore(cr) {
				ui.Row(c).Children(func() {
					if pushButton(c.Key("ignore"), T.Ignore).Clicked() {
						a.setIgnored(health.IgnoreKeys(cr), true)
					}
				})
			}
		})
	})
}

// healthCheckRow is a check that passes, was skipped or is accepted: its
// title, and why when it was skipped. Opened: what it found.
func (a *app) healthCheckRow(c *ui.Context, cr health.CheckReport, s status.Snapshot) {
	t := c.Theme()
	T := i18n.T
	open := a.healthOpen[cr.ID]
	egress := cr.ID == (health.LeakEgress{}).ID()
	off := egressOff(cr)
	skipped := cr.Status == health.StatusSkip
	expandable := !off && !cr.Unsupported && (hasDetails(cr) || cr.Summary != "" && !skipped)
	icon, col, stateText := healthStatusLook(t, cr.Status)
	if off {
		// Not tested yet: a setting, not a finding. The power glyph,
		// not skip's ⊖, which reads as something left unresolved.
		icon, stateText = iconPower, T.EgressUntested
	}
	ui.Column(c).PaddingY(listRowPadY).Gap(8).Clip().Transition(expandFor(open)).Children(func() {
		head := ui.Row(c.Key("head")).Gap(10).AlignItems(ui.Center).MinHeight(20).Label(stateText + T.LabelSep + cr.Title)
		a.checkMenu(c, head, cr)
		head.Children(func() {
			ui.Icon(c, icon).FontSize(iconInline).TextColor(col).Shrink(0).AccessHidden(true)
			ui.Text(c, cr.Title).SingleLine().Shrink(0)
			switch {
			case egress:
				infoTip(c, cr.Title, T.TipEgress, nil)
				// When it was tested, or 未测过: what it found is inside.
				line := egressLine(cr, s)
				ui.Text(c, line).TextColor(t.TextMuted).SingleLine().Shrink(1).Tooltip(line)
			case skipped && plat.fluent:
				// Skipped, on Windows: the reason as the rows' other
				// secondary text, after the skip glyph (a bordered chip
				// reads as a text field there, 6.3).
				ui.Text(c, cr.Summary).TextColor(t.TextMuted).SingleLine().Shrink(1).Tooltip(cr.Summary)
			case skipped:
				// Skipped: the short reason as a chip; the error, if
				// any, is in the evidence.
				tag(c, cr.Summary).Shrink(1)
			case cr.Status == health.StatusAccepted:
				tag(c, T.HealthAccepted)
			}
			ui.Spacer(c)
			if egress {
				// The row carries its controls (U31): 检测出口 and the
				// 定期检测 switch, its ⓘ saying what the test sends.
				a.egressControls(c, cr, s)
			} else if skipped && !open {
				if act := a.fixAction(cr, s); act != nil {
					if busyButton(c.Key("fix-inline"), act.label, false, a.hd.busy == act.label, act.off).Clicked() {
						act.run()
					}
				}
			}
			a.fixUndoButton(c, cr, s) // fixed: the way back stays on the row
			if expandable {
				disclosure(c, open).Shrink(0)
			}
		})
		if expandable {
			head.Focusable().Role(ui.RoleDisclosure).Expanded(open)
			if head.Clicked() {
				a.healthOpen[cr.ID] = !open
			}
		}
		if egress && a.egress.err != "" {
			a.egressFailed(c)
		}
		if !open || !expandable {
			return
		}
		ui.Column(c).Gap(10).MarginStart(healthIndent).Children(func() {
			if !skipped {
				ui.Text(c, cr.Summary).TextColor(t.TextMuted).Wrap().LineHeight(lineText).Selectable()
			}
			if egress && cr.Egress != nil {
				egressIPs(c, cr.Egress)
			}
			a.healthDetails(c, cr, false)
		})
	})
}

// egressFailed says a failed egress run, whether or not the row is open.
func (a *app) egressFailed(c *ui.Context) {
	ui.Column(c).MarginStart(healthIndent).Children(func() {
		failedRowWhy(c.Key("egress-failed"), i18n.T.EgressFailed, a.egress.why, a.egress.err, a.testEgress, a.egress.running)
	})
}

func hasDetails(cr health.CheckReport) bool { return len(health.TidyEvidence(cr.Evidence)) > 0 }

// healthDetails is 技术细节, folded: the check's own words when the row
// shows plainer ones (summary), which mihomo it read, and the evidence.
func (a *app) healthDetails(c *ui.Context, cr health.CheckReport, summary bool) {
	lines := health.DedupeEvidence(cr.Evidence)
	if len(lines) == 0 && !summary {
		return
	}
	T := i18n.T
	p := pal(c.Theme())
	open := a.evidenceAll[cr.ID]
	ui.Column(c.Key("details")).Gap(8).Children(func() {
		if linkDisclosure(c.Key("details-head"), open, T.HealthDetails).Clicked() {
			if a.evidenceAll == nil {
				a.evidenceAll = map[string]bool{}
			}
			a.evidenceAll[cr.ID] = !open
		}
		if !open {
			return
		}
		if summary {
			ui.Text(c, cr.Summary).TextColor(c.Theme().TextMuted).Wrap().LineHeight(lineText).Selectable()
		}
		if len(lines) > 0 {
			ui.Column(c).Gap(3).Padding(10, 12).Radius(plat.innerRadius).Background(p.code).Border(1, p.groupLine).Children(func() {
				evidenceLines(c, evidenceTexts(lines))
			})
		}
		if cr.Controller != "" {
			// Which mihomo the check read: Twinnel's, or another
			// program's that holds the controller.
			small(c, i18n.F(T.HealthEvidenceFrom, cr.Controller))
		}
	})
}

// fixControl is one fix's button: 修复 (its sheet says what it does), the
// place in the app where the user changes it, or for one Twinnel cannot
// make, the system setting to open; without one, 怎么处理 opens the row.
func (a *app) fixControl(c *ui.Context, cr health.CheckReport, rf rowFix, s status.Snapshot) {
	T := i18n.T
	switch rf.spec.Kind {
	case health.FixAuto:
		act := a.fixButton(cr, rf, s)
		if act == nil {
			return
		}
		busy := a.fx.loading == cr.ID || rf.spec.Action == health.FixEgressProbe && a.egress.running ||
			rf.spec.Action == health.FixRerun && s.Health.Running
		if busyButton(c.Key("fix-do"), act.label, false, busy, act.off).Shrink(0).Clicked() {
			act.run()
		}
	case health.FixGuided:
		if step := a.guidedStep(rf, s); step != nil {
			// The place is empty until the step before it is done.
			if pushButton(c.Key("fix-step"), step.label).Disabled(step.off).Shrink(0).Clicked() {
				step.run()
			}
			return
		}
		if pushButton(c.Key("fix-go"), T.FixGo).Shrink(0).Clicked() {
			a.goFix(rf, fixParam(cr))
		}
	case health.FixManual:
		if rf.spec.Action == health.FixRerun {
			if pushButton(c.Key("fix-rerun"), T.FixRerun).Disabled(s.Health.Running).Shrink(0).Clicked() {
				a.rerunHealth()
			}
			return
		}
		u := systemSettingsURL(rf.spec.Open, reportPlatform(s))
		switch {
		case !a.healthOpen[cr.ID]:
			if pushButton(c.Key("fix-how"), T.FixHow).Shrink(0).Clicked() {
				a.healthOpen[cr.ID] = true
			}
		case u != "":
			if pushButton(c.Key("fix-open"), T.FixOpenSystem).Shrink(0).Clicked() {
				_ = mygo.Shell.OpenExternal(u)
			}
		}
	}
}

// fixUndoButton is 撤销修复, while the check's last fix can be put back.
func (a *app) fixUndoButton(c *ui.Context, cr health.CheckReport, s status.Snapshot) {
	if a.fx.undo[cr.ID] == nil {
		return
	}
	ui.Row(c.Key("undo")).Shrink(0).Children(func() {
		if busyButton(c.Key("fix-undo"), i18n.T.FixUndo, false, a.fx.running, a.fx.running).Clicked() {
			a.undoFix(cr.ID, s)
		}
	})
}

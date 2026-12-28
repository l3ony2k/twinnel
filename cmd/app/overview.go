package main

import (
	"context"
	"fmt"
	"strconv"
	"strings"
	"time"

	"github.com/egoist/mygo"
	"github.com/egoist/mygo/ui"

	"github.com/l3ony2k/twinnel/core/health"
	"github.com/l3ony2k/twinnel/core/i18n"
	"github.com/l3ony2k/twinnel/core/mihomo"
	"github.com/l3ony2k/twinnel/core/rpc"
	"github.com/l3ony2k/twinnel/core/status"
)

// 总览: what a mihomo + Tailscale user glances at, state first, then the
// few things they act on.
//
//   - the banner (one health number, at most two actions);
//   - a strip of quick actions;
//   - four glance tiles: the exit's delay, connections, mihomo's memory,
//     online devices (each opens its page);
//   - the traffic chart, smaller than before: the page's one rich element;
//   - mihomo | Tailscale, then Twinnel | 最近活动, side by side when there is
//     room. Every card has a title and the same slot for a trailing action.
//
// Addresses, ports, versions and DNS modes are monospaced (monoText);
// the tiles' figures use tabular digits of the system face.

// ovMaxWidth is the widest the overview grows: a dashboard uses the
// window, where the other pages keep plat.contentMax for reading.
const ovMaxWidth = 1280

// Breakpoints of the overview's grids, in the page column's width.
const (
	ovTilesWide = 720 // four tiles in a row from here, else two
	ovTileGap   = 12
)

// pageMaxWidth is how wide a page's content may grow.
func pageMaxWidth(page string) float32 {
	if page == pageOverview {
		return max(plat.contentMax, ovMaxWidth)
	}
	return plat.contentMax
}

func (a *app) overviewPage(c *ui.Context, s status.Snapshot) {
	T := i18n.T
	pageTitle(c, T.PageOverview)
	a.backfillEvents() // 最近活动 reads the helper's recent events
	a.keepExitFresh(s)
	w := a.ovWidth
	tiles := 2
	if w == 0 || w >= ovTilesWide {
		tiles = 4
	}
	pair := w == 0 || w >= 2*max(halfCardMin, 360)+gapGroup
	col := ui.Column(c.Key("overview")).Gap(gapGroup).FillWidth()
	col.Children(func() {
		a.gettingStarted(c, s) // not set up yet: 继续设置 comes first
		a.verdict(c, s)
		a.exitNodeAcceptedRow(c, s)
		a.actionNotes(c, s)
		a.quickActions(c, s)
		a.glanceTiles(c, s, tiles)
		ovCard(c, T.Traffic, "", func() { a.trafficCaption(c, s) }, func() { a.trafficChart(c, s, 120) })
		g := &a.svcGrid
		g.begin(pair, a.mihomoRows(c, s), a.tsCardRows(c, s))
		ovPair(c, pair,
			func() ui.Element { return a.mihomoCard(c, s, g) },
			func() ui.Element { return a.tailscaleCard(c, s, g) })
		g.end(c)
		ovPair(c, pair,
			func() ui.Element { return a.twinnelCard(c, s) },
			func() ui.Element { return a.recentCard(c, s) })
	})
	if bw := col.Bounds().W; bw > 0 && bw != a.ovWidth { // the width changed: lay out again
		a.ovWidth = bw
		c.Invalidate()
	}
}

// ovCard is a card of the overview: the title (and ⓘ) with an optional
// trailing action on one 28-high row, then the box, which grows to its
// neighbour's height in a pair.
func ovCard(c *ui.Context, title, tip string, trailing func(), body func()) ui.Element {
	t := c.Theme()
	return ui.Column(c).Gap(8).Children(func() {
		groupHead(c).Children(func() {
			ui.Text(c, title).FontSize(plat.headingSize).FontWeight(plat.headingWeight).SingleLine()
			if tip != "" {
				infoTipAbout(c, title, tip, nil)
			}
			ui.Spacer(c)
			if trailing != nil {
				trailing()
			}
		})
		groupBox(c, t).Grow(1).Children(func() {
			cardLabels = true // the cards' own label column
			defer func() { cardLabels = false }()
			body()
		})
	})
}

// ovLineH is the height of a card's plain key–value line
// (plat.kvLineH). A line that holds a control (the mode, TUN, the exit
// node, a button) keeps plat.rowMinHeight (kvWith).
func ovLineH() float32 { return plat.kvLineH }

// ovKV is kvWith for a plain line of a card: label and value at
// ovLineH.
func ovKV(c *ui.Context, label string, body func()) {
	ui.Row(c).Gap(12).AlignItems(ui.Center).MinHeight(ovLineH()).Children(func() {
		kvLabel(c, label, "", nil, 0)
		ui.Row(c).Gap(8).AlignItems(ui.Center).Grow(1).Children(body)
	})
}

// ovMissing is a card row whose value can't be read: its label stays, so
// the grid never shows a hole, and why (or a dash) stands for the value.
func ovMissing(c *ui.Context, label, why string) {
	if why == "" {
		why = "—"
	}
	ovKV(c, label, func() { ui.Text(c, why).TextColor(c.Theme().TextMuted).SingleLine().Shrink(1) })
}

// ovPair puts two cards side by side, equal widths and heights, or one
// above the other when the page is too narrow for both.
func ovPair(c *ui.Context, side bool, left, right func() ui.Element) {
	if !side {
		left()
		right()
		return
	}
	ui.Row(c).Gap(gapGroup).AlignItems(ui.Stretch).Children(func() {
		left().Basis(0).Grow(1).MinWidth(0)
		right().Basis(0).Grow(1).MinWidth(0)
	})
}

// --- quick actions ---

// quickActions is one row of compact buttons for what a user does most
// from here. A button whose target can't act is disabled; one that needs
// the helper while it is not connected shows the lock after it.
func (a *app) quickActions(c *ui.Context, s status.Snapshot) {
	T := i18n.T
	m := s.Mihomo
	can := s.Can()
	live := s.MihomoLive()
	lock := mihomoLockTip(s) // why the mihomo actions are off, if another mihomo is on the port
	row := ui.Row(c.Key("quick")).Gap(8).AlignItems(ui.Center)
	if plat.commandBar {
		row.FillWidth() // the CommandBar's width, which its commands fit (commandBar)
	} else {
		row.Wrap()
	}
	bar := &a.ovBar
	row.Children(func() {
		// 全部测速: one batch (status.Monitor.TestAll), the icon a spinner
		// while it runs, as on 策略组.
		_, _, busy := a.mon.DelayProgress()
		b := pushButton(c.Key("test-all"), "").Label(T.TestAllDelay).Shrink(0)
		lockTip(b, lock)
		spin := showBusy(c, b, busy)
		busyFace(c, b, false, busy || !live || len(m.Groups) == 0, spin)
		b.Children(func() {
			if spin {
				spinnerIcon(c)
			} else {
				ui.Icon(c, iconSpeed).FontSize(iconInline)
			}
			ui.Text(c, T.TestAllDelay).SingleLine()
		})
		if b.Clicked() {
			a.testAll()
		}
		bar.measure("test-all", b)
		env := proxyEnv(m.Config)
		recovery := !a.bannerOffers(s, "recovery") // never twice on one screen
		// On Windows and Linux the row is a CommandBar (4.1): the commands used most
		// as buttons, then 应急恢复, and 重载配置 / 重启 mihomo under "…";
		// the ones that do not fit the row fold into "…", last first (N3).
		opt := []string{"copy-env", "dashboard"}
		if recovery {
			opt = append(opt, "recovery")
		}
		shown := len(opt)
		if plat.commandBar {
			shown = bar.fit(c, opt, []string{"test-all", "more"}, 8)
		}
		show := func(key string) bool {
			for i, k := range opt {
				if k == key {
					return i < shown
				}
			}
			return false
		}
		if show("copy-env") {
			cp := iconButton(c.Key("copy-env"), iconCopy, T.OvCopyProxyEnv, false).Disabled(!live || env == "").Shrink(0)
			if env != "" && live {
				cp.Tooltip(env)
			}
			lockTip(cp, lock)
			if cp.Clicked() {
				copyText(c, env)
			}
			bar.measure("copy-env", cp)
		}
		if show("dashboard") {
			d := lockTip(iconButton(c.Key("dashboard"), iconDashboard, T.OvDashboard, false).Disabled(!live), lock).Shrink(0)
			if d.Clicked() {
				a.openDashboard("/ui/")
			}
			bar.measure("dashboard", d)
		}
		if plat.commandBar {
			if show("recovery") {
				bar.measure("recovery", a.recoveryMenu(c, s).Shrink(0))
			}
			more := ui.Row(c).Gap(4).AlignItems(ui.Center).Shrink(0).Children(func() {
				lockTip(overflowMenu(c.Key("more"), T.OvMoreActions, func(mn *ui.Menu) {
					// The commands that did not fit, in their order, then
					// the secondary ones.
					folded := false
					if !show("copy-env") {
						if mn.Item(T.OvCopyProxyEnv).Disabled(!live || env == "").Chosen() {
							copyText(c, env)
						}
						folded = true
					}
					if !show("dashboard") {
						if mn.Item(T.OvDashboard).Disabled(!live).Chosen() {
							a.openDashboard("/ui/")
						}
						folded = true
					}
					if recovery && !show("recovery") {
						mn.Submenu(T.Recovery, func(sub *ui.Menu) { a.recoveryItems(sub, s) })
						folded = true
					}
					if folded {
						mn.Separator()
					}
					if mn.Item(T.ReloadConfig).Disabled(!can.Mihomo).Chosen() {
						a.reloadMihomo(s)
					}
					if mn.Item(T.RestartMihomo).Disabled(!a.canRestartMihomo(s)).Chosen() {
						a.confirmRestartMihomo()
					}
				}), lock)
				a.helperLock(c, s)
			})
			bar.measure("more", more)
			return
		}
		if lockTip(iconButton(c.Key("reload"), iconRefresh, T.ReloadConfig, false).Disabled(!can.Mihomo), lock).Clicked() {
			a.reloadMihomo(s)
		}
		ui.Row(c).Gap(4).AlignItems(ui.Center).Children(func() {
			if lockTip(iconButton(c.Key("restart"), iconPower, T.RestartMihomo, false).Disabled(!a.canRestartMihomo(s)), lock).Clicked() {
				a.confirmRestartMihomo()
			}
			a.helperLock(c, s)
		})
		if recovery {
			a.recoveryMenu(c, s)
		}
	})
	bar.avail = row.Bounds().W
}

// commandBar is the overflow of WinUI's CommandBar: the optional
// commands that do not fit the bar's row fold, last first, into its "…".
// Widths come from the last frame; a command never shown counts as
// fitting until it was measured.
type commandBar struct {
	w     map[string]float32 // each command's width when last shown
	avail float32            // the row's width in the last frame
	shown int                // how many optional commands showed
}

// measure records e's width as command key's, from the last frame.
func (b *commandBar) measure(key string, e ui.Element) {
	if w := e.Bounds().W; w > 0 {
		if b.w == nil {
			b.w = map[string]float32{}
		}
		b.w[key] = w
	}
}

// fit returns how many of opt show, from the first, beside the commands
// that always show (fixed), gap apart; it asks for another build when the
// answer changed, as the widths it used are the last frame's.
func (b *commandBar) fit(c *ui.Context, opt, fixed []string, gap float32) int {
	n := len(opt)
	if b.avail > 0 {
		used := -gap
		for _, k := range fixed {
			used += gap + b.w[k]
		}
		for i, k := range opt {
			if used+gap+b.w[k] > b.avail {
				n = i
				break
			}
			used += gap + b.w[k]
		}
	}
	if n != b.shown {
		b.shown = n
		c.Invalidate()
	}
	return n
}

// iconMore is "…": a CommandBar's overflow (Windows' More glyph).
var iconMore = ui.MustParseSVG([]byte(`<svg xmlns="http://www.w3.org/2000/svg" viewBox="0 0 24 24"><circle cx="5" cy="12" r="1.75" fill="#000000"/><circle cx="12" cy="12" r="1.75" fill="#000000"/><circle cx="19" cy="12" r="1.75" fill="#000000"/></svg>`))

// overflowMenu is a CommandBar's "…" button (WinUI's More): a square
// push button with the More glyph, its name as tooltip and for assistive
// technology, opening items as a menu.
func overflowMenu(c *ui.Context, label string, items func(m *ui.Menu)) ui.Element {
	t := c.Theme()
	b := menuBelow(pushButton(c, "").Label(label).Tooltip(label).Padding(t.Space(1.5), t.Space(2)).Menu(items))
	b.Children(func() {
		ui.Icon(c, iconMore).FontSize(iconInline)
		// An empty line of text: the button is as tall as its labelled
		// neighbours in any font.
		ui.Text(c, "\u200b").Width(0).AccessHidden(true)
	})
	return b
}

// bannerOffers reports whether the banner shows the action key now.
func (a *app) bannerOffers(s status.Snapshot, key string) bool {
	for _, act := range a.bannerActs(s) {
		if act.key == key {
			return true
		}
	}
	return false
}

// testAll tests every node once in the background.
func (a *app) testAll() {
	a.markDailyUsed()
	mon := a.mon
	go func() {
		// The tests are bound to the monitor: they stop when the app
		// quits; this only bounds the wait.
		ctx, cancel := context.WithTimeout(context.Background(), 2*time.Minute)
		defer cancel()
		_ = mon.TestAll(ctx)
	}()
}

// proxyEnv is the shell line that sends a terminal's traffic through
// mihomo: its mixed port (else the HTTP port, and the SOCKS port for
// all_proxy). "" when mihomo listens on none.
func proxyEnv(cfg mihomo.Config) string {
	const host = "127.0.0.1"
	httpPort, socksPort := cfg.MixedPort, cfg.MixedPort
	if httpPort == 0 {
		httpPort, socksPort = cfg.Port, cfg.SocksPort
	}
	var parts []string
	if httpPort > 0 {
		u := "http://" + host + ":" + strconv.Itoa(httpPort)
		parts = append(parts, "https_proxy="+u, "http_proxy="+u)
	}
	if socksPort > 0 {
		parts = append(parts, "all_proxy=socks5://"+host+":"+strconv.Itoa(socksPort))
	}
	if len(parts) == 0 {
		return ""
	}
	return "export " + strings.Join(parts, " ")
}

// dashboardURL is the external UI mihomo serves under its controller.
func dashboardURL(base string) string {
	return strings.TrimSuffix(base, "/") + "/ui/"
}

// confirmRestartMihomo asks before restarting mihomo: connections drop.
func (a *app) confirmRestartMihomo() {
	T := i18n.T
	parent := a.win
	go func() { // Dialog.Message blocks until answered
		res, err := mygo.Dialog.Message(mygo.MessageOptions{
			Parent:             parent,
			Type:               mygo.MessageWarning,
			Message:            T.OvRestartTitle,
			Detail:             T.OvRestartBody,
			Buttons:            []string{T.Cancel, T.RestartMihomo},
			DestructiveButtons: []int{1},
			CancelButton:       0,
			DefaultButton:      0,
		})
		if err == nil && res.Button == 1 {
			mygo.RunOnMain(func() { a.mihomoService(rpc.MethodServiceRestart, T.RestartMihomo) })
		}
	}()
}

// --- glance tiles ---

type ovTile struct {
	key, label string
	figure     string
	figColor   ui.Color // zero: the text color
	sub, tip   string
	page       string // where a click goes; "" for none
}

// glanceTiles are the numbers a user checks first, cols to a row.
func (a *app) glanceTiles(c *ui.Context, s status.Snapshot, cols int) {
	T := i18n.T
	m, ts := s.Mihomo, s.Tailscale
	conns := ovTile{key: "tile-conns", label: T.Connections, figure: status.NoDelay}
	mem := ovTile{key: "tile-mem", label: T.OvTileMemory, figure: status.NoDelay, page: pageKernel}
	peers := ovTile{key: "tile-peers", label: T.OnlinePeers, figure: status.NoDelay, page: pageTailscale}
	if mv := s.MihomoView(); mv.Live() {
		conns.figure = strconv.Itoa(m.Connections)
		conns.sub = fmt.Sprintf(T.OvTileTotal, status.Bytes(m.Traffic.DownTotal), status.Bytes(m.Traffic.UpTotal))
		conns.tip = T.Total + " " + conns.sub
		if b := mihomoMemory(m); b > 0 {
			mem.figure = status.Bytes(b)
		}
		if p := m.Process; p != nil {
			mem.sub = cpuText(p)
		}
		if m.Process != nil && m.Memory > 0 {
			mem.tip = fmt.Sprintf(T.OvMemoryTip, status.Bytes(m.Memory), status.Bytes(m.Process.RSS))
		}
	} else {
		if !mv.Foreign() { // foreign: the exit tile and the card say it once
			conns.sub, mem.sub = mv.Text(), mv.Text()
		}
	}
	if ts.Reachable && ts.State.Running() {
		peers.figure = fmt.Sprintf("%d / %d", ts.State.OnlinePeers(), len(ts.State.Peers))
		if p := ts.Process; p != nil {
			peers.sub = "tailscaled " + status.Bytes(p.RSS)
		}
	} else {
		peers.sub = T.TSState(ts.State.BackendState)
		if !ts.Reachable {
			peers.sub = T.Unreachable
		}
	}
	ui.Grid(c.Key("tiles")).Columns(cols).Gap(ovTileGap).Children(func() {
		a.exitTile(c, s)
		for _, tl := range []ovTile{conns, mem, peers} {
			a.tile(c, tl)
		}
	})
}

// mihomoMemory is mihomo's memory as the system counts it (resident, what
// Activity Monitor shows), else as mihomo reports it.
func mihomoMemory(m status.Mihomo) int64 {
	if m.Process != nil && m.Process.RSS > 0 {
		return m.Process.RSS
	}
	return m.Memory
}

// cpuText is a daemon's CPU use: "CPU 1.8%".
func cpuText(p *status.Process) string {
	return fmt.Sprintf(i18n.T.OvCPU, strconv.FormatFloat(p.CPU, 'f', 1, 64)+"%")
}

// processSlots are a daemon's shared rows in its card: memory and CPU,
// then how long it has run; none without a process.
func processSlots(c *ui.Context, rows ovRows, p *status.Process, now time.Time) {
	T := i18n.T
	if p == nil {
		rows[slotProcess] = func() { ovMissing(c, T.OvProcess, "") }
		rows[slotUptime] = func() { ovMissing(c, T.OvUptime, "") }
		return
	}
	rows[slotProcess] = func() {
		ovKV(c, T.OvProcess, func() {
			num(ui.Text(c, status.Bytes(p.RSS)+" · "+cpuText(p))).SingleLine().Shrink(1)
		})
	}
	rows[slotUptime] = func() {
		ovKV(c, T.OvUptime, func() { num(ui.Text(c, status.Duration(p.Uptime(now)))).SingleLine().Shrink(1) })
	}
}

// tile is one glance tile: a label, a figure, a quiet line under it. A
// tile with a page opens it (the arrow cursor, as every row).
func (a *app) tile(c *ui.Context, tl ovTile) {
	t := c.Theme()
	p := pal(t)
	b := ui.Column(c.Key(tl.key)).Gap(4).Padding(12, groupPadX).Radius(plat.groupRadius).
		Background(p.group).Border(1, p.groupLine).MinWidth(0)
	if tl.page != "" {
		b.Role(ui.RoleButton).Focusable().Label(tl.label + " " + tl.figure)
		if b.Hovered() {
			b.Border(1, t.Text.Alpha(0.18))
		}
		if b.Clicked() {
			a.openPage(tl.page)
		}
	}
	if tl.tip != "" {
		b.Tooltip(tl.tip)
	}
	b.Children(func() {
		small(c, tl.label).SingleLine()
		fig := num(ui.Text(c, tl.figure)).FontSize(plat.figureSize).FontWeight(500).SingleLine()
		if tl.figColor != (ui.Color{}) {
			fig.TextColor(tl.figColor)
		}
		sub := tl.sub
		if sub == "" {
			sub = " " // keep the tile's height
		}
		small(c, sub).SingleLine()
	})
}

// --- traffic ---

// trafficCaption is the traffic card's trailing text: how much time the
// chart shows.
func (a *app) trafficCaption(c *ui.Context, s status.Snapshot) {
	if !s.MihomoLive() {
		return
	}
	if hist := a.mon.TrafficHistory(); len(hist) > 1 {
		num(small(c, trafficSpan(hist[len(hist)-1].Time.Sub(hist[0].Time)))).SingleLine()
	}
}

// --- mihomo ---

func (a *app) mihomoCard(c *ui.Context, s status.Snapshot, g *ovGrid) ui.Element {
	return ovCard(c, i18n.T.Mihomo, "", func() { a.mihomoMenu(c, s) }, func() { g.body(c, 0) })
}

// mihomoRows are the mihomo card's rows by slot (ovGrid): the shared ones,
// then 出口, DNS and 代理端口 across from Tailscale's 出口节点, MagicDNS
// and 本机, then 模式 and TUN. Down, the card is one body instead.
func (a *app) mihomoRows(c *ui.Context, s status.Snapshot) ovRows {
	t := c.Theme()
	T := i18n.T
	m := s.Mihomo
	rows := ovRows{}
	if s.MihomoView().Foreign() {
		// Another program's mihomo holds the controller: what holds it
		// and the ways out; none of its values as Twinnel's.
		rows[slotBody] = func() { a.foreignCardBody(c, s) }
		return rows
	}
	if !s.MihomoLive() {
		rows[slotBody] = func() {
			a.cardDown(c, svcMihomo, m.Err)
			kvMono(c, T.Controller, a.mh.BaseURL())
		}
		return rows
	}
	rows[slotState] = func() {
		ovKV(c, T.State, func() {
			ui.Text(c, T.Running).SingleLine().Shrink(0)
			if m.Version != "" {
				monoText(c, m.Version).TextColor(t.TextMuted).SingleLine().Shrink(1).Selectable()
			}
		})
	}
	processSlots(c, rows, m.Process, s.Time)
	rows[slotExit] = func() { ovMissing(c, T.Exit, "") }
	if p := m.Primary; p != nil {
		// Where traffic leaves: the node and its delay; the route to it
		// on hover.
		route := routeText(p)
		rows[slotExit] = func() {
			ovKV(c, T.Exit, func() {
				ui.Text(c, nodeText(p.Node)).SingleLine().TruncateMiddle().Shrink(1).MinWidth(0).Tooltip(route)
				ui.Spacer(c)
				monoText(c, p.DelayText()).TextColor(delayColor(t, p.Delay, p.Tested)).Shrink(0)
			})
		}
	}
	rows[slotDNS] = func() {
		if d := dnsModeText(m.DNSMode); d != "" {
			ovKV(c, T.OvDNS, func() { monoText(c, d).SingleLine() })
			return
		}
		// Only the helper can read it (status.SetHelper).
		why := ""
		if h := s.Helper.State; h != status.HelperConnected && h != status.HelperUnknown {
			why = T.NeedsHelper
		}
		ovMissing(c, T.OvDNS, why)
	}
	rows[slotAddr] = func() { ovMissing(c, T.OvProxyPort, "") }
	if ports := portsText(m.Config); ports != "" {
		rows[slotAddr] = func() {
			ovKV(c, T.OvProxyPort, func() { monoText(c, ports).SingleLine().Shrink(1).Selectable() })
		}
	}
	rows[slotOwn(0)] = func() {
		kvWith(c, T.Mode, func() { kvControl(a.modeControl(c, s)) })
		a.controlError(c, pendMode)
	}
	tun := T.TunOff
	if m.Config.Tun.Enable {
		tun = m.Config.Tun.Device + sourceSuffix(m.Config.Tun.Stack) // the switch says it is on
	}
	rows[slotOwn(1)] = func() {
		kvTipWith(c, T.Tun, T.InfoTun, nil, func() {
			a.tunSwitch(c, s)
			monoText(c, tun).TextColor(t.TextMuted).SingleLine().Shrink(1)
		})
		a.controlError(c, pendTun)
	}
	return rows
}

// dnsModeText is the DNS mode as shown: mihomo's own words for its
// enhanced modes, words for the others; "" when unknown.
func dnsModeText(mode string) string {
	switch mode {
	case "":
		return ""
	case status.DNSModeOff:
		return i18n.T.OvDNSOff
	case status.DNSModeNormal:
		return i18n.T.OvDNSNormal
	}
	return mode
}

// portsText is where mihomo listens for proxy clients: "mixed 7890", or
// "http 7890 · socks 7891".
func portsText(cfg mihomo.Config) string {
	var parts []string
	add := func(name string, port int) {
		if port > 0 {
			parts = append(parts, name+" "+strconv.Itoa(port))
		}
	}
	add("mixed", cfg.MixedPort)
	add("http", cfg.Port)
	add("socks", cfg.SocksPort)
	return strings.Join(parts, " · ")
}

// --- Tailscale ---

func (a *app) tailscaleCard(c *ui.Context, s status.Snapshot, g *ovGrid) ui.Element {
	return ovCard(c, i18n.T.Tailscale, "", func() { a.tailscaleMenu(c, s) }, func() { g.body(c, 1) })
}

// tailscaleMenu is the Tailscale card's 操作: the devices page and the
// tailnet's admin console.
func (a *app) tailscaleMenu(c *ui.Context, s status.Snapshot) {
	T := i18n.T
	pushMenu(c.Key("ts-actions"), T.Actions, func(m *ui.Menu) {
		if m.Item(T.OvDevices).Chosen() {
			a.openPage(pageTailscale)
		}
		if m.Item(T.OvAdminConsole).Chosen() {
			_ = mygo.Shell.OpenExternal(tailscaleAdminURL)
		}
	})
}

// tailscaleAdminURL is the tailnet's machines page, where a node key is
// renewed.
const tailscaleAdminURL = "https://login.tailscale.com/admin/machines"

// tsCardRows are the Tailscale card's rows by slot (ovGrid): the
// shared ones, then 出口节点, MagicDNS and 本机 across from mihomo's 出口,
// DNS and 代理端口, then IP and Tailnet across from 模式 and TUN: as
// many rows as mihomo's. A key about to expire is said on 状态, in the
// state's place: a half-width card has no room for both and the button (its date, and how Tailscale was installed, are on the
// devices page). Down or logged out, the card is one body instead.
func (a *app) tsCardRows(c *ui.Context, s status.Snapshot) ovRows {
	t := c.Theme()
	T := i18n.T
	ts := s.Tailscale
	st := ts.State
	rows := ovRows{}
	if a.tsPanelShown(s) {
		// Not running, or logging in: the card is the state and its one
		// action (tslogin.go); the node's rows are not its own now.
		rows[slotBody] = func() { a.tsLoginPanel(c, s, tsPanelOpts{Compact: true}) }
		return rows
	}
	rows[slotState] = func() {
		ovKV(c, T.State, func() {
			if st.KeyExpiresWithin(s.Time, status.KeyExpiryWarning) {
				left := status.Until(s.Time, *st.KeyExpiry)
				num(ui.Text(c, i18n.F(T.OvKeyExpires, left))).TextColor(pal(t).warnText).SingleLine().Shrink(1).
					Tooltip(st.KeyExpiry.Local().Format("2006-01-02"))
				ui.Spacer(c)
				a.tsReauthButton(c, s)
				return
			}
			ui.Text(c, T.TSState(st.BackendState)).SingleLine().Shrink(0)
			if st.Version != "" {
				monoText(c, shortTSVersion(st.Version)).TextColor(t.TextMuted).SingleLine().Shrink(1)
			}
		})
	}
	processSlots(c, rows, ts.Process, s.Time)
	rows[slotExit] = func() {
		kvTipWith(c, T.ExitNode, T.InfoExitNode, nil, func() { kvControl(a.exitNodePicker(c, s)) })
		a.controlError(c, pendExit)
	}
	rows[slotDNS] = func() {
		ovKV(c, T.MagicDNS, func() {
			ui.Text(c, onOff(st.Prefs.MagicDNS)).SingleLine().Shrink(0)
			if st.Prefs.MagicDNS && st.MagicDNSSuffix != "" {
				monoText(c, st.MagicDNSSuffix).TextColor(t.TextMuted).SingleLine().Shrink(1)
			}
		})
	}
	// The name and the address on rows of their own: in a half-width
	// card the address, never cut, would leave the name a few letters.
	// The address is the first of the card's own rows, so right under it.
	rows[slotAddr] = func() {
		ovKV(c, T.OvThisDevice, func() { middleText(c, st.Self.Name).Selectable() })
	}
	own := 0
	if ip := st.Self.IPv4(); ip.IsValid() {
		rows[slotOwn(own)] = func() {
			ovKV(c, T.PeerIP, func() {
				monoText(c, ip.String()).SingleLine().Shrink(0).Selectable().Tooltip(peerIPs(st.Self))
			})
		}
		own++
	}
	if st.Tailnet != "" {
		rows[slotOwn(own)] = func() {
			ovKV(c, T.OvTailnet, func() { monoText(c, st.Tailnet).SingleLine().Shrink(1).Selectable() })
		}
	}
	return rows
}

// cardDown is a card's body while its service can't be reached, at the
// card's size (kubai 022, R-kubai-12): one row with a 40 tile holding ⊗,
// what did not answer and why in words, and 重试 at its end. The system's
// own error is on hover and behind 复制原文 in the row's menu; the page
// size state (unreachableState) is for pages.
func (a *app) cardDown(c *ui.Context, svc netService, err string) {
	t := c.Theme()
	T := i18n.T
	title, _, short := svc.texts()
	why := short
	if w := i18n.NetReason(err); w != "" {
		why = w
	}
	row := ui.Row(c.Key("down")).Gap(12).AlignItems(ui.Center).MinHeight(40).Label(title + " " + why)
	if err != "" {
		row.Tooltip(err).ContextMenu(func(m *ui.Menu) {
			if m.Item(T.MsgCopyRaw).Chosen() {
				copyText(c, err)
			}
		})
	}
	row.Children(func() {
		ui.Row(c).Size(40, 40).Radius(plat.innerRadius).Background(pal(t).code).AlignItems(ui.Center).Justify(ui.Center).Shrink(0).Children(func() {
			ui.Icon(c, iconError).FontSize(iconNav).TextColor(pal(t).badText)
		})
		ui.Column(c).Gap(gapSub).Grow(1).Shrink(1).MinWidth(0).Children(func() {
			ui.Text(c, title).FontWeight(500).SingleLine()
			small(c, why).SingleLine()
		})
		a.retryButton(c.Key("retry-" + title))
	})
}

// shortTSVersion drops the build suffix of Tailscale's version
// (1.90.6-t1234abcd-g5678 → 1.90.6).
func shortTSVersion(v string) string {
	if i := strings.IndexByte(v, '-'); i > 0 {
		return v[:i]
	}
	return v
}

// --- Twinnel ---

// twinnelCard is Twinnel's own state: the helper, the takeover, the last apply
// and the health checks, each with the one action that moves it on.
func (a *app) twinnelCard(c *ui.Context, s status.Snapshot) ui.Element {
	T := i18n.T
	return ovCard(c, "Twinnel", "", func() {
		if pushButton(c.Key("health-rerun"), T.OvHealthRerun).Clicked() {
			a.rerunHealth()
		}
	}, func() { a.twinnelSummary(c, s) })
}

func (a *app) twinnelSummary(c *ui.Context, s status.Snapshot) {
	t := c.Theme()
	T := i18n.T
	h := s.Helper
	kvWith(c, T.Helper, func() {
		ui.Text(c, h.State.Text()).SingleLine().Shrink(0)
		switch h.State {
		case status.HelperConnected:
			if h.Status != nil && h.Status.HelperVersion != "" {
				monoText(c, fmt.Sprintf(T.OvHelperVersion, strings.TrimPrefix(h.Status.HelperVersion, "v"))).
					TextColor(t.TextMuted).SingleLine().Shrink(1)
			}
		case status.HelperNotInstalled:
			ui.Spacer(c)
			if pushButton(c.Key("helper-install"), T.FixInstallHelper).Disabled(!s.WritesAllowed).Clicked() {
				a.openPage(pageInstall)
			}
		case status.HelperNotRunning, status.HelperDenied:
			if a.helperGroupGap(h).group != "" {
				break // not a helper that is down: the group row below says what to do
			}
			ui.Spacer(c)
			if fileExists(a.helperLogFile()) && pushButton(c.Key("helper-log"), T.HelperViewLog).Clicked() {
				a.openHelperLog()
			}
			if busyButton(c.Key("helper-restart"), T.HelperRestart, false, a.hm.running == T.HelperRestart, !a.helperOpsEnabled(s)).Clicked() {
				a.restartHelper()
			}
		}
	})
	a.helperGroupRow(c, s) // Linux: not in the socket's group (helpergroup.go)
	if a.hm.errMsg != "" && h.State != status.HelperConnected {
		errorNote(c, a.hm.errMsg)
	}
	if h.Connected() && h.Status != nil {
		taken := s.TakenOver()
		kvWith(c, T.OvTakeover, func() {
			if taken {
				ui.Text(c, T.OvTakenOver).SingleLine()
				return
			}
			ui.Text(c, T.OvNotTakenOver).TextColor(t.TextMuted).SingleLine()
			ui.Spacer(c)
			if pushButton(c.Key("takeover"), T.PageTakeover).Clicked() {
				a.openPage(pageTakeover)
			}
		})
		ovKV(c, T.LastApply, func() {
			la := h.Status.LastApply
			if la == nil {
				ui.Text(c, T.OvNeverApplied).TextColor(t.TextMuted).SingleLine()
				return
			}
			when := ui.Text(c, status.Ago(s.Time, la.Time)).SingleLine().Shrink(1).Tooltip(la.Time.Local().Format("2006-01-02 15:04:05"))
			if la.Error != "" || la.RolledBack {
				when.TextColor(pal(t).badText)
				ui.Text(c, T.OvApplyFailed).TextColor(pal(t).badText).SingleLine()
			}
		})
	}
	kvWith(c, T.OvHealth, func() {
		a.healthValue(c, s)
		ui.Spacer(c)
		if pushButton(c.Key("health-open"), T.FindingsView).Clicked() {
			a.openPage(pageHealth)
		}
	})
}

// healthValue is the health checks' one number as the banner and the
// sidebar rate it (Snapshot.HealthBadge), with that level's glyph and
// color: a finding the banner calls a warning is a warning here too
// (R-kubai-6), not 1 项失败 in amber.
func (a *app) healthValue(c *ui.Context, s status.Snapshot) {
	t := c.Theme()
	T := i18n.T
	rep := s.Health.Report
	if rep == nil {
		ui.Text(c, T.HealthRunning).TextColor(t.TextMuted).SingleLine()
		return
	}
	text, lvl, icon := T.OvHealthOK, status.LevelOK, iconOK
	if r, ok := healthReason(s); ok {
		text, lvl, icon = healthReasonShort(r), r.Level, healthReasonIcon(r)
	} else if rep.Counts()[health.StatusOK] == 0 {
		text, lvl = T.HealthSkip, status.LevelUnknown
	}
	ui.Row(c).Gap(6).AlignItems(ui.Center).Shrink(1).MinWidth(0).Children(func() {
		if lvl != status.LevelUnknown {
			ui.Icon(c, icon).FontSize(iconInline).TextColor(levelText(t, lvl)).Shrink(0)
		}
		e := ui.Text(c, text).SingleLine().Shrink(1)
		if lvl != status.LevelOK && lvl != status.LevelUnknown {
			e.TextColor(levelText(t, lvl))
		}
	})
}

// levelIcon is a level's glyph: ✓, ⚠, ⊗ (the banner's).
func levelIcon(l status.Level) *ui.SVG {
	switch l {
	case status.LevelWarn:
		return iconWarning
	case status.LevelError:
		return iconError
	case status.LevelOK:
		return iconOK
	}
	return iconSkip
}

// healthReason is the snapshot's health reason, if any.
func healthReason(s status.Snapshot) (status.Reason, bool) {
	for _, r := range s.Reasons {
		if r.Code == status.ReasonHealth && r.Count > 0 {
			return r, true
		}
	}
	return status.Reason{}, false
}

// healthReasonShort words the health reason for a place labelled 健康检查:
// everything that needs attention, split into failures and warnings when
// both are in it (4 项需要处理：2 项失败、2 项警告); before takeover 发现 4
// 个问题….
func healthReasonShort(r status.Reason) string {
	return i18n.T.HealthCount(r.Fail, r.Warn, r.Found)
}

// healthReasonIcon is ⊗ when failures are in the number, else ⚠: the
// shape says it, whatever the color.
func healthReasonIcon(r status.Reason) *ui.SVG {
	if r.Fail > 0 {
		return iconError
	}
	return iconWarning
}

// --- 最近活动 ---

// ovRecentN is how many of Twinnel's events the overview lists.
const ovRecentN = 3

// recentCard lists Twinnel's last few events (as 日志 → Twinnel words them);
// 全部日志 opens that tab.
func (a *app) recentCard(c *ui.Context, s status.Snapshot) ui.Element {
	T := i18n.T
	return ovCard(c, T.OvRecent, "", func() {
		if pushButton(c.Key("recent-all"), T.OvRecentAll).Clicked() {
			a.showTwinnelLog()
		}
	}, func() { a.recentEvents(c, s) })
}

func (a *app) recentEvents(c *ui.Context, s status.Snapshot) {
	t := c.Theme()
	T := i18n.T
	rows := recentRows(a.events.evs, a.eventName, ovRecentN)
	if len(rows) == 0 {
		// Empty (kubai 022, 4.4): a muted icon and one line, centered in
		// the card, which is as tall as Twinnel's beside it.
		ui.Column(c.Key("events-empty")).Grow(1).Justify(ui.Center).AlignItems(ui.Center).Gap(8).PaddingY(12).
			Role(ui.RoleStatus).Children(func() {
			ui.Icon(c, iconHistory).FontSize(iconLarge).TextColor(t.TextMuted).AccessHidden(true)
			ui.Text(c, T.EventsEmpty).TextColor(t.TextMuted).SingleLine()
		})
		return
	}
	for i, it := range rows {
		e, r := it.e, it.r
		if it.n > 1 {
			r.text = fmt.Sprintf("%s ×%d", r.text, it.n)
		}
		el := rowBleed(ui.Row(c.Key(fmt.Sprint("ev", i))).Gap(10).AlignItems(ui.Center).MinHeight(plat.rowMinHeight).Label(r.kind + " " + r.text))
		if r.page != "" {
			rowFill(c, el.Role(ui.RoleButton).Focusable(), false)
		}
		el.Children(func() {
			monoText(c, eventTime(s.Time, e.Time)).FontSize(plat.smallSize).TextColor(t.TextMuted).Shrink(0).Width(40)
			tag(c, r.kind)
			txt := ui.Text(c, r.text).SingleLine().Shrink(1).MinWidth(0).Tooltip(r.text)
			if r.failed {
				txt.TextColor(pal(t).badText)
			}
		})
		if el.Clicked() && r.page != "" {
			if r.hist != "" {
				a.showHistoryEntry(r.hist)
			} else {
				a.openPage(r.page)
			}
		}
	}
}

// recentRow is one row of 最近活动: the newest of n events in a row that
// read the same (the periodic health runs).
type recentRow struct {
	e rpc.Event
	r eventRow
	n int
}

// recentRows are the last max events in words, newest first, a run of
// events that read the same folded into one row with its count.
func recentRows(evs []rpc.Event, name nameOf, limit int) []recentRow {
	var rows []recentRow
	for i := len(evs) - 1; i >= 0; i-- {
		r, ok := describeEvent(evs[i], name)
		if !ok {
			continue
		}
		if n := len(rows); n > 0 && rows[n-1].r.kind == r.kind && rows[n-1].r.text == r.text {
			rows[n-1].n++
			continue
		}
		if len(rows) == limit {
			break
		}
		rows = append(rows, recentRow{evs[i], r, 1})
	}
	return rows
}

// eventTime is an event's time in the list: the clock for today, the
// date before.
func eventTime(now, at time.Time) string {
	at, now = at.Local(), now.Local()
	if at.Format(time.DateOnly) == now.Format(time.DateOnly) {
		return at.Format("15:04")
	}
	return at.Format("01-02")
}

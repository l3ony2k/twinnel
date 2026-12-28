package main

import (
	"fmt"
	"log"
	"math"
	"time"

	"github.com/egoist/mygo/ui"

	"github.com/l3ony2k/twinnel/core/i18n"
	"github.com/l3ony2k/twinnel/core/status"
)

// The sidebar's container: how wide it is and in which of three modes,
// as the owner's reference (a native Mac app) has it.
//
//   - Expanded: the source list as nav.go draws it, as wide as the user
//     dragged it (between the measured labels' width and sideMaxW), the
//     platform's width until then, or the labels' when they need more.
//   - Icons only: a rail of the rows' icons, no section titles (a hairline
//     between sections instead), each row's name as its tooltip, a count
//     as a mark on the icon, the footer's states as their marks alone.
//   - Hidden: the page takes the whole window.
//
// The toggle right after the traffic lights, the 显示 menu's 切换侧边栏
// and ⌃⌘S cycle expanded → icons → hidden → expanded. The divider is
// dragged as an NSSplitView's: the width follows the pointer between the
// limits; under them it snaps to the rail, then to hidden, and back as
// the pointer comes out again. A double click on it does nothing, as on
// Finder's and Mail's sidebars. Changes animate with the motion tokens
// (Reduce Motion: at once). The mode and the width are kept in app.json.

// sidebarMode is the sidebar's mode.
type sidebarMode int

const (
	sideExpanded sidebarMode = iota
	sideRail
	sideHidden
)

// sideRailW is the rail's width: as wide as the traffic lights' cluster
// with its margin on both sides (19 + 60 + 19 = 98 pt on macOS 26), so the
// rail's material runs under the lights as every Mac sidebar's does, and
// the lights never hang over the page. Without lights (full screen, other
// platforms) a row of 36 in the sidebar's 10 pt padding. Set per frame
// (sidebarFrame); main thread only.
var sideRailW float32 = sideRailMin

// Widths of the sidebar in points.
const (
	sideRailMin = 56
	sideMinW    = 180 // the narrowest expanded sidebar, unless its labels need more
	sideMaxW    = 340 // the widest
	// railRowW is a rail row's width (its selection), centered in the rail.
	railRowW = 52
	// sideRailFluent is Windows 11's compact pane: NavigationView's 48 DIP,
	// its items 40 wide, 4 in from each side (railRowWidth, sidePadX).
	sideRailFluent = 48
	railRowFluent  = 40
	// sideHandleW is the divider's grip, over both sides of the line.
	sideHandleW = 6
)

// sideMotion is how the sidebar opens, closes and changes mode: its width
// in 240 ms, easing in and out, its content laid out at the end size and
// clipped on the way.
var sideMotion = ui.ElementTransition{Width: true, Duration: durMedium, Ease: easeInOut}

// navRail is true while the sidebar's rows are built as the rail
// (navList draws railRow and railGap then). Main thread only.
var navRail bool

// sidebarState is the sidebar's mode and size. Main thread only.
type sidebarState struct {
	loaded bool
	mode   sidebarMode
	// last is the mode shown before hiding it: a hidden sidebar keeps its
	// content laid out so, which slides out of and back into view.
	last  sidebarMode
	width float32 // expanded width; 0 = the default
	// narrow is true while the window is narrower than sideNarrowW: an
	// expanded sidebar shows as the rail then (shown); mode stays what
	// the user chose.
	narrow bool
	// While the divider is dragged: raw is where the pointer put the
	// sidebar's edge, which the mode and the width follow (sideSnap).
	dragging bool
	raw      float32
	// toggled is when the toggle last ran: the 显示 menu's key equivalent
	// and the window's own shortcut both hear ⌃⌘S, and must cycle once.
	toggled time.Time
	// need is the narrowest expanded width that shows every label whole,
	// measured in the current language (sidebarNeed); needKey is what it
	// was measured for.
	need    float32
	needKey string
	// focusPage asks the page pane to take the keyboard focus (F6).
	focusPage bool
}

// load reads the state from the app's config, once.
func (s *sidebarState) load(cfg status.Config) {
	if s.loaded {
		return
	}
	s.loaded = true
	switch cfg.Sidebar {
	case "icons":
		s.mode = sideRail
	case "hidden":
		s.mode, s.last = sideHidden, sideExpanded
	}
	if w := cfg.SidebarWidth; w > 0 {
		s.width = min(max(w, sideMinW), sideMaxW) // and at least need, expandedW
	}
}

// configValue is the mode as app.json keeps it.
func (m sidebarMode) configValue() string {
	switch m {
	case sideRail:
		return "icons"
	case sideHidden:
		return "hidden"
	}
	return ""
}

// minW is the narrowest expanded width: sideMinW, or what the labels need.
func (s *sidebarState) minW() float32 {
	return min(max(sideMinW, s.need), sideMaxW)
}

// expandedW is the expanded sidebar's width: the dragged one, or the
// platform's; never narrower than its labels need.
func (s *sidebarState) expandedW() float32 {
	if s.width > 0 {
		return max(s.width, s.minW())
	}
	return max(plat.sidebarWidth, s.minW())
}

// sideNarrowW is the window width under which an expanded sidebar gives
// its room to the page. Only Linux's window gets narrower
// (plat.minWindowW).
const sideNarrowW = 760

// fit is the mode m shows as in this window.
func (s *sidebarState) fit(m sidebarMode) sidebarMode {
	if s.narrow && m == sideExpanded {
		return sideRail
	}
	return m
}

// wrapNarrow lets a row of controls wrap in a narrow window.
func (a *app) wrapNarrow(row ui.Element) ui.Element {
	if a.side.narrow {
		row.Wrap()
	}
	return row
}

// shown is the mode the sidebar is in on screen.
func (s *sidebarState) shown() sidebarMode { return s.fit(s.mode) }

// layoutMode is the mode the sidebar's content is laid out in.
func (s *sidebarState) layoutMode() sidebarMode {
	if s.mode == sideHidden {
		return s.fit(s.last)
	}
	return s.shown()
}

// widthOf is the sidebar's width in a mode.
func (s *sidebarState) widthOf(m sidebarMode) float32 {
	switch m {
	case sideRail:
		return sideRailW
	case sideHidden:
		return 0
	}
	return s.expandedW()
}

// setMode changes the mode, keeping what a hidden sidebar shows.
func (s *sidebarState) setMode(m sidebarMode) {
	if m == sideHidden && s.mode != sideHidden {
		s.last = s.mode
	}
	s.mode = m
}

// next is the toggle's next mode.
func (m sidebarMode) next() sidebarMode {
	switch m {
	case sideExpanded:
		return sideRail
	case sideRail:
		return sideHidden
	}
	return sideExpanded
}

// sideSnap is the mode and the expanded width for the sidebar's edge
// dragged to raw: an expanded sidebar between the limits; under the
// narrowest, the rail once the edge is nearer to it than to the
// narrowest; hidden once the edge is nearer to the window's edge than to
// the rail. width is the expanded width to keep (unchanged when not
// expanded).
func sideSnap(raw, width, minW float32) (sidebarMode, float32) {
	switch {
	case raw < sideRailW/2:
		return sideHidden, width
	case raw < (sideRailW+minW)/2:
		return sideRail, width
	}
	return sideExpanded, min(max(raw, minW), sideMaxW)
}

// sidebarFrame builds the sidebar's frame, as wide as its mode, and the
// sidebar in it (body: window.go's sidebar, laid out at sideInnerW).
func (a *app) sidebarFrame(c *ui.Context, body func()) {
	s := &a.side
	s.load(a.cfg)
	sideRailW = railWidth(c)
	if key := i18n.T.PageOverview + i18n.T.Helper; key != s.needKey {
		s.need, s.needKey = sidebarNeed(c), key
	}
	if ui.Cmd != ui.Ctrl { // macOS: ⌃⌘S, as Finder's and Mail's Show Sidebar
		windowKey(c, ui.Ctrl|ui.Cmd, ui.KeyS, a.toggleSidebar)
	}
	if plat.sidebarKey != 0 { // Linux: F9, as GNOME's apps (Files, Settings)
		windowKey(c, 0, plat.sidebarKey, a.toggleSidebar)
	}
	frame := ui.Row(c.Key("side-frame")).Width(s.widthOf(s.shown())).Shrink(0).Clip().AlignItems(ui.Stretch)
	if !s.dragging {
		frame.Transition(sideMotion)
	}
	if s.mode == sideHidden {
		frame.AccessHidden(true)
	}
	frame.Children(func() {
		navRail = s.layoutMode() == sideRail
		defer func() { navRail = false }()
		body()
	})
}

// sideInnerW is the width the sidebar's content is laid out at.
func (a *app) sideInnerW() float32 {
	return a.side.widthOf(a.side.layoutMode())
}

// toggleSidebar cycles the sidebar's mode (the toggle, ⌃⌘S, 显示 menu).
func (a *app) toggleSidebar() {
	s := &a.side
	if time.Since(s.toggled) < 150*time.Millisecond {
		return // the same ⌃⌘S, heard by the menu and the window
	}
	s.toggled = time.Now()
	s.load(a.cfg)
	s.setMode(s.shown().next())
	a.saveSidebar()
	if a.win != nil {
		a.win.Invalidate()
	}
}

// saveSidebar keeps the mode and the width in app.json (not in shot
// mode). A failure is logged: the sidebar works on without it.
func (a *app) saveSidebar() {
	if a.shotMode {
		return
	}
	cfg := a.cfg
	cfg.Sidebar, cfg.SidebarWidth = a.side.mode.configValue(), a.side.width
	if cfg.Sidebar == a.cfg.Sidebar && cfg.SidebarWidth == a.cfg.SidebarWidth {
		return
	}
	if err := status.SaveConfig(a.cfgPath, cfg); err != nil {
		log.Printf("sidebar: %v", err)
		return
	}
	a.cfg = cfg
}

// The traffic lights on macOS 26, measured on the owner's screen (a real
// window, 2x): three 14 pt circles 23 pt apart, the green one ending at
// TitleBar().Left (79), their bottom at TitleBar().Bottom (33). Their
// center line is 26 pt down: a unified toolbar's 52 pt band is centered
// on it. TitleBar().Height (66 under the hidden-inset style) is not.
const (
	trafficLightD     = 14 // a light's diameter
	trafficLightPitch = 23 // from one light's left edge to the next's
	// sideToggleGap is the room between the green light and the toggle's
	// capsule, as Finder's and Xcode's sidebar item on macOS 26.
	sideToggleGap = 14
)

// trafficLightsMid is the traffic lights' center line from the window's
// top: the line the toolbar's items are centered on. Without lights it
// is the middle of the title bar the window draws (plat.titleBarHeight:
// Linux centers its window buttons in 52, Windows 11's caption buttons
// fill 48), or of a 52 pt band where there is none (full screen, a
// compositor that decorates the window).
func trafficLightsMid(c *ui.Context) float32 {
	if !plat.trafficLights {
		if h := c.TitleBar().Height; h > 0 {
			return h / 2
		}
		return 26
	}
	if bar := c.TitleBar(); bar.Bottom > 0 {
		return bar.Bottom - trafficLightD/2
	}
	return 26
}

// sidebarTop is where the sidebar's rows start: under the toolbar band,
// which the toggle's capsule (and the traffic lights) own.
func sidebarTop(c *ui.Context) float32 {
	return toolbarHeight(c) + 4
}

// railWidth is the rail's width for this window (sideRailW).
func railWidth(c *ui.Context) float32 {
	if plat.fluent {
		return sideRailFluent
	}
	bar := c.TitleBar()
	if bar.Left <= 0 || !plat.trafficLights {
		return sideRailMin // window buttons on the left (Linux) are the toggle's business: sideToggleX
	}
	first := bar.Left - (2*trafficLightPitch + trafficLightD) // the red light's left edge
	return max(sideRailMin, bar.Left+first)
}

// sideToggleX is the toggle's left edge. Over the expanded sidebar or a
// hidden one: after the lights and a gap, as Finder's and Xcode's. Beside
// the rail, which the lights fill: at the start of the page's toolbar.
// Without lights: the window's inset.
func (a *app) sideToggleX(c *ui.Context) float32 {
	if plat.fluent {
		// NavigationView: the pane's toggle stays at the top of the pane,
		// in the same place expanded, compact and hidden, centered over
		// the compact pane's items.
		return (sideRailFluent - sideToggleWidth()) / 2
	}
	l := c.TitleBar().Left
	if a.side.shown() == sideRail {
		x := sideRailW + sideToggleRailInset
		if !plat.trafficLights && l > 0 { // the desktop's buttons on the left may be wider than the rail
			x = max(x, l+sideToggleRailInset)
		}
		return x
	}
	if l > 0 {
		if !plat.trafficLights {
			return l + sideToggleRailInset
		}
		return l + sideToggleGap
	}
	return 12
}

// sideToggleRailInset is the toggle's inset from the rail's edge: a
// toolbar item's place at the start of the page's toolbar.
const sideToggleRailInset = 8

// sideToggleW is the toggle's hover shape: a toolbar capsule's insets
// around the sidebar icon.
const sideToggleW = 2*toolbarPadX + iconSidebar

// sideToggleWidth is the toggle's width: the capsule's, or on Windows the
// compact pane's item width (NavigationView's toggle button, 40).
func sideToggleWidth() float32 {
	if plat.fluent {
		return railRowFluent
	}
	return sideToggleW
}

// sideToggleRadius is the toggle's corner radius: a capsule's, or the
// control radius on Windows.
func sideToggleRadius() float32 {
	if plat.fluent {
		return plat.controlRadius
	}
	return corner(toolbarItemH / 2)
}

// railRowWidth is a rail row's width: railRowW, Windows' compact items, or
// what Linux's narrow rail leaves between its paddings (the list clips a
// wider row, corners and all).
func railRowWidth() float32 {
	if plat.fluent {
		return railRowFluent
	}
	if !plat.trafficLights {
		return sideRailMin - 2*sidePadX()
	}
	return railRowW
}

// sidePadX is the sidebar's side padding: 10, or on Windows' compact
// pane 4, which centers its 40 DIP items in 48.
func sidePadX() float32 {
	if navRail && plat.fluent {
		return (sideRailFluent - railRowFluent) / 2
	}
	return 10
}

// toolbarLead is the toolbar's left inset: the page's padding, or more
// when the sidebar no longer covers the traffic lights and the toggle.
func (a *app) toolbarLead(c *ui.Context) float32 {
	clear := a.sideToggleX(c) + sideToggleWidth() + toolbarGap - a.side.widthOf(a.side.shown())
	return max(plat.pagePadX, clear)
}

// contentHairline is whether the page draws the line at its left edge:
// beside the sidebar or the rail, not when the sidebar is hidden.
func (a *app) contentHairline() bool {
	return a.side.mode != sideHidden
}

// sidebarNeed measures the narrowest expanded sidebar that shows every
// row's label whole with its count (two digits), every section title,
// and the foot's lines, in the current language and type sizes. The
// metrics are navRow's and twinnelPair's.
func sidebarNeed(c *ui.Context) float32 {
	_, _, iconSize := navMetrics()
	text := func(s string, size float32, weight int) float32 {
		w, _ := c.MeasureText(0, ui.Span{Text: s, Size: size, Weight: weight})
		return float32(math.Ceil(float64(w)))
	}
	const sidePad, rowPad, gap = 10, 9, 8
	badge := max(navBadgeH, text("88", plat.smallSize, 600)+12)
	need := float32(0)
	for _, sec := range navSections(88, 88, toneAttention) {
		need = max(need, 2*sidePad+7+text(sec.title, plat.smallSize, 600))
		for _, it := range sec.items {
			w := 2*sidePad + 2*rowPad + iconSize + 2 + gap + text(it.label, plat.bodySize, 0)
			if it.count > 0 {
				w += gap + badge
			}
			need = max(need, w)
		}
	}
	// The foot: one line per state, the mark in an icon-wide box, the
	// nav gap, the name; the helper's action line ends in a chevron.
	T := i18n.T
	foot := []string{T.Mihomo, T.Tailscale, T.HelperShort, T.HelperNeedsUpdate, T.HelperDownRow,
		T.Helper + " · " + T.HelperNotInstalled}
	for _, l := range foot {
		need = max(need, 2*sidePad+2*navRowPadX()+iconSize+2+navGap+text(l, plat.smallSize, 0)+4+iconSmall)
	}
	return need
}

// sideToggle builds the sidebar toggle on the title bar: a title bar
// button as Finder's and Xcode's on macOS 26, a bare glyph at rest, a
// toolbar capsule's fill on hover and press (no glass, no face), centered
// on the traffic lights' line; on Windows NavigationView's pane toggle at
// the top of the pane. It is built before the window's layout, so that
// it is the first stop of Tab and the first thing screen readers meet, as
// the top-left control (ui-review 7.4), and drawn above the layout
// (ZIndex).
func (a *app) sideToggle(c *ui.Context) {
	T := i18n.T
	t := c.Theme()
	a.side.load(a.cfg)
	sideRailW = railWidth(c)
	// An absolute element comes after the layout in Tab's and screen
	// readers' order, so the toggle is in the flow: in a band of no height
	// at the window's top, above the layout (ZIndex), which it overhangs.
	var b ui.Element
	ui.Row(c.Key("side-toggle-band")).Height(0).Shrink(0).AlignItems(ui.Start).ZIndex(1).Children(func() {
		b = ui.Button(c.Key("side-toggle"), "").Label(T.SidebarToggle).Tooltip(T.SidebarToggle).
			Margin(trafficLightsMid(c)-toolbarItemH/2, 0, 0, a.sideToggleX(c)).
			Size(sideToggleWidth(), toolbarItemH).Shrink(0).Padding(0).Radius(sideToggleRadius()).
			AlignItems(ui.Center).Justify(ui.Center).BorderWidth(0).Background(ui.Transparent)
	})
	switch {
	case b.Pressed() || toolbarForce == "pressed":
		b.Background(t.Text.Alpha(0.12))
	case b.Hovered() || toolbarForce == "hover":
		b.Background(t.Text.Alpha(0.07))
	}
	b.Children(func() {
		ui.Icon(c, iconSidebarToggle).FontSize(iconSidebar).TextColor(t.TextMuted)
	})
	if b.Clicked() {
		a.toggleSidebar()
	}
}

// sidebarChrome builds what lies over the window's layout: the traffic
// lights of shots and the divider's grip. Built after the content, so
// that both are above it.
func (a *app) sidebarChrome(c *ui.Context, barH float32) {
	s := &a.side
	T := i18n.T

	if shotLights {
		lightsOverlay(c)
	}

	// The divider's grip: over the line between the sidebar and the page,
	// under the title bar (which drags the window). A hidden sidebar has
	// none, unless the drag that hid it goes on.
	if s.mode == sideHidden && !s.dragging {
		return
	}
	shown := s.widthOf(s.shown())
	grip := ui.Box(c.Key("side-grip")).Absolute().Left(max(shown-sideHandleW/2, 0)).Top(barH).Bottom(0).
		Width(sideHandleW).Cursor(ui.CursorResizeEW).Role(ui.RoleSplitter).Label(T.SidebarResize)
	dx, _, held := grip.Dragged()
	switch {
	case held && !s.dragging:
		s.dragging, s.raw = true, shown+dx
	case held:
		s.raw += dx
	case s.dragging:
		s.dragging = false
		a.saveSidebar()
		return
	default:
		return
	}
	m, w := sideSnap(s.raw, s.width, s.minW())
	if m == sideExpanded {
		s.width = w
	}
	if m != s.mode {
		s.setMode(m)
	}
}

// railRow is a row of the rail: the icon alone, centered, with the
// selection the platform's (navRow's colors), the page's name as its
// tooltip, and a count as a mark on the icon. It reports a click.
func railRow(c *ui.Context, it navItem, chosen, active bool) bool {
	t := c.Theme()
	rowH, _, iconSize := navMetrics()
	iconCol := navIconColor(t)
	tip := it.label
	if it.count > 0 {
		tip = fmt.Sprintf("%s · %d", it.label, it.count)
	}
	_, itemRole := navRoles()
	row := ui.Row(c.Key("nav:" + it.id)).Width(railRowWidth()).AlignSelf(ui.Center).Height(rowH).AlignItems(ui.Center).Justify(ui.Center).
		Tooltip(tip).Role(itemRole).Label(tip).AccessSelected(chosen)
	if it.digit > 0 {
		row.KeyShortcuts(ui.Cmd, it.key)
	}
	onAccent, pill := false, false
	switch plat.navSel {
	case navNeutralPill: // Windows 11's compact pane: navRow's look
		row.Radius(plat.controlRadius)
		switch {
		case chosen:
			row.Background(navNeutralFill(t, true))
			pill = active
		case row.Hovered():
			row.Background(navHoverFill(t))
		}
	case navNeutral:
		row.Radius(corner(navSelRadius))
		if chosen {
			row.Background(navNeutralFill(t, active))
		}
		if !active && liquidGlass {
			iconCol = t.TextMuted
		}
	default: // navAccentFill
		row.Radius(plat.controlRadius)
		switch {
		case chosen && active:
			row.Background(t.Accent)
			iconCol, onAccent = t.AccentText, true
		case chosen:
			row.Background(navInactiveFill(t))
			iconCol = t.Text
		}
	}
	row.Children(func() {
		if pill {
			navPill(c, rowH)
		}
		ui.Box(c).Size(iconSize+2, iconSize).Shrink(0).Children(func() {
			ui.Icon(c, it.icon).FontSize(iconSize).TextColor(iconCol)
			if it.count > 0 && it.tone != toneNeutral {
				railMark(c, it.tone, onAccent).Absolute().Top(-4).Right(-7)
			}
		})
	})
	return row.Clicked()
}

// railMark is a count to look at on the rail: the attention ring with a
// dot in it (warning color, or danger when something failed). A neutral
// count has no mark there (a gray dot said nothing); the row's tooltip
// still gives it.
func railMark(c *ui.Context, tone navTone, onAccent bool) ui.Element {
	t := c.Theme()
	col := t.Warning
	if tone == toneAlert {
		col = t.Danger
	}
	if onAccent {
		col = t.AccentText
	}
	return stateDot(c, markAttention, col, 9).AccessHidden(true)
}

// railGap stands for a section's title on the rail: a hairline, half a
// row of room.
func railGap(c *ui.Context) {
	t := c.Theme()
	rowH, _, _ := navMetrics()
	ui.Column(c).Width(railRowWidth()).AlignSelf(ui.Center).Height(rowH / 2).Justify(ui.Center).PaddingX(8).AccessHidden(true).Children(func() {
		ui.Box(c).Height(1).Background(pal(t).separator)
	})
}

// sideFooter is the sidebar's foot: the Twinnel pair, or on the rail its
// marks alone, one under another, each with its words as tooltip.
func (a *app) sideFooter(c *ui.Context, s status.Snapshot) {
	if !navRail {
		a.twinnelPair(c, s, navRowPadX()) // on the nav rows' icon column
		return
	}
	a.railPair(c, s)
}

// railPair is twinnelPair's states on the rail. It follows twinnelPair's
// shapes and colors (sidebarstate.go); keep the two alike.
func (a *app) railPair(c *ui.Context, s status.Snapshot) {
	t := c.Theme()
	T := i18n.T
	a.windowKeys(c)
	mark := func(key, label string, m stateMark, col ui.Color) {
		ui.Row(c.Key(key)).Size(24, 18).AlignItems(ui.Center).Justify(ui.Center).
			Tooltip(label).Label(label).Role(ui.RoleStatus).Children(func() {
			stateDot(c, m, col, 8)
		})
	}
	ui.Column(c).Gap(4).PaddingY(8).AlignItems(ui.Center).Children(func() {
		mstate, mcol, mtext := mihomoMark(t, s.MihomoView())
		mark("m", i18n.F(T.StateLabel, T.Mihomo, mtext), mstate, mcol)
		ttext := T.Unreachable
		if s.Tailscale.Reachable {
			ttext = T.TSState(s.Tailscale.State.BackendState)
		}
		mark("t", i18n.F(T.StateLabel, T.Tailscale, ttext), tsMark(s), tsColor(t, s))
		hm, hcol := markDown, t.TextMuted
		switch s.Helper.State {
		case status.HelperConnected:
			hm, hcol = markOK, t.Success
		case status.HelperNotRunning, status.HelperDenied, status.HelperNotInstalled:
			hm, hcol = markAttention, t.Warning
		}
		if helperOutdated(s) {
			mark("h", T.HelperNeedsUpdate, markAttention, t.Warning)
		} else {
			mark("h", i18n.F(T.StateLabel, T.Helper, s.Helper.State.Text()), hm, hcol)
		}
	})
}

// panesCycle is whether F6 and Shift+F6 move the focus between the
// sidebar and the page, as between a Windows app's panes (File
// Explorer's, Settings') and GTK's: off on macOS, which has no such key.
func panesCycle() bool { return !plat.trafficLights }

// paneKeys hears F6 and Shift+F6 (panesCycle): from the sidebar's list
// the focus goes to the page; from anywhere else to the sidebar's list,
// or to the page while the sidebar is hidden. With two panes both keys
// do the same.
func (a *app) paneKeys(c *ui.Context) {
	if !panesCycle() {
		return
	}
	cycle := func() { // the focus moves in the next build (windowKey)
		if navFocused || a.side.mode == sideHidden {
			a.side.focusPage = true
		} else {
			navFocus = true
		}
	}
	windowKey(c, 0, ui.KeyF6, cycle)
	windowKey(c, ui.Shift, ui.KeyF6, cycle)
}

// windowKey is c.OnWindowShortcut whose fn's change shows in the next
// build, which c.Invalidate asks of this window's engine. Window.Invalidate
// asks the native surface for a display frame instead, which a window
// that is hidden or off-screen (a locked console, a shot run) never gets:
// F6 did nothing there while Ctrl+F, which used c.Invalidate, worked
// (Windows QA round 5 N2). Every window shortcut goes through it
// (TestWindowKeysRebuild).
func windowKey(c *ui.Context, mods ui.Modifiers, key ui.Key, fn func()) {
	c.OnWindowShortcut(mods, key, func() {
		fn()
		c.Invalidate()
	})
}

// pagePane makes the page's pane a place F6 can put the focus: not a
// stop of Tab, which goes on from it to the page's first control; named
// as the page for screen readers. Nothing on macOS (panesCycle).
func (a *app) pagePane(pane ui.Element) {
	if !panesCycle() {
		return
	}
	pane.TabStop(false).FocusRing(false)
	if a.side.focusPage {
		pane.Focus(ui.FocusOptions{PreventScroll: true})
		a.side.focusPage = false
	}
}

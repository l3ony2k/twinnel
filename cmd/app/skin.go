package main

import (
	"log"
	"runtime"
	"time"

	"github.com/egoist/mygo"
	"github.com/egoist/mygo/ui"

	"github.com/l3ony2k/twinnel/core/i18n"
	"github.com/l3ony2k/twinnel/core/status"
)

// The app's look by setting (设置 → 通用): 主题, which follows the system
// or is Twinnel's own gray, and on Linux whether corners are rounded.
//
// Following the system is the platform's palette on macOS and Windows
// (platform.go). On Linux it is what the desktop's GTK theme declares
// (gtktheme_linux.go), with libadwaita's for what it leaves out; its
// contrast is the user's choice and is not corrected.

// desktopColors are the named colors the desktop's theme declares
// (@define-color); empty where there is none to follow.
type desktopColors map[string]ui.Color

// first is the first declared, opaque color of names.
func (d desktopColors) first(names ...string) (ui.Color, bool) {
	for _, n := range names {
		if c, ok := d[n]; ok && c.A == 255 {
			return c, true
		}
	}
	return ui.Color{}, false
}

// desktopColorNames are the names read from the desktop's theme:
// libadwaita's (adw-gtk3, and the recoloring tools that write gtk.css),
// then GTK 3's own, which every theme has.
var desktopColorNames = []string{
	"window_bg_color", "window_fg_color", "view_bg_color", "card_bg_color", "sidebar_bg_color", "popover_bg_color",
	"accent_bg_color", "accent_fg_color", "error_color", "warning_color", "success_color",
	"theme_bg_color", "theme_fg_color", "theme_base_color", "theme_selected_bg_color", "theme_selected_fg_color",
}

// gtkStockBackgrounds are the window colors of GTK 3's built-in theme
// (Adwaita, light and dark): a desktop that declares only these has no
// theme of its own, and libadwaita's palette is its native look today.
var gtkStockBackgrounds = []ui.Color{ui.Hex("#f6f5f4"), ui.Hex("#353535")}

// themed reports whether the desktop declares a palette to follow.
func (d desktopColors) themed() bool {
	if _, ok := d.first("window_bg_color"); ok {
		return true
	}
	bg, ok := d.first("theme_bg_color")
	if !ok {
		return false
	}
	for _, s := range gtkStockBackgrounds {
		if bg == s {
			return false
		}
	}
	return true
}

// skin is what the look sets beyond ui.Theme. Colors left zero keep the
// platform's. applyTheme sets it with the theme, before a window draws.
type skin struct {
	custom  bool     // the grays derive from the theme's background and text (raised)
	card    ui.Color // a grouped box's fill
	sidebar ui.Color // the sidebar's fill, over the material too
	popup   ui.Color // toasts
	status  bool     // status text takes the theme's status colors
}

// look is the current skin. Main thread.
var look skin

// adwaitaBlue is libadwaita's default accent: a theme that declares it
// chose none, so the portal's accent wins.
var adwaitaBlue = ui.Hex("#3584e4")

// desktopTheme is the desktop's declared palette d over libadwaita's; ok
// is false when it declares none. dark is the system's appearance, for
// what d leaves out; the declared background decides the theme's own.
func desktopTheme(d desktopColors, dark bool, p ui.Preferences) (t *ui.Theme, s skin, ok bool) {
	if !d.themed() {
		return nil, skin{}, false
	}
	bg, _ := d.first("window_bg_color", "theme_bg_color")
	dark = lightness(bg) < 0.5
	t = adwaitaTheme(dark)
	t.Background = bg
	if fg, ok := d.first("window_fg_color", "theme_fg_color"); ok {
		t.Text = fg
	}
	s = skin{custom: true}
	if c, ok := d.first("card_bg_color"); ok {
		s.card = c
	} else if c, ok := d.first("view_bg_color", "theme_base_color"); ok && !dark {
		s.card = c
	} else {
		s.card = bg.Mix(t.Text, 0.05)
	}
	s.sidebar = s.card
	if c, ok := d.first("sidebar_bg_color"); ok {
		s.sidebar = c
	}
	s.popup, _ = d.first("popover_bg_color")
	deriveGrays(t, s.card)
	for _, st := range []struct {
		to   *ui.Color
		name string
	}{{&t.Danger, "error_color"}, {&t.Warning, "warning_color"}, {&t.Success, "success_color"}} {
		if c, ok := d.first(st.name); ok {
			*st.to = c
		}
	}
	s.status = true // adwaitaTheme's are text colors too
	accent, chosen := d.first("accent_bg_color", "theme_selected_bg_color")
	if chosen && (accent != adwaitaBlue || p.Accent.A == 0) {
		p.Accent = ui.Color{} // the theme's, not the portal's
		t = t.WithAccent(accent)
		if fg, ok := d.first("accent_fg_color", "theme_selected_fg_color"); ok {
			t.AccentText = fg
		}
	}
	return finishTheme(t, p), s, true
}

// deriveGrays sets the grays between the theme's background and text:
// control faces a step off the card they sit on, hairlines, secondary
// text.
func deriveGrays(t *ui.Theme, card ui.Color) {
	face, hover, press := float32(0.03), float32(0.07), float32(0.12)
	if t.Dark {
		face, hover, press = 0.09, 0.14, 0.19
	}
	t.Surface, t.SurfaceHover, t.SurfacePressed = card.Mix(t.Text, face), card.Mix(t.Text, hover), card.Mix(t.Text, press)
	t.Border = t.Text.Alpha(0.15)
	t.TextMuted = t.Text.Mix(t.Background, 0.36)
}

// grayTheme is Twinnel Gray: no hue but the status colors', the accent
// the strongest gray. The same on every platform; its status colors are
// the platform's.
func grayTheme(dark bool, p ui.Preferences) (*ui.Theme, skin) {
	base := systemTheme(dark, ui.Preferences{})
	t := *base
	s := skin{custom: true, status: plat.adwaita}
	accent := ui.Hex("#2b2b2b")
	if dark {
		t.Background, t.Text = ui.Hex("#181818"), ui.Hex("#ededed")
		s.card, s.sidebar, s.popup = ui.Hex("#222222"), ui.Hex("#202020"), ui.Hex("#333333")
		accent = ui.Hex("#e4e4e4")
	} else {
		t.Background, t.Text = ui.Hex("#f5f5f5"), ui.Hex("#1c1c1c")
		s.card, s.sidebar, s.popup = ui.Hex("#ffffff"), ui.Hex("#ebebeb"), ui.Hex("#ffffff")
	}
	deriveGrays(&t, s.card)
	p.Accent = ui.Color{} // gray whatever the system's accent
	return finishTheme(t.WithAccent(accent), p), s
}

// raised is a face raised by amount toward the text (the chosen segment,
// a push button), or def, the platform's own, where the palette is the
// platform's. In light the raised face is the card's.
func raised(t *ui.Theme, amount float32, def ui.Color) ui.Color {
	switch {
	case !look.custom:
		return def
	case t.Dark:
		return look.card.Mix(t.Text, amount)
	}
	return look.card
}

// or is c, or def when c is not set.
func or(c, def ui.Color) ui.Color {
	if c.A == 0 {
		return def
	}
	return c
}

// squareCorners is 圆角 off. Main thread.
var squareCorners bool

// corner is the radius r, or 0 with square corners. Every rounded box
// takes its radius through it or from plat; what is a circle by meaning
// (state dots, radio buttons, step marks) does not
// (TestRadiiFollowCorners).
func corner(r float32) float32 {
	if squareCorners {
		return 0
	}
	return max(r, 0)
}

// modal is ui.Modal with the corners setting. Use it for every dialog.
func modal(c *ui.Context, open *bool, body func()) {
	if panel := ui.Modal(c, open, body); squareCorners && panel != (ui.Element{}) {
		panel.Radius(0)
	}
}

// setCorners rounds the platform's radii, or squares them. Linux only:
// elsewhere the setting has no row and is ignored.
func setCorners(square bool) {
	squareCorners = square && plat.adwaita
	p := platformFor(runtime.GOOS)
	plat.groupRadius, plat.controlRadius, plat.innerRadius =
		corner(p.groupRadius), corner(p.controlRadius), corner(p.innerRadius)
}

// applyTheme sets the theme the settings choose for the system's
// appearance (or TWINNEL_THEME's when set). Main thread.
func (a *app) applyTheme(c *ui.Context) {
	a.checkDesktopLook(time.Now())
	dark := c.Theme().Dark
	switch a.theme {
	case "dark":
		dark = true
	case "light":
		dark = false
	}
	if a.cfg.Theme == status.ThemeGray {
		t, s := grayTheme(dark, c.Preferences())
		look = s
		c.SetTheme(t)
		return
	}
	if t, s, ok := desktopTheme(a.desktop.colors, dark, c.Preferences()); ok && (a.theme == "" || t.Dark == dark) {
		look = s
		c.SetTheme(t)
		return
	}
	look = skin{}
	c.SetTheme(systemTheme(dark, c.Preferences()))
}

// desktopLook is what the app knows of the desktop's colors. Main thread.
type desktopLook struct {
	colors  desktopColors
	stamp   desktopStamp
	checked time.Time // when stamp was last looked at
}

// desktopStamp is the state of the user's style sheets: the newest change
// and how many there are.
type desktopStamp struct {
	newest int64
	files  int
}

// followDesktopTheme reads the desktop's colors now and whenever its
// theme changes; checkDesktopLook sees the user's own style sheet change.
// Main thread.
func (a *app) followDesktopTheme() {
	if !plat.adwaita {
		return
	}
	a.desktop.stamp = a.probes.desktopStamp()
	a.readDesktopColors()
	mygo.Theme.OnUpdated(func() {
		go mygo.RunOnMain(a.readDesktopColors) // after GTK has loaded the new theme
	})
}

func (a *app) readDesktopColors() {
	a.desktop.colors = a.probes.desktopColors()
	a.invalidate()
}

// desktopCheckEvery is the least time between two looks at the user's
// style sheet.
const desktopCheckEvery = 2 * time.Second

// checkDesktopLook looks whether the user's style sheet changed. Frames
// call it (the status redraws a window that shows every few seconds), so
// that nothing runs while only the tray icon is there.
func (a *app) checkDesktopLook(now time.Time) {
	d := &a.desktop
	if !plat.adwaita || a.probes == nil || now.Sub(d.checked) < desktopCheckEvery {
		return
	}
	d.checked = now
	stamp := a.probes.desktopStamp()
	if stamp == d.stamp {
		return
	}
	d.stamp = stamp
	go a.runOnMain(func() { // not amid a frame: GTK restyles its windows
		a.probes.reloadDesktop()
		a.readDesktopColors()
	})
}

// themeRow is 设置 → 通用 → 主题, and on Linux 圆角 under it.
func (a *app) themeRow(c *ui.Context) {
	T := i18n.T
	labels := []string{T.LanguageSystem, T.ThemeGray}
	sel := labels[0]
	if a.cfg.Theme == status.ThemeGray {
		sel = labels[1]
	}
	settingsRow(c, T.ThemeLabel, "", nil, func() {
		if ui.Select(c.Key("theme"), &sel, labels).Label(T.ThemeLabel).Changed() {
			a.saveLook(func(cfg *status.Config) {
				cfg.Theme = ""
				if sel == labels[1] {
					cfg.Theme = status.ThemeGray
				}
			})
		}
	})
	if !plat.adwaita {
		return
	}
	round := !a.cfg.SquareCorners
	settingsRow(c, T.RoundCorners, "", nil, func() {
		if toggleSwitch(c.Key("corners"), &round).Label(T.RoundCorners).Changed() {
			a.saveLook(func(cfg *status.Config) { cfg.SquareCorners = !round })
		}
	})
}

// saveLook saves a change of the look and shows it. Main thread.
func (a *app) saveLook(change func(*status.Config)) {
	cfg := a.cfg
	change(&cfg)
	if err := status.SaveConfig(a.cfgPath, cfg); err != nil {
		log.Printf("saving the look: %v", err)
		a.settings.msg, a.settings.failed = i18n.T.SaveFailed+err.Error(), true
		return
	}
	a.cfg = cfg
	setCorners(cfg.SquareCorners)
	a.invalidate()
}

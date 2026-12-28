package main

import (
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"testing"
	"time"

	"github.com/egoist/mygo/ui"
)

func asLinux(t *testing.T) {
	t.Helper()
	old := plat
	plat = platformFor("linux")
	t.Cleanup(func() { plat, look, squareCorners = old, skin{}, false })
}

func TestDesktopThemeFollowsDeclaredColors(t *testing.T) {
	asLinux(t)
	d := desktopColors{
		"window_bg_color": ui.Hex("#121212"), "window_fg_color": ui.Hex("#ededed"),
		"card_bg_color": ui.Hex("#262626"), "sidebar_bg_color": ui.Hex("#202020"),
		"accent_bg_color": ui.Hex("#ededed"), "accent_fg_color": ui.Hex("#141414"),
		"theme_bg_color": ui.Hex("#ff0000"), // the newer name wins
	}
	// The portal's default blue does not win over an accent the theme chose.
	th, s, ok := desktopTheme(d, false, ui.Preferences{Accent: adwaitaBlue})
	if !ok || !th.Dark {
		t.Fatalf("ok=%v dark=%v: a dark background is a dark theme", ok, th != nil && th.Dark)
	}
	if th.Background != d["window_bg_color"] || th.Text != d["window_fg_color"] ||
		th.Accent != d["accent_bg_color"] || th.AccentText != d["accent_fg_color"] {
		t.Errorf("theme: %+v", th)
	}
	if s.card != d["card_bg_color"] || s.sidebar != d["sidebar_bg_color"] {
		t.Errorf("skin: %+v", s)
	}
	if th.Danger != adwaitaTheme(true).Danger {
		t.Error("an undeclared status color keeps libadwaita's")
	}
}

func TestDesktopThemeStock(t *testing.T) {
	asLinux(t)
	for _, d := range []desktopColors{nil, {}, {"theme_bg_color": ui.Hex("#353535")}, {"theme_bg_color": ui.Hex("#f6f5f4")}} {
		if _, _, ok := desktopTheme(d, true, ui.Preferences{}); ok {
			t.Errorf("%v is no theme of the desktop's own", d)
		}
	}
	// GTK 3's names alone (Breeze) are enough.
	d := desktopColors{"theme_bg_color": ui.Hex("#eff0f1"), "theme_fg_color": ui.Hex("#232629"), "theme_base_color": ui.Hex("#ffffff"), "theme_selected_bg_color": ui.Hex("#3daee9")}
	th, s, ok := desktopTheme(d, true, ui.Preferences{})
	if !ok || th.Dark || th.Accent != ui.Hex("#3daee9") || s.card != ui.Hex("#ffffff") {
		t.Errorf("breeze: ok=%v %+v %+v", ok, th, s)
	}
	// adw-gtk3 always declares the default blue: GNOME's chosen accent wins.
	purple := ui.Hex("#9141ac")
	th, _, _ = desktopTheme(desktopColors{"window_bg_color": ui.Hex("#222226"), "accent_bg_color": adwaitaBlue}, true, ui.Preferences{Accent: purple})
	if th.Accent != purple {
		t.Errorf("accent %v, want the portal's", th.Accent)
	}
}

func isGray(c ui.Color) bool { return c.R == c.G && c.G == c.B }

func TestGrayThemeHasNoHue(t *testing.T) {
	old := plat
	defer func() { plat, look = old, skin{} }()
	for _, goos := range []string{"darwin", "linux", "windows"} {
		plat = platformFor(goos)
		for _, dark := range []bool{true, false} {
			th, s := grayTheme(dark, ui.Preferences{Accent: ui.Hex("#ff0000")})
			look = s
			for name, c := range map[string]ui.Color{
				"background": th.Background, "surface": th.Surface, "hover": th.SurfaceHover, "pressed": th.SurfacePressed,
				"text": th.Text, "muted": th.TextMuted, "accent": th.Accent, "accentText": th.AccentText, "border": th.Border,
				"card": s.card, "sidebar": s.sidebar, "popup": s.popup, "raised": raised(th, 0.2, ui.Hex("#ff0000")),
			} {
				// MyGo's text on a light accent is #18181b.
				if !isGray(c) && c != (ui.Color{R: 24, G: 24, B: 27, A: 255}) {
					t.Errorf("%s dark=%v: %s is %v", goos, dark, name, c)
				}
			}
			if th.Dark != dark || isGray(th.Danger) {
				t.Errorf("%s dark=%v: dark=%v danger=%v", goos, dark, th.Dark, th.Danger)
			}
		}
	}
}

func TestSquareCorners(t *testing.T) {
	asLinux(t)
	setCorners(true)
	if plat.groupRadius != 0 || plat.controlRadius != 0 || plat.innerRadius != 0 || corner(8) != 0 {
		t.Errorf("not square: %+v", plat)
	}
	plat = platformFor("darwin")
	setCorners(true)
	if corner(8) != 8 || plat.groupRadius == 0 {
		t.Error("the corners setting is Linux's only")
	}
}

// Every radius goes through corner or plat, so that 圆角 off squares it.
// Circles by meaning and Windows' own controls are listed.
func TestRadiiFollowCorners(t *testing.T) {
	radius := regexp.MustCompile(`\.Radius\(`)
	fine := regexp.MustCompile(`\.Radius\((corner\(|plat\.(group|control|inner)Radius\)|sideToggleRadius\(|toastCloseRadius\(|inner\)|t\.Radius\)|0\))`)
	circles := []string{
		"Size(size, size).Radius(size", "Size(size/2-1, size/2-1)", "Size(size-4, 1.5)", // state marks
		"Width(12).Height(12).Radius(6)", "Size(6, 6).Radius(3)", "Size(8, 8).Radius(4)", "6, 6).Radius(3)", "Size(20, 20).Radius(10)", // dots, radios, steps
		"Size(3, 16)", "Size(16, 3)", "Size(40, 20).Radius(10)", "root.Radius(8)", // Windows
		"Radius(toolbarItemH / 2)", // macOS's glass capsules
		"Height(2).Radius(1)",      // the drop line
	}
	files, _ := filepath.Glob("*.go")
	for _, f := range files {
		if strings.HasSuffix(f, "_test.go") || strings.HasPrefix(f, "shots") {
			continue
		}
		b, err := os.ReadFile(f)
		if err != nil {
			t.Fatal(err)
		}
	lines:
		for i, l := range strings.Split(string(b), "\n") {
			if strings.HasPrefix(strings.TrimSpace(l), "//") || len(radius.FindAllString(l, -1)) == len(fine.FindAllString(l, -1)) {
				continue
			}
			for _, ok := range circles {
				if strings.Contains(l, ok) {
					continue lines
				}
			}
			t.Errorf("%s:%d: a radius that ignores the corners setting: %s", f, i+1, strings.TrimSpace(l))
		}
	}
}

// styledProbes is a desktop whose user style sheet changes.
type styledProbes struct {
	shotProbes
	stamp   desktopStamp
	looks   int
	reloads int
}

func (p *styledProbes) desktopStamp() desktopStamp { p.looks++; return p.stamp }
func (p *styledProbes) reloadDesktop()             { p.reloads++ }
func (p *styledProbes) desktopColors() desktopColors {
	return desktopColors{"window_bg_color": ui.Color{R: uint8(p.reloads), A: 255}}
}

// Frames see a changed style sheet, looking at it every desktopCheckEvery
// at most, and read the colors again only then.
func TestDesktopLookFollowsTheStyleSheet(t *testing.T) {
	asLinux(t)
	p := &styledProbes{stamp: desktopStamp{newest: 1, files: 1}}
	ran := make(chan struct{}, 1)
	a := &app{probes: p, onMain: func(f func()) { f(); ran <- struct{}{} }}
	a.desktop.stamp = p.stamp
	now := time.Now()
	a.checkDesktopLook(now)
	for i := range 100 { // an animation's frames
		a.checkDesktopLook(now.Add(time.Duration(i) * 16 * time.Millisecond))
	}
	if p.looks != 1 || p.reloads != 0 {
		t.Fatalf("unchanged: %d looks, %d reloads", p.looks, p.reloads)
	}
	p.stamp.newest = 2
	a.checkDesktopLook(now.Add(desktopCheckEvery))
	<-ran
	a.checkDesktopLook(now.Add(2 * desktopCheckEvery))
	if bg := a.desktop.colors["window_bg_color"]; p.reloads != 1 || bg.R != 1 {
		t.Errorf("changed: %d reloads, background %v", p.reloads, bg)
	}
}

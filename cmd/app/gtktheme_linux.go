//go:build linux

package main

import (
	"os"
	"path/filepath"
	"sync"

	"github.com/egoist/mygo/ui"
)

// The desktop's colors, as its GTK 3 theme and the user's gtk.css declare
// them. GTK 3 rather than 4: MyGo runs on it, and KDE, adw-gtk3 and the
// recoloring tools (matugen, pywal) all write it.

var gtkTheme struct {
	once           sync.Once
	ok             bool
	newContext     func() uintptr
	lookup         func(ctx uintptr, name string, rgba *[4]float64) int32
	unref          func(obj uintptr)
	newProvider    func() uintptr
	loadPath       func(provider uintptr, path string, err uintptr) int32
	screen         func() uintptr
	addProvider    func(screen, provider uintptr, priority uint32)
	removeProvider func(screen, provider uintptr)
	provider       uintptr // the user's gtk.css as last changed; 0 = as GTK loaded it
}

func bindGTKTheme() bool {
	g := &gtkTheme
	g.once.Do(func() {
		g.ok = bindGTK(libGTK, gtkFuncs{
			"gtk_style_context_new":                        &g.newContext,
			"gtk_style_context_lookup_color":               &g.lookup,
			"gtk_css_provider_new":                         &g.newProvider,
			"gtk_css_provider_load_from_path":              &g.loadPath,
			"gtk_style_context_add_provider_for_screen":    &g.addProvider,
			"gtk_style_context_remove_provider_for_screen": &g.removeProvider,
		}) && bindGTK(libGDK, gtkFuncs{"gdk_screen_get_default": &g.screen}) &&
			bindGTK(libGObject, gtkFuncs{"g_object_unref": &g.unref})
	})
	return g.ok && g.screen() != 0
}

func (realProbes) desktopColors() desktopColors {
	if !bindGTKTheme() {
		return nil
	}
	ctx := gtkTheme.newContext()
	if ctx == 0 {
		return nil
	}
	defer gtkTheme.unref(ctx)
	d := desktopColors{}
	for _, name := range desktopColorNames {
		var v [4]float64 // GdkRGBA
		if gtkTheme.lookup(ctx, name, &v) != 0 {
			b := func(f float64) uint8 { return uint8(min(max(f, 0), 1)*255 + 0.5) }
			d[name] = ui.Color{R: b(v[0]), G: b(v[1]), B: b(v[2]), A: b(v[3])}
		}
	}
	return d
}

// userCSSDir is where GTK 3 reads the user's style sheet, gtk.css, "" if
// unknown. GTK reads it once, at the start; a recoloring tool rewrites it
// at any time.
func userCSSDir() string {
	dir, err := os.UserConfigDir()
	if err != nil {
		return ""
	}
	return filepath.Join(dir, "gtk-3.0")
}

// desktopStamp looks at all the style sheets there: gtk.css imports others
// beside it, as KDE's colors.css.
func (realProbes) desktopStamp() (s desktopStamp) {
	files, _ := filepath.Glob(filepath.Join(userCSSDir(), "*.css"))
	for _, f := range files {
		if fi, err := os.Stat(f); err == nil { // follows links: dotfiles managers link it
			s.newest = max(s.newest, fi.ModTime().UnixNano())
			s.files++
		}
	}
	return s
}

// reloadDesktop puts the changed gtk.css over the one GTK loaded at the
// start.
func (realProbes) reloadDesktop() {
	if !bindGTKTheme() {
		return
	}
	g := &gtkTheme
	if g.provider != 0 {
		g.removeProvider(g.screen(), g.provider)
		g.unref(g.provider)
		g.provider = 0
	}
	path := filepath.Join(userCSSDir(), "gtk.css")
	if _, err := os.Stat(path); err != nil {
		return
	}
	g.provider = g.newProvider()
	g.loadPath(g.provider, path, 0)
	g.addProvider(g.screen(), g.provider, 801) // one over GTK_STYLE_PROVIDER_PRIORITY_USER
}

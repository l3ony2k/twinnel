//go:build linux

package main

import (
	"os"
	"path/filepath"
	"sync"
	"time"

	"github.com/ebitengine/purego"
	"github.com/egoist/mygo"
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
		gtk, err := purego.Dlopen("libgtk-3.so.0", purego.RTLD_LAZY)
		if err != nil {
			return
		}
		gdk, err := purego.Dlopen("libgdk-3.so.0", purego.RTLD_LAZY)
		if err != nil {
			return
		}
		gobject, err := purego.Dlopen("libgobject-2.0.so.0", purego.RTLD_LAZY)
		if err != nil {
			return
		}
		g.ok = bindGTK(gtk, &g.newContext, "gtk_style_context_new") &&
			bindGTK(gtk, &g.lookup, "gtk_style_context_lookup_color") &&
			bindGTK(gobject, &g.unref, "g_object_unref") &&
			bindGTK(gtk, &g.newProvider, "gtk_css_provider_new") &&
			bindGTK(gtk, &g.loadPath, "gtk_css_provider_load_from_path") &&
			bindGTK(gdk, &g.screen, "gdk_screen_get_default") &&
			bindGTK(gtk, &g.addProvider, "gtk_style_context_add_provider_for_screen") &&
			bindGTK(gtk, &g.removeProvider, "gtk_style_context_remove_provider_for_screen")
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

// cssPoll is how often the user's gtk.css is looked at: GTK 3 reads it
// once, at the start, and a recoloring tool rewrites it at any time.
const cssPoll = 2 * time.Second

func (realProbes) watchDesktopColors(changed func()) {
	dir, err := os.UserConfigDir()
	if err != nil {
		return
	}
	dir = filepath.Join(dir, "gtk-3.0")
	last := cssStamp(dir)
	go func() {
		for range time.Tick(cssPoll) {
			now := cssStamp(dir)
			if now == last {
				continue
			}
			last = now
			mygo.RunOnMain(func() { reloadUserCSS(filepath.Join(dir, "gtk.css")) })
			changed()
		}
	}()
}

// cssStamp is the newest change of the style sheets in dir and how many
// there are (gtk.css imports others beside it, as KDE's colors.css).
func cssStamp(dir string) (s struct {
	newest int64
	n      int
}) {
	files, _ := filepath.Glob(filepath.Join(dir, "*.css"))
	for _, f := range files {
		if fi, err := os.Stat(f); err == nil { // follows links: dotfiles managers link it
			s.newest = max(s.newest, fi.ModTime().UnixNano())
			s.n++
		}
	}
	return s
}

// reloadUserCSS puts the changed gtk.css over the one GTK loaded at the
// start. Main thread.
func reloadUserCSS(path string) {
	if !bindGTKTheme() {
		return
	}
	g := &gtkTheme
	if g.provider != 0 {
		g.removeProvider(g.screen(), g.provider)
		g.unref(g.provider)
		g.provider = 0
	}
	if _, err := os.Stat(path); err != nil {
		return
	}
	g.provider = g.newProvider()
	g.loadPath(g.provider, path, 0)
	g.addProvider(g.screen(), g.provider, 801) // one over GTK_STYLE_PROVIDER_PRIORITY_USER
}

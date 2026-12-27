//go:build linux

package main

import (
	"sync"

	"github.com/ebitengine/purego"
	"github.com/egoist/mygo"
)

// The few GTK calls the app makes itself, on the libraries MyGo has
// loaded or is about to (purego, which MyGo builds on; no cgo). Each is
// optional: without its library the app does without.

// programName is the app's ID on Linux: the Wayland app_id and the X11
// class, which desktops match with the desktop entry's file name
// (twinnel.desktop) for the title bar's and the taskbar's icon.
const programName = "twinnel"

// setProgramName names the program before MyGo starts GTK, which would
// otherwise take the executable's name (Twinnel): KWin looks for the
// desktop entry by the exact name and drew the generic Wayland icon.
func setProgramName() {
	lib, err := purego.Dlopen("libglib-2.0.so.0", purego.RTLD_LAZY|purego.RTLD_GLOBAL)
	if err != nil {
		return
	}
	var set func(string)
	if bindGTK(lib, &set, "g_set_prgname") {
		set(programName)
	}
}

// bindGTK binds fn to the library's symbol, or reports that it has none.
func bindGTK(lib uintptr, fn any, symbol string) bool {
	p, err := purego.Dlsym(lib, symbol)
	if err != nil || p == 0 {
		return false
	}
	purego.RegisterFunc(fn, p)
	return true
}

// layerShell is what the panel needs of gtk-layer-shell beyond MyGo's
// own use of it (panel_linux.go); ok is false without the library.
var layerShell struct {
	once          sync.Once
	ok            bool
	isLayerWindow func(win uintptr) bool
	setAnchor     func(win uintptr, edge int32, on bool)
	setMargin     func(win uintptr, edge, margin int32)
	setMonitor    func(win, monitor uintptr)
	setSizeReq    func(win uintptr, w, h int32)
}

// fillWorkArea makes a layer surface cover the output it opens on, less
// what the desktop's bars reserve, and reports whether win is one. The
// compositor picks the output (the one in use, where the tray icon was
// clicked) and knows the bars, neither of which it tells an app. Main
// thread, before the window shows.
func fillWorkArea(win uintptr) bool {
	l := &layerShell
	l.once.Do(func() {
		shell, err := purego.Dlopen("libgtk-layer-shell.so.0", purego.RTLD_LAZY)
		if err != nil {
			return
		}
		gtk, err := purego.Dlopen("libgtk-3.so.0", purego.RTLD_LAZY)
		if err != nil {
			return
		}
		l.ok = bindGTK(shell, &l.isLayerWindow, "gtk_layer_is_layer_window") &&
			bindGTK(shell, &l.setAnchor, "gtk_layer_set_anchor") &&
			bindGTK(shell, &l.setMargin, "gtk_layer_set_margin") &&
			bindGTK(shell, &l.setMonitor, "gtk_layer_set_monitor") &&
			bindGTK(gtk, &l.setSizeReq, "gtk_widget_set_size_request")
	})
	if !l.ok || win == 0 || !l.isLayerWindow(win) {
		return false
	}
	l.setMonitor(win, 0)
	for edge := int32(0); edge < 4; edge++ { // left, right, top, bottom
		l.setMargin(win, edge, 0)
		l.setAnchor(win, edge, true)
	}
	l.setSizeReq(win, 1, 1) // the anchors size it
	return true
}

// followLightScheme turns the app light when the desktop turns light.
// GTK reads its own dark setting (settings.ini, which KDE writes) once at
// the start, and MyGo only ever adds to it: an app started on a dark
// desktop stayed dark until it was restarted.
func followLightScheme(tray *mygo.Tray) {
	gtk, err := purego.Dlopen("libgtk-3.so.0", purego.RTLD_LAZY)
	if err != nil {
		return
	}
	gobject, err := purego.Dlopen("libgobject-2.0.so.0", purego.RTLD_LAZY)
	if err != nil {
		return
	}
	var settings func() uintptr
	var set func(obj uintptr, name string, value int32, end uintptr)
	if !bindGTK(gtk, &settings, "gtk_settings_get_default") || !bindGTK(gobject, &set, "g_object_set") {
		return
	}
	tray.OnAppearanceChange(func() {
		go mygo.RunOnMain(func() { // after MyGo has handled the same signal
			if s := settings(); s != 0 && !tray.Dark() {
				set(s, "gtk-application-prefer-dark-theme", 0, 0)
			}
		})
	})
}

//go:build !linux

package main

// The desktop's declared colors: Linux only (gtktheme_linux.go).
func (realProbes) desktopColors() desktopColors { return nil }
func (realProbes) desktopStamp() desktopStamp   { return desktopStamp{} }
func (realProbes) reloadDesktop()               {}

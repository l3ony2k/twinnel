//go:build !linux

package main

import "github.com/egoist/mygo"

// requestInstanceLock reports whether this is the only copy
// (instance_linux.go keys it by the helper's socket too).
func requestInstanceLock(func(string) string) bool { return mygo.App.RequestSingleInstanceLock() }

// setProgramName names the program for GTK: Linux only (gtk_linux.go).
func setProgramName() {}

// followLightScheme: Linux only (gtk_linux.go).
func followLightScheme(*mygo.Tray) {}

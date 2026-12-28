//go:build linux

package main

import (
	"crypto/sha256"
	"encoding/hex"

	"github.com/egoist/mygo"
)

// requestInstanceLock reports whether this is the only copy; else it has
// handed its command line to the running one, which opens its window.
//
// MyGo keys the lock by the app's name. A development or test run against
// a scratch helper (TWINNEL_SOCKET) takes a lock of its own, so that it
// never turns up the installed app's window, nor keeps that app from
// starting.
func requestInstanceLock(getenv func(string) string) bool {
	name := mygo.App.Name()
	defer mygo.App.SetName(name)
	mygo.App.SetName(instanceName(name, getenv("TWINNEL_SOCKET")))
	return mygo.App.RequestSingleInstanceLock()
}

// instanceName is the name the lock is taken under.
func instanceName(name, socket string) string {
	if socket == "" {
		return name
	}
	sum := sha256.Sum256([]byte(socket))
	return name + "-dev-" + hex.EncodeToString(sum[:4])
}

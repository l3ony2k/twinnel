//go:build !darwin && !linux

package main

// probeLiveSetup: Windows comes later; nothing is detected.
func probeLiveSetup() liveSetup { return liveSetup{} }

//go:build darwin

package main

import (
	"os"

	"github.com/l3ony2k/twinnel/core/takeover"
	"github.com/l3ony2k/twinnel/platform/darwin/takeoverprobe"
)

func takeoverProbe() takeover.Probe { return newDarwinProbe() }

func newDarwinProbe() *takeoverprobe.Probe {
	home, _ := os.UserHomeDir()
	return takeoverprobe.New(home)
}

//go:build darwin

package main

import (
	"github.com/l3ony2k/twinnel/core/takeover"
	"github.com/l3ony2k/twinnel/platform/darwin/takeoverprobe"
)

func liveServices(home string) takeover.Probe { return takeoverprobe.New(home) }

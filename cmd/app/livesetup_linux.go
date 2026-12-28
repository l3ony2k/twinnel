//go:build linux

package main

import (
	"github.com/l3ony2k/twinnel/core/takeover"
	"github.com/l3ony2k/twinnel/platform/linux"
)

func liveServices(home string) takeover.Probe { return linux.NewProbeFor(home) }

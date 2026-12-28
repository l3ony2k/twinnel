//go:build linux

package main

import (
	"github.com/l3ony2k/twinnel/core/takeover"
	"github.com/l3ony2k/twinnel/platform/linux"
)

func takeoverProbe() takeover.Probe { return linux.NewProbe() }

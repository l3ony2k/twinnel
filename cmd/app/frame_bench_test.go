package main

import (
	"testing"

	"github.com/egoist/mygo/ui"
)

// A frame of each window: what every status update and pointer move costs.
func BenchmarkFrame(b *testing.B) {
	old, oldLook := plat, look
	b.Cleanup(func() { plat, look = old, oldLook })
	plat = platformFor("linux")
	resetFlags()
	a, _ := layoutApp(b)
	run := func(name string, view func(*ui.Context), w, h int) {
		b.Run(name, func(b *testing.B) {
			tr := ui.NewTester(view, w, h)
			for range 4 { // the overview's rows settle
				tr.Frame()
			}
			b.ReportAllocs()
			for b.Loop() {
				tr.Frame()
			}
		})
	}
	for _, p := range []string{pageOverview, pageTailscale, pageHealth, pageSettings} {
		run(p, func(c *ui.Context) { a.page = p; a.mainView(c) }, 1100, 900)
	}
	run("panel", a.panelView, panelWidth, 900)
}

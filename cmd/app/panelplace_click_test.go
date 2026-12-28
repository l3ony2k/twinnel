package main

import (
	"testing"
	"time"

	"github.com/egoist/mygo/ui"

	"github.com/l3ony2k/twinnel/core/i18n"
	"github.com/l3ony2k/twinnel/core/status"
)

// The panel in its corner of a surface over the work area (Linux): its
// controls take the pointer, a press beside it closes it, one on its own
// empty room does not. The surface that catches the press beside it once
// lay over the panel and took every click.
func TestPanelInCornerTakesClicks(t *testing.T) {
	const w, h = 1600, 961
	for _, pos := range []string{"top-right", "bottom-right", "top-left", "center"} {
		t.Run(pos, func(t *testing.T) {
			asLinux(t)
			oldT := i18n.T
			t.Cleanup(func() { i18n.T = oldT; resetFlags() })
			resetFlags()
			i18n.Set("zh")
			a, _ := layoutApp(t)
			snap := a.shotSnap
			a.shotSnap = func(s *status.Snapshot) { snap(s); s.Helper.State = status.HelperConnected }
			closed := 0
			tr := ui.NewTesterWith(func(c *ui.Context) { a.panelInCorner(c, pos, func() { closed++ }) }, w, h, ui.TesterOptions{Dark: true})
			tr.Frame()
			tr.Frame()
			T := i18n.T
			// The tester fails when the pointer would reach something else;
			// a right click finds the row and does not open or quit.
			for _, label := range []string{T.PanelQuit, T.PanelOpen, T.Recovery} {
				if err := tr.RightClick(label); err != nil {
					t.Error(err)
				}
			}
			if err := tr.Click("全局"); err != nil {
				t.Error(err)
			}
			if closed != 0 {
				t.Fatalf("a click on the panel closed it")
			}
			x := float32(w / 4)
			if pos == "top-left" {
				x = w * 3 / 4
			}
			tr.ClickAt(x, h/2)
			if closed == 0 {
				t.Error("a press beside the panel does not close it")
			}
		})
	}
}

// A menu opened from the panel takes the keyboard on Wayland: the panel
// stays, or the menu would go with it.
func TestPanelStaysUnderItsMenu(t *testing.T) {
	old := panelMenuAt
	t.Cleanup(func() { panelMenuAt = old })
	panelMenuAt = time.Time{}
	if !panelBlurCloses(false, time.Now()) || panelBlurCloses(true, time.Now()) {
		t.Error("only a panel that is a window of its own size closes on blur")
	}
	tr := panelTester(t, "linux", nil)
	if err := tr.Click(i18n.T.Recovery); err != nil {
		t.Fatal(err)
	}
	if len(tr.Menu()) == 0 {
		t.Fatal("no menu")
	}
	if panelBlurCloses(false, time.Now()) {
		t.Error("the menu's blur closes the panel")
	}
	if !panelBlurCloses(false, time.Now().Add(time.Second)) {
		t.Error("a later blur does not close it")
	}
}

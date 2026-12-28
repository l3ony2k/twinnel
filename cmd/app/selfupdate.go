package main

import (
	"context"
	"errors"
	"log"
	"time"

	"github.com/egoist/mygo"

	"github.com/l3ony2k/twinnel/core/status"
)

// 更新 on the 关于 page: the app replaces itself with the latest release,
// starts again, and then brings the helper to its version. MyGo's updater
// downloads the archive and installs it only when it is signed with the key
// the app was built with (scripts/updatepack makes both, docs/release.md).
// A copy that cannot replace itself (a pacman or system-wide install, an
// AppImage, a build without the key) keeps the link to the release page.

// appUpdate is a found update; *mygo.Update.
type appUpdate interface {
	Install(ctx context.Context, progress func(downloaded, total int64)) error
}

// selfUpdater is MyGo's updater; tests replace it.
var selfUpdater = struct {
	enabled  func() bool
	check    func(ctx context.Context) (appUpdate, error)
	relaunch func(args ...string)
}{
	enabled: mygo.Updater.Enabled,
	check: func(ctx context.Context) (appUpdate, error) {
		up, err := mygo.Updater.Check(ctx)
		if up == nil { // never a nil *Update in a non-nil interface
			return nil, err
		}
		return up, err
	},
	relaunch: func(args ...string) { mygo.App.Relaunch(args...) },
}

// errNoUpdateFiles: the release is newer, but its signed update is not
// there (not uploaded yet, or a release from before updates).
var errNoUpdateFiles = errors.New("the release has no update for this platform")

// updateTimeout bounds the download and the install; a download that
// stops arriving fails earlier (MyGo's updater).
const updateTimeout = 30 * time.Minute

// installUpdate downloads and installs the release 检查更新 found, then
// starts the new version at 关于. Main thread.
func (a *app) installUpdate() {
	v := &a.about
	if v.installing || a.hm.running != "" || a.shotMode {
		return
	}
	v.installing, v.percent, v.installErr = true, 0, nil
	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), updateTimeout)
		defer cancel()
		up, err := selfUpdater.check(ctx)
		if err == nil && up == nil {
			err = errNoUpdateFiles
		}
		if err == nil {
			last := 0
			err = up.Install(ctx, func(done, total int64) {
				p := updatePercent(done, total)
				if p == last {
					return
				}
				last = p
				mygo.RunOnMain(func() { a.about.percent = p; a.invalidate() })
			})
		}
		mygo.RunOnMain(func() { a.updateInstalled(err) })
	}()
}

func updatePercent(done, total int64) int {
	if total <= 0 {
		return 0
	}
	return int(min(max(done*100/total, 0), 100))
}

// updateInstalled ends installUpdate. Main thread.
func (a *app) updateInstalled(err error) {
	v := &a.about
	v.installing = false
	if err != nil {
		log.Printf("update: %v", err)
		v.installErr = err
		a.invalidate()
		return
	}
	a.setHelperUpdateDue(true)
	selfUpdater.relaunch("--open=page:" + pageAbout)
}

// setHelperUpdateDue records that the helper follows the app's update at
// the next start.
func (a *app) setHelperUpdateDue(due bool) {
	if a.cfg.HelperUpdateDue == due {
		return
	}
	cfg := a.cfg
	cfg.HelperUpdateDue = due
	if err := status.SaveConfig(a.cfgPath, cfg); err != nil {
		log.Printf("update: %v", err) // 设置 still offers the helper's 更新
	}
	a.cfg = cfg
}

// helperAfterUpdate is the second half of 更新: once the new version knows
// the helper's state, it updates an older one, which asks for the
// administrator password. Once: a refusal leaves 更新 in 设置. Main thread.
func (a *app) helperAfterUpdate(s status.Snapshot) {
	if !a.cfg.HelperUpdateDue || a.shotMode {
		return
	}
	switch {
	case s.Helper.State == status.HelperNotInstalled:
	case !s.Helper.Connected() || s.Helper.Status == nil:
		return // not known yet
	case helperOutdated(s) && s.WritesAllowed:
		defer a.updateHelper()
	}
	a.setHelperUpdateDue(false)
}

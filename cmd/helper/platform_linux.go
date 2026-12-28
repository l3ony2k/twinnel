//go:build linux

package main

import (
	"context"
	"errors"
	"os"
	"os/user"
	"path/filepath"
	"strconv"
	"time"

	"github.com/l3ony2k/twinnel/core/engine"
	"github.com/l3ony2k/twinnel/core/foreign"
	"github.com/l3ony2k/twinnel/core/health"
	"github.com/l3ony2k/twinnel/core/service"
	"github.com/l3ony2k/twinnel/core/store"
	"github.com/l3ony2k/twinnel/platform/linux"
	"github.com/l3ony2k/twinnel/platform/linux/systemd"
)

// Secrets stay in <state-dir>/secrets.json (0600, root-owned when
// installed) on Linux; a Secret Service backend comes later.
const secureSecrets = "" // --secrets auto when running as root

func newKeychain(string) (store.Secrets, error) {
	return nil, errors.New("--secrets keychain is only available on macOS; Linux keeps secrets in <state-dir>/secrets.json")
}

func platformServices() service.Manager { return systemd.New() }

// lookupGroup is user.LookupGroup (replaced in tests).
var lookupGroup = user.LookupGroup

// tailnetInterface is the device of `ip route get 100.100.100.100`
// (read-only; tailscale0 normally).
func tailnetInterface(ctx context.Context) (string, error) {
	r, err := linux.New(linux.Options{}).RouteGet(ctx, "100.100.100.100")
	return r.Interface, err
}

// setupPlatform attaches the Linux pieces:
//   - the systemd unit names replace the macOS labels in settings (only
//     labels still at their macOS default);
//   - the socket group: the macOS default "admin" rarely exists on Linux,
//     so when it does not, sudo, wheel or Twinnel is used (linux.SocketGroup);
//   - the Tailscale interface lookup and the health scheduler over
//     linux.Env. There is no network watcher on Linux yet: health runs on
//     the interval and after applies and service operations.
func setupPlatform(e *engine.Engine, o *options) func(ctx context.Context) {
	linuxSettings(e)
	e.Autostarts = autostartSource(o)
	o.group = linuxGroup(o.group)
	e.PortOwner = func(ctx context.Context, port int) (*foreign.Process, error) {
		return foreign.ProcPortOwner(ctx, "/proc", port)
	}

	switch o.tailnetIface {
	case "", "auto":
		e.TailnetInterface = tailnetInterface
		e.SearchDomains = searchDomains(func() health.Env { return linux.New(linux.Options{}) })
	case "none":
	default:
		name := o.tailnetIface
		e.TailnetInterface = func(context.Context) (string, error) { return name, nil }
	}
	setupTakeover(e, o)
	if !o.noHealth {
		e.SetHealth(&health.Scheduler{
			Runner:   &health.Runner{Registry: health.DefaultRegistry(), Timeout: 15 * time.Second},
			NewEnv:   func() health.Env { return linux.New(healthOptions(e, o)) },
			Interval: o.healthInterval,
		})
		e.EgressProbe = egressProbe(func() health.Env {
			opt := healthOptions(e, o)
			opt.Settings.Egress = true
			return linux.New(opt)
		})
	}
	return func(context.Context) {}
}

// setupTakeover attaches the read-only takeover probe. harden.* would
// replace the distribution's unit, which already runs mihomo as its own
// account: not offered here.
func setupTakeover(e *engine.Engine, o *options) {
	e.NoHarden = true
	home := o.takeoverHome
	if home == "" {
		home = sessionHome("/run/user")
	}
	p := linux.NewProbeFor(home)
	p.Run = linux.SafeRunner(10 * time.Second)
	if o.takeoverServices != "" {
		p.UnitDirs = []string{o.takeoverServices}
	}
	if st, err := e.Store.Settings(); err == nil {
		p.TailscaleBin = st.Tailscale.Binary
	}
	if o.tailnetStatus != "" && e.Tailnet != nil {
		p.TailnetStatus = e.Tailnet.Status
	}
	p.TailnetIface = e.TailnetInterface
	e.TakeoverProbe = p
}

// sessionHome is the home of the person logged in (the first regular user
// with a runtime dir under runUser, /run/user), else the helper's own.
func sessionHome(runUser string) string {
	entries, _ := os.ReadDir(runUser)
	for _, d := range entries {
		// 1000 and up are people on every mainstream distribution; a
		// login screen's account is below.
		if uid, err := strconv.Atoi(d.Name()); err == nil && uid >= 1000 {
			if u, err := user.LookupId(d.Name()); err == nil && filepath.IsAbs(u.HomeDir) {
				return u.HomeDir
			}
		}
	}
	home, _ := os.UserHomeDir()
	return home
}

// linuxSettings rewrites the macOS default service labels to the Linux
// unit names (twinnel-mihomo, tailscaled, twinnel-helper) once.
func linuxSettings(e *engine.Engine) {
	st, err := e.Store.Settings()
	if err != nil {
		return
	}
	if linux.LinuxLabels(st) {
		if err := e.Store.SaveSettings(st); err != nil {
			e.Log.Warn("could not save the Linux service names", "err", err)
		}
	}
}

// linuxGroup keeps an explicit or existing group and replaces the macOS
// default "admin" when the system has no such group.
func linuxGroup(g string) string {
	if g != "" && g != "admin" {
		return g
	}
	if _, err := lookupGroup("admin"); err == nil {
		return "admin"
	}
	name, _ := linux.SocketGroup(lookupGroup)
	return name
}

// healthOptions points the checks at the mihomo the helper manages, read
// fresh from settings for every run.
func healthOptions(e *engine.Engine, opts *options) linux.Options {
	o := linux.Options{TailscaleStatus: devTailnetStatus(e, opts), Dataplane: health.NetProbes{}}
	settings := health.DefaultSettings()
	o.Settings = &settings
	healthExtras(e, &settings)
	st, err := e.Store.Settings()
	if err != nil {
		return o
	}
	// 防泄漏's groups and 定期检测: the same rule the CLI doctor uses.
	settings.ApplyUserChoices(st.LeakGuardGroups, st.HealthEgress)
	o.Controller = st.Mihomo.Controller
	o.ConfigPath = e.RunningConfig(st)
	o.TailscaleBin = st.Tailscale.Binary
	if e.Secrets != nil {
		if s, err := e.Secrets.Get(store.SecretController); err == nil {
			o.Secret = s
		}
	}
	return o
}

package linux

import (
	"context"
	"maps"
	"os"
	"path/filepath"
	"slices"
	"sort"
	"strings"
	"time"

	"github.com/l3ony2k/twinnel/core/mihomo"
	"github.com/l3ony2k/twinnel/core/tailscale"
	"github.com/l3ony2k/twinnel/core/takeover"
	"github.com/l3ony2k/twinnel/platform/linux/systemd"
)

// UnitDirs are the unit directories in systemd's precedence order (an
// earlier directory hides a unit of the same name in a later one): system
// units, then the user's own units under home.
func UnitDirs(home string) []string {
	dirs := []string{"/etc/systemd/system", "/run/systemd/system", "/usr/local/lib/systemd/system",
		"/usr/lib/systemd/system", "/lib/systemd/system"}
	if home != "" {
		dirs = append(dirs, filepath.Join(home, ".config", "systemd", "user"))
	}
	return dirs
}

// KindUserUnit is the ServiceDef.Kind of a unit in a user's own systemd
// instance, which the helper does not manage.
const KindUserUnit = "systemd-user"

func kindOf(dir string) string {
	if strings.Contains(dir, filepath.Join("systemd", "user")) {
		return KindUserUnit
	}
	return takeover.KindSystemd
}

// ScanUnits reads *.service files in dirs that mention mihomo, clash or
// tailscale and returns them as takeover.ServiceDefs, with their drop-ins
// (name.service.d/*.conf) merged. Read-only; templates (name@.service) are
// not resolved. A unit hidden by one of the same name in an earlier
// directory is skipped, as systemd does.
func ScanUnits(dirs []string, readFile func(string) ([]byte, error)) []takeover.ServiceDef {
	if readFile == nil {
		readFile = os.ReadFile
	}
	seen := map[string]bool{}
	var out []takeover.ServiceDef
	for _, d := range dirs {
		paths, _ := filepath.Glob(filepath.Join(d, "*.service"))
		sort.Strings(paths)
		for _, p := range paths {
			name := filepath.Base(p)
			if seen[name] || strings.Contains(name, "@") {
				continue
			}
			seen[name] = true
			b, err := readFile(p)
			if err != nil {
				continue
			}
			b = append(b, dropIns(dirs, name, kindOf(d), readFile)...)
			s := strings.ToLower(string(b))
			if !strings.Contains(s, "mihomo") && !strings.Contains(s, "clash") && !strings.Contains(s, "tailscale") {
				continue
			}
			u := systemd.ParseUnitFile(b)
			argv := systemd.SplitExec(u.Get("Service", "ExecStart"))
			if len(argv) == 0 {
				continue
			}
			out = append(out, takeover.ServiceDef{
				Label: strings.TrimSuffix(name, ".service"), Path: p, Kind: kindOf(d),
				Program: argv, User: u.Get("Service", "User"),
			})
		}
	}
	return out
}

// dropIns returns the drop-ins of unit name in the order systemd applies
// them (by file name, one in an earlier directory hiding its namesakes), to
// be read after the unit file itself. Only directories of the unit's own
// kind count: a user's drop-in does not change a system unit.
func dropIns(dirs []string, name, kind string, readFile func(string) ([]byte, error)) []byte {
	files := map[string]string{}
	for _, d := range dirs {
		if kindOf(d) != kind {
			continue
		}
		paths, _ := filepath.Glob(filepath.Join(d, name+".d", "*.conf"))
		for _, p := range paths {
			if _, hidden := files[filepath.Base(p)]; !hidden {
				files[filepath.Base(p)] = p
			}
		}
	}
	var out []byte
	for _, n := range slices.Sorted(maps.Keys(files)) {
		if b, err := readFile(files[n]); err == nil {
			out = append(append(out, '\n'), b...)
		}
	}
	return out
}

// DiscoverConfigPath finds the config file of a systemd unit running mihomo
// (from its -d / -f flags), else /etc/mihomo/config.yaml when it exists,
// else ~/.config/mihomo/config.yaml.
func DiscoverConfigPath(dirs []string, readFile func(string) ([]byte, error)) string {
	if readFile == nil {
		readFile = os.ReadFile
	}
	for _, s := range ScanUnits(dirs, readFile) {
		base := strings.ToLower(filepath.Base(s.Program[0]))
		if !strings.Contains(base, "mihomo") && !strings.Contains(base, "clash") {
			continue
		}
		if _, file := takeover.ConfigFromArgs(s.Program); file != "" {
			return file
		}
	}
	if _, err := readFile("/etc/mihomo/config.yaml"); err == nil {
		return "/etc/mihomo/config.yaml"
	}
	home, _ := os.UserHomeDir()
	return filepath.Join(home, ".config", "mihomo", "config.yaml")
}

// Probe is the read-only takeover.Probe for Linux (systemd).
type Probe struct {
	Home     string
	UnitDirs []string
	Run      CommandRunner
	ReadFile func(string) ([]byte, error)
	Stat     func(string) (os.FileInfo, error)
	// TailscaleBin is the tailscale CLI. Default: discovered.
	TailscaleBin string
	// TailnetStatus, if set, replaces `tailscale status --json`
	// (development: a saved status file).
	TailnetStatus func(ctx context.Context) ([]byte, error)
	// TailnetIface, if set, replaces the route lookup.
	TailnetIface func(ctx context.Context) (string, error)
}

var _ takeover.Probe = (*Probe)(nil)

// NewProbe returns a Probe for the current user.
func NewProbe() *Probe {
	home, _ := os.UserHomeDir()
	return NewProbeFor(home)
}

// NewProbeFor returns a Probe for the user whose home is home.
func NewProbeFor(home string) *Probe {
	return &Probe{Home: home, UnitDirs: UnitDirs(home), Run: ExecRunner(10 * time.Second),
		ReadFile: os.ReadFile, Stat: os.Stat}
}

func (p *Probe) UserHome() string { return p.Home }

// Services implements takeover.Probe.
func (p *Probe) Services(ctx context.Context) ([]takeover.ServiceDef, error) {
	svcs := ScanUnits(p.UnitDirs, p.ReadFile)
	if len(svcs) < 2 || p.Run == nil {
		return svcs, nil
	}
	// A package may bring a unit nobody enabled: the running ones first,
	// so discovery picks the mihomo that is in use.
	active := map[string]bool{}
	for _, s := range svcs {
		args := []string{"is-active", s.Label + ".service"}
		if s.Kind == KindUserUnit {
			args = append([]string{"--user"}, args...)
		}
		out, _ := p.Run(ctx, "systemctl", args...) // non-zero: not active
		active[s.Path] = strings.TrimSpace(string(out)) == "active"
	}
	slices.SortStableFunc(svcs, func(a, b takeover.ServiceDef) int {
		switch {
		case active[a.Path] == active[b.Path]:
			return 0
		case active[a.Path]:
			return -1
		}
		return 1
	})
	return svcs, nil
}

// MihomoVersion implements takeover.Probe (GET /version).
func (p *Probe) MihomoVersion(ctx context.Context, controller, secret string) (string, error) {
	c, err := mihomo.New(mihomo.Options{Address: controller, Secret: secret, Timeout: 3 * time.Second})
	if err != nil {
		return "", err
	}
	v, err := c.Version(ctx)
	if err != nil {
		return "", err
	}
	return v.Version, nil
}

func (p *Probe) env() *Env {
	return New(Options{Run: p.Run, TailscaleBin: p.TailscaleBin, ReadFile: p.ReadFile, UnitDirs: p.UnitDirs})
}

// TailscaleStatus implements takeover.Probe (`tailscale status --json`).
func (p *Probe) TailscaleStatus(ctx context.Context) ([]byte, error) {
	if p.TailnetStatus != nil {
		return p.TailnetStatus(ctx)
	}
	e := p.env()
	bin, err := e.tailscaleBin()
	if err != nil {
		return nil, err
	}
	out, err := p.Run(ctx, bin, "status", "--json")
	if err != nil && len(out) == 0 {
		return nil, err
	}
	return out, nil
}

// TailscaleInterface implements takeover.Probe: the device `ip route get
// 100.100.100.100` picks (usually tailscale0).
func (p *Probe) TailscaleInterface(ctx context.Context) (string, error) {
	if p.TailnetIface != nil {
		return p.TailnetIface(ctx)
	}
	r, err := p.env().RouteGet(ctx, "100.100.100.100")
	return r.Interface, err
}

// TailscaleInstall implements takeover.Probe.
func (p *Probe) TailscaleInstall() tailscale.Install {
	stat := p.Stat
	if stat == nil {
		stat = os.Stat
	}
	return tailscale.DetectInstall("linux", func(path string) bool {
		_, err := stat(path)
		return err == nil
	})
}

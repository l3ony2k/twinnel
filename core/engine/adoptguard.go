package engine

import (
	"errors"
	"fmt"
	"os"
	"os/user"
	"path/filepath"
	"slices"
	"strconv"

	"github.com/l3ony2k/twinnel/core/kernel"
	"github.com/l3ony2k/twinnel/core/takeover"
)

// adoptDirOwner decides who must own the adopted config dir from now on
// (the value of settings mihomo.config_dir_uid) and refuses setups a root
// helper must not write into:
//
//   - the config dir and the config file's dir have different owners;
//   - they are owned by root, but the setup was not found in a root-owned
//     LaunchDaemon or systemd system unit (a LaunchAgent in a home dir is
//     the user's to write, and must not be able to point the helper at /etc
//     or /Library);
//   - they are owned by a user other than the one whose setup is adopted
//     (the owner of the probe's home dir), or the account a root-owned
//     systemd unit runs mihomo as (User=, the usual Linux package);
//   - mihomo runs in a user's own systemd instance, which the helper does
//     not start or stop;
//   - a third user controls a directory above them.
//
// A helper not running as root (development) accepts anything and records
// the owner it sees.
func adoptDirOwner(probe takeover.Probe, m *takeover.MihomoSetup) (*int, error) {
	if m.Service != nil && m.Service.Kind == "systemd-user" {
		return nil, fmt.Errorf("mihomo runs as a user service (%s); Twinnel can only take over a system service", m.Service.Path)
	}
	dirs := []string{filepath.Clean(m.Dir)}
	if d := filepath.Dir(filepath.Clean(m.Config)); !slices.Contains(dirs, d) {
		dirs = append(dirs, d)
	}
	owner := -1
	for _, d := range dirs {
		fi, err := os.Stat(d)
		if err != nil {
			return nil, err
		}
		uid, _, ok := statOwner(fi)
		if !ok {
			return nil, nil // platform without owners
		}
		if owner >= 0 && uid != owner {
			return nil, fmt.Errorf("%s and %s have different owners (uid %d and %d)", dirs[0], d, owner, uid)
		}
		owner = uid
	}
	if geteuid() != 0 {
		if owner == 0 {
			return nil, nil
		}
		return &owner, nil
	}
	if owner == 0 {
		if err := rootService(m.Service); err != nil {
			return nil, fmt.Errorf("the config dir %s is owned by root, but %w; Twinnel only writes into a root-owned dir that a root-owned system service uses", dirs[0], err)
		}
		for _, d := range dirs {
			if err := checkOwnedPath(d, 0, 0); err != nil {
				return nil, err
			}
		}
		return nil, nil
	}
	if home := probe.UserHome(); home != "" && !serviceAccount(m.Service, owner) {
		fi, err := os.Stat(home)
		if err != nil {
			return nil, err
		}
		if uid, _, _ := statOwner(fi); uid != owner {
			return nil, fmt.Errorf("the config dir %s is owned by uid %d, not by the user whose setup is adopted (uid %d)", dirs[0], owner, uid)
		}
	}
	for _, d := range dirs {
		if err := checkOwnedPath(d, owner, owner); err != nil {
			return nil, err
		}
	}
	return &owner, nil
}

// rootService: svc is a system service whose definition only root can
// change.
func rootService(svc *takeover.ServiceDef) error {
	if svc == nil || (svc.Kind != takeover.KindLaunchDaemon && svc.Kind != takeover.KindSystemd) {
		return errors.New("the setup was not found in a system service")
	}
	fi, err := lstat(svc.Path)
	if err != nil {
		return err
	}
	if uid, _, _ := statOwner(fi); uid != 0 || !fi.Mode().IsRegular() {
		return fmt.Errorf("the service definition %s is not a root-owned file", svc.Path)
	}
	dir := filepath.Dir(svc.Path)
	di, err := lstat(dir)
	if err != nil {
		return err
	}
	uid, _, _ := statOwner(di)
	return checkOwnedPath(dir, uid, 0)
}

// lookupUser is user.Lookup (replaced in tests).
var lookupUser = user.Lookup

// serviceAccount: uid is the account a root-owned systemd unit runs mihomo
// as. The administrator gave the config dir to it, so the helper keeps
// writing there as that account's files.
func serviceAccount(svc *takeover.ServiceDef, uid int) bool {
	if svc == nil || svc.Kind != takeover.KindSystemd || svc.User == "" || rootService(svc) != nil {
		return false
	}
	if svc.User == strconv.Itoa(uid) {
		return true
	}
	u, err := lookupUser(svc.User)
	return err == nil && u.Uid == strconv.Itoa(uid)
}

// binaryWarning explains an adopted mihomo binary that a non-root user can
// replace while a root service runs it.
func binaryWarning(bin string) string {
	if bin == "" {
		return ""
	}
	t, err := kernel.CheckExec(bin)
	if err != nil || t.Trusted {
		return ""
	}
	return fmt.Sprintf("the mihomo binary %s can be replaced without root (%s), and the service runs it as root: anything running as that user can become root. Twinnel runs it only without root for its own checks; to close this after the adopt, move the service to the managed kernel and a root-owned config dir (twinnel helper harden plan)", bin, t.Why)
}

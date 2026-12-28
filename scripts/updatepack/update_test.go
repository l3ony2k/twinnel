package main

import (
	"crypto/ed25519"
	"encoding/base64"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
	"time"
)

// What pack and sign make is what the app's updater installs: a program
// with MyGo's updater replaces its own folder (its bundle on macOS) with
// the archive, keeps the files that are not the app's, and refuses an
// archive signed with another key. The server is local.
func TestAppInstallsUpdate(t *testing.T) {
	if testing.Short() {
		t.Skip("builds a program")
	}
	pub, key, _ := ed25519.GenerateKey(nil)
	_, otherKey, _ := ed25519.GenerateKey(nil)
	site := t.TempDir()
	srv := httptest.NewServer(http.FileServer(http.Dir(site)))
	defer srv.Close()

	target, exeName := runtime.GOOS+"-"+runtime.GOARCH, "Twinnel"
	if runtime.GOOS == "windows" {
		exeName += ".exe"
	}
	ld := "-X github.com/egoist/mygo.production=1 -X github.com/egoist/mygo.packageVersion=26.1.1" +
		" -X github.com/egoist/mygo.packageUpdateFeed=" + srv.URL + "/update-" + target + ".json" +
		" -X github.com/egoist/mygo.packageUpdateKey=" + base64.StdEncoding.EncodeToString(pub)
	build := t.TempDir()
	exe := filepath.Join(build, exeName)
	if out, err := exec.Command("go", "build", "-ldflags", ld, "-o", exe, "./testdata/probe").CombinedOutput(); err != nil {
		t.Fatalf("%v\n%s", err, out)
	}

	// lay lays the app out in dir as it is installed, and returns its
	// executable, its version file and the entries of the archive.
	lay := func(dir, version string) (string, string, []string) {
		app, entries := dir, []string{exeName, "bin", "VERSION"}
		bin, res := app, app
		if runtime.GOOS == "darwin" {
			app, entries = filepath.Join(dir, "Twinnel.app"), []string{"Twinnel.app"}
			bin, res = filepath.Join(app, "Contents", "MacOS"), filepath.Join(app, "Contents", "Resources")
		}
		b, err := os.ReadFile(exe)
		if err != nil {
			t.Fatal(err)
		}
		for p, c := range map[string][]byte{filepath.Join(bin, exeName): b, filepath.Join(res, "bin", "twinnel"): []byte(version), filepath.Join(res, "VERSION"): []byte(version)} {
			if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
				t.Fatal(err)
			}
			if err := os.WriteFile(p, c, 0o755); err != nil {
				t.Fatal(err)
			}
		}
		return filepath.Join(bin, exeName), filepath.Join(res, "VERSION"), entries
	}
	src := t.TempDir()
	_, _, entries := lay(src, "new")
	if err := pack(filepath.Join(site, "Twinnel_26.1.2_update_"+target+".tar.gz"), src, entries); err != nil {
		t.Fatal(err)
	}

	installed := filepath.Join(t.TempDir(), "twinnel")
	run, versionFile, _ := lay(installed, "old")
	keep := filepath.Join(installed, "mine.txt")
	if err := os.WriteFile(keep, []byte("mine"), 0o644); err != nil {
		t.Fatal(err)
	}
	read := func() string { b, _ := os.ReadFile(versionFile); return string(b) }

	if err := sign(otherKey, site, "26.1.2", srv.URL, time.Now()); err != nil {
		t.Fatal(err)
	}
	if out, err := exec.Command(run).CombinedOutput(); err == nil || !strings.Contains(string(out), "not signed with") || read() != "old" {
		t.Fatalf("another key: %v %s (version %q)", err, out, read())
	}
	if err := sign(key, site, "26.1.2", srv.URL, time.Now()); err != nil {
		t.Fatal(err)
	}
	if out, err := exec.Command(run).CombinedOutput(); err != nil || !strings.Contains(string(out), "installed 26.1.2") {
		t.Fatalf("install: %v %s", err, out)
	}
	// macOS swaps the bundle once the app has exited.
	for end := time.Now().Add(10 * time.Second); read() != "new" && time.Now().Before(end); {
		time.Sleep(50 * time.Millisecond)
	}
	if read() != "new" {
		t.Errorf("version after the update: %q", read())
	}
	if _, err := os.Stat(keep); err != nil {
		t.Error("the update removed a file that is not the app's")
	}
}

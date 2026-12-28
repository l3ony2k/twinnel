package main

import (
	"archive/tar"
	"compress/gzip"
	"crypto/ed25519"
	"encoding/base64"
	"encoding/json"
	"io"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
	"time"
)

func TestPackAndSign(t *testing.T) {
	src, out := t.TempDir(), t.TempDir()
	for p, mode := range map[string]os.FileMode{"Twinnel": 0o755, "bin/twinnel": 0o755, "VERSION": 0o644, "install.sh": 0o755} {
		p = filepath.Join(src, p)
		if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(p, []byte("x"), mode); err != nil {
			t.Fatal(err)
		}
	}
	name := "Twinnel_26.1.1_update_linux-amd64.tar.gz"
	if err := pack(filepath.Join(out, name), src, []string{"Twinnel", "bin", "VERSION"}); err != nil {
		t.Fatal(err)
	}
	f, err := os.Open(filepath.Join(out, name))
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	gz, err := gzip.NewReader(f)
	if err != nil {
		t.Fatal(err)
	}
	got := map[string]int64{}
	for tr := tar.NewReader(gz); ; {
		h, err := tr.Next()
		if err == io.EOF {
			break
		}
		if err != nil {
			t.Fatal(err)
		}
		got[h.Name] = h.Mode & 0o777
	}
	if len(got) != 4 || got["install.sh"] != 0 || runtime.GOOS != "windows" && (got["Twinnel"] != 0o755 || got["VERSION"] != 0o644) {
		t.Errorf("entries: %v", got)
	}

	pub, key, _ := ed25519.GenerateKey(nil)
	if err := sign(key, out, "26.1.1", "https://example.com/v26.1.1/", time.Unix(0, 0)); err != nil {
		t.Fatal(err)
	}
	b, err := os.ReadFile(filepath.Join(out, "update-linux-amd64.json"))
	if err != nil {
		t.Fatal(err)
	}
	var m manifest
	if err := json.Unmarshal(b, &m); err != nil {
		t.Fatal(err)
	}
	size, digest, _ := hashFile(filepath.Join(out, name))
	sig, _ := base64.StdEncoding.DecodeString(m.Signature)
	if m.Version != "26.1.1" || m.Size != size || m.URL != "https://example.com/v26.1.1/"+name || !ed25519.Verify(pub, digest, sig) {
		t.Errorf("manifest: %+v", m)
	}
	if err := sign(key, out, "26.1.2", "https://example.com", time.Now()); err == nil {
		t.Error("signed a release without archives")
	}
}

func TestSigningKeyMustMatch(t *testing.T) {
	pub, key, _ := ed25519.GenerateKey(nil)
	_, other, _ := ed25519.GenerateKey(nil)
	file := filepath.Join(t.TempDir(), "update.pub")
	if err := os.WriteFile(file, []byte(base64.StdEncoding.EncodeToString(pub)+"\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if _, err := signingKey(base64.StdEncoding.EncodeToString(key), file); err != nil {
		t.Error(err)
	}
	for _, bad := range []string{"", "abc", base64.StdEncoding.EncodeToString(other)} {
		_, err := signingKey(bad, file)
		if err == nil {
			t.Errorf("accepted %q", bad)
		} else if bad != "" && strings.Contains(err.Error(), bad) {
			t.Error("the error shows the key")
		}
	}
}

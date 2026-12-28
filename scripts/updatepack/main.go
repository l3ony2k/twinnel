// Command updatepack makes the files 更新 in the app installs (MyGo's
// updater, cmd/app/selfupdate.go): an archive of the app per platform and a
// signed manifest naming it.
//
//	updatepack pack -o OUT.tar.gz DIR ENTRY...
//	updatepack sign -version V -base URL [-pub FILE] DIR
//
// pack archives entries of DIR. sign writes DIR/update-<target>.json for
// every Twinnel_<V>_update_<target>.tar.gz in DIR, signed with the Ed25519
// private key in $TWINNEL_UPDATE_PRIVATE_KEY (base64, as `mygo keygen`
// writes it), which must belong to the public key in FILE
// (packaging/update.pub). It never prints the key.
package main

import (
	"archive/tar"
	"compress/gzip"
	"crypto/ed25519"
	"crypto/sha256"
	"encoding/base64"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"io/fs"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"time"
)

const keyEnv = "TWINNEL_UPDATE_PRIVATE_KEY"

func main() {
	if err := run(os.Args[1:]); err != nil {
		fmt.Fprintln(os.Stderr, "updatepack:", err)
		os.Exit(1)
	}
}

func run(args []string) error {
	if len(args) == 0 {
		return errors.New("usage: updatepack pack|sign …")
	}
	f := flag.NewFlagSet(args[0], flag.ContinueOnError)
	switch args[0] {
	case "pack":
		out := f.String("o", "", "archive to write")
		if err := f.Parse(args[1:]); err != nil {
			return err
		}
		if *out == "" || f.NArg() < 2 {
			return errors.New("usage: updatepack pack -o OUT.tar.gz DIR ENTRY...")
		}
		return pack(*out, f.Arg(0), f.Args()[1:])
	case "sign":
		version := f.String("version", "", "version of the release")
		base := f.String("base", "", "URL of the release's assets")
		pub := f.String("pub", "packaging/update.pub", "public key the app is built with")
		if err := f.Parse(args[1:]); err != nil {
			return err
		}
		if *version == "" || *base == "" || f.NArg() != 1 {
			return errors.New("usage: updatepack sign -version V -base URL DIR")
		}
		key, err := signingKey(os.Getenv(keyEnv), *pub)
		if err != nil {
			return err
		}
		return sign(key, f.Arg(0), *version, *base, time.Now())
	}
	return fmt.Errorf("unknown command %q", args[0])
}

// pack writes entries of dir, with their modes and links, owned by nobody
// in particular.
func pack(out, dir string, entries []string) (err error) {
	w, err := os.Create(out)
	if err != nil {
		return err
	}
	defer func() {
		if cerr := w.Close(); err == nil {
			err = cerr
		}
		if err != nil {
			os.Remove(out)
		}
	}()
	gz, _ := gzip.NewWriterLevel(w, gzip.BestCompression)
	tw := tar.NewWriter(gz)
	for _, e := range entries {
		if err := filepath.WalkDir(filepath.Join(dir, e), func(p string, _ fs.DirEntry, err error) error {
			if err != nil {
				return err
			}
			return addFile(tw, dir, p)
		}); err != nil {
			return err
		}
	}
	return errors.Join(tw.Close(), gz.Close())
}

func addFile(tw *tar.Writer, dir, p string) error {
	info, err := os.Lstat(p)
	if err != nil {
		return err
	}
	link := ""
	if info.Mode()&fs.ModeSymlink != 0 {
		if link, err = os.Readlink(p); err != nil {
			return err
		}
	}
	hdr, err := tar.FileInfoHeader(info, link)
	if err != nil {
		return err
	}
	rel, err := filepath.Rel(dir, p)
	if err != nil {
		return err
	}
	hdr.Name = filepath.ToSlash(rel)
	if info.IsDir() {
		hdr.Name += "/"
	}
	hdr.Uid, hdr.Gid, hdr.Uname, hdr.Gname = 0, 0, "", ""
	if err := tw.WriteHeader(hdr); err != nil || !info.Mode().IsRegular() {
		return err
	}
	f, err := os.Open(p)
	if err != nil {
		return err
	}
	defer f.Close()
	_, err = io.Copy(tw, f)
	return err
}

// signingKey decodes the private key and checks that it is pubFile's.
func signingKey(text, pubFile string) (ed25519.PrivateKey, error) {
	if strings.TrimSpace(text) == "" {
		return nil, fmt.Errorf("%s is not set", keyEnv)
	}
	b, err := base64.StdEncoding.DecodeString(strings.TrimSpace(text))
	if err != nil || len(b) != ed25519.PrivateKeySize {
		return nil, fmt.Errorf("%s is not an update key", keyEnv)
	}
	pub, err := os.ReadFile(pubFile)
	if err != nil {
		return nil, err
	}
	key := ed25519.PrivateKey(b)
	if base64.StdEncoding.EncodeToString(key.Public().(ed25519.PublicKey)) != strings.TrimSpace(string(pub)) {
		return nil, fmt.Errorf("%s does not belong to %s: installed apps would refuse the update", keyEnv, pubFile)
	}
	return key, nil
}

// manifest is MyGo's update manifest (update-<target>.json).
type manifest struct {
	Version   string `json:"version"`
	Date      string `json:"date"`
	URL       string `json:"url"`
	Size      int64  `json:"size"`
	Signature string `json:"signature"`
}

func sign(key ed25519.PrivateKey, dir, version, base string, now time.Time) error {
	prefix, suffix := "Twinnel_"+version+"_update_", ".tar.gz"
	ents, err := os.ReadDir(dir)
	if err != nil {
		return err
	}
	n := 0
	for _, e := range ents {
		target, ok := strings.CutPrefix(e.Name(), prefix)
		if !ok || !strings.HasSuffix(target, suffix) {
			continue
		}
		target = strings.TrimSuffix(target, suffix)
		size, digest, err := hashFile(filepath.Join(dir, e.Name()))
		if err != nil {
			return err
		}
		m := manifest{Version: version, Date: now.UTC().Format(time.RFC3339), Size: size,
			URL:       strings.TrimSuffix(base, "/") + "/" + url.PathEscape(e.Name()),
			Signature: base64.StdEncoding.EncodeToString(ed25519.Sign(key, digest))}
		b, err := json.MarshalIndent(m, "", "  ")
		if err != nil {
			return err
		}
		name := "update-" + target + ".json"
		if err := os.WriteFile(filepath.Join(dir, name), append(b, '\n'), 0o644); err != nil {
			return err
		}
		fmt.Println(name)
		n++
	}
	if n == 0 {
		return fmt.Errorf("no %s*%s in %s", prefix, suffix, dir)
	}
	return nil
}

func hashFile(p string) (int64, []byte, error) {
	f, err := os.Open(p)
	if err != nil {
		return 0, nil, err
	}
	defer f.Close()
	h := sha256.New()
	n, err := io.Copy(h, f)
	return n, h.Sum(nil), err
}

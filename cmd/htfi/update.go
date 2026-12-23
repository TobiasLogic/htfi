package main

import (
	"archive/tar"
	"archive/zip"
	"bytes"
	"compress/gzip"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strconv"
	"strings"
	"time"

	"github.com/TobiasLogic/htfi/internal/release"
)

// releaseRoot is the public root key, set when a release is built. A build without it can't update itself.
var releaseRoot = ""

const defaultReleases = "https://github.com/TobiasLogic/htfi/releases"

func (a *app) update(ctx context.Context) error {
	if releaseRoot == "" || version == "dev" {
		return errors.New("this htfi was built from source, so it can't update itself. Install a release to get updates")
	}
	root, err := release.ParseKey(releaseRoot)
	if err != nil {
		return err
	}
	from := strings.TrimRight(os.Getenv("HTFI_RELEASES"), "/")
	if from == "" {
		from = defaultReleases
	}
	if !strings.HasPrefix(from, "https://") && !strings.HasPrefix(from, "http://127.0.0.1:") {
		return errors.New("HTFI_RELEASES must start with https://")
	}
	raw, err := a.download(ctx, from+"/latest/download/manifest.json", 1<<20)
	if err != nil {
		return err
	}
	seenFile := filepath.Join(filepath.Dir(a.creds.path), "revocations-seen")
	seen := int64(0)
	if b, err := os.ReadFile(seenFile); err == nil {
		seen, _ = strconv.ParseInt(strings.TrimSpace(string(b)), 10, 64)
	}
	m, serial, err := release.Verify(root, raw, seen, time.Now())
	if serial > seen {
		_ = os.MkdirAll(filepath.Dir(seenFile), 0o700)
		_ = os.WriteFile(seenFile, []byte(strconv.FormatInt(serial, 10)+"\n"), 0o600)
	}
	if err != nil {
		return fmt.Errorf("refusing the update: %w", err)
	}
	c, err := release.Compare(m.Version, version)
	if err != nil {
		return err
	}
	if c < 0 {
		return fmt.Errorf("refusing the update: %s is older than the installed %s", m.Version, version)
	}
	if c == 0 {
		return a.updated(m.Version, false)
	}
	name, ext := "htfi_"+runtime.GOOS+"_"+runtime.GOARCH, ".tar.gz"
	if runtime.GOOS == "windows" {
		ext = ".zip"
	}
	f, ok := m.File(name + ext)
	if !ok {
		return fmt.Errorf("%s has no build for %s/%s", m.Version, runtime.GOOS, runtime.GOARCH)
	}
	archive, err := a.download(ctx, from+"/download/"+m.Version+"/"+f.Name, f.Size)
	if err != nil {
		return err
	}
	sum := sha256.Sum256(archive)
	if int64(len(archive)) != f.Size || hex.EncodeToString(sum[:]) != f.SHA256 {
		return fmt.Errorf("refusing the update: %s doesn't match the signed manifest", f.Name)
	}
	bin, err := unpack(archive, runtime.GOOS == "windows")
	if err != nil {
		return err
	}
	if err := replaceSelf(ctx, bin, m.Version); err != nil {
		return err
	}
	return a.updated(m.Version, true)
}

func (a *app) updated(v string, changed bool) error {
	if a.json {
		return a.printJSON(map[string]any{"version": v, "updated": changed})
	}
	if changed {
		fmt.Fprintf(a.stdout, "Updated htfi from %s to %s.\n", version, v)
	} else {
		fmt.Fprintf(a.stdout, "htfi %s is the latest version.\n", v)
	}
	return nil
}

func (a *app) download(ctx context.Context, url string, limit int64) ([]byte, error) {
	ctx, cancel := context.WithTimeout(ctx, 10*time.Minute)
	defer cancel()
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, url, nil)
	if err != nil {
		return nil, err
	}
	req.Header.Set("User-Agent", a.client.ua)
	resp, err := a.client.long.Do(req)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("%s answered %s", url, resp.Status)
	}
	b, err := io.ReadAll(io.LimitReader(resp.Body, limit+1))
	if err == nil && int64(len(b)) > limit {
		err = fmt.Errorf("%s is larger than expected", url)
	}
	return b, err
}

const maxBinary = 200 << 20

func unpack(b []byte, isZip bool) ([]byte, error) {
	if isZip {
		zr, err := zip.NewReader(bytes.NewReader(b), int64(len(b)))
		if err != nil {
			return nil, err
		}
		f, err := zr.Open("htfi.exe")
		if err != nil {
			return nil, err
		}
		defer f.Close()
		return io.ReadAll(io.LimitReader(f, maxBinary))
	}
	gz, err := gzip.NewReader(bytes.NewReader(b))
	if err != nil {
		return nil, err
	}
	tr := tar.NewReader(gz)
	for {
		h, err := tr.Next()
		if err != nil {
			return nil, fmt.Errorf("the archive holds no htfi: %w", err)
		}
		if h.Name == "htfi" && h.Typeflag == tar.TypeReg {
			return io.ReadAll(io.LimitReader(tr, maxBinary))
		}
	}
}

// replaceSelf writes the new binary next to the running one, checks that it starts, and swaps them with a rename, so an interrupted update leaves a working htfi.
func replaceSelf(ctx context.Context, bin []byte, want string) error {
	self, err := os.Executable()
	if err != nil {
		return err
	}
	if self, err = filepath.EvalSymlinks(self); err != nil {
		return err
	}
	pattern := ".htfi-update-*"
	if runtime.GOOS == "windows" {
		pattern += ".exe"
	}
	f, err := os.CreateTemp(filepath.Dir(self), pattern)
	if errors.Is(err, os.ErrPermission) {
		return fmt.Errorf("can't write to %s. Run the update as the user that installed htfi", filepath.Dir(self))
	}
	if err != nil {
		return err
	}
	defer os.Remove(f.Name())
	_, err = f.Write(bin)
	if err = errors.Join(err, f.Sync(), f.Close(), os.Chmod(f.Name(), 0o755)); err != nil {
		return err
	}
	ctx, cancel := context.WithTimeout(ctx, 20*time.Second)
	defer cancel()
	out, err := exec.CommandContext(ctx, f.Name(), "version").Output()
	if err != nil || !strings.HasPrefix(string(out), "htfi "+want+" ") {
		return errors.New("the downloaded htfi doesn't start on this machine. Nothing was changed")
	}
	if runtime.GOOS == "windows" {
		old := self + ".old"
		_ = os.Remove(old)
		if err := os.Rename(self, old); err != nil {
			return err
		}
		if err := os.Rename(f.Name(), self); err != nil {
			return errors.Join(err, os.Rename(old, self))
		}
		return nil
	}
	return os.Rename(f.Name(), self)
}

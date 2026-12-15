// Package reference pins the buf release that easyp format is compared with
// and provides the checksum-verified buf binary to tests.
//
// The pin lives in reference.json, the only place where the buf version, its
// per-platform SHA-256 checksums and the protocompile commit used by that buf
// are recorded. Changing the reference is a dedicated change that regenerates
// the compatibility corpus.
package reference

import (
	"context"
	"crypto/sha256"
	_ "embed"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"runtime"
	"sync"
	"testing"
	"time"
)

//go:embed reference.json
var pinJSON []byte

// Pin is the reference recorded in reference.json.
type Pin struct {
	Buf          BufPin          `json:"buf"`
	Protocompile ProtocompilePin `json:"protocompile"`
}

// BufPin identifies the reference buf release and its binaries.
type BufPin struct {
	Version     string `json:"version"`
	DownloadURL string `json:"download_url"`
	// Assets maps GOOS/GOARCH to the raw release binary.
	Assets map[string]Asset `json:"assets"`
}

// Asset is one release binary and its SHA-256 checksum.
type Asset struct {
	Name   string `json:"name"`
	SHA256 string `json:"sha256"`
}

// ProtocompilePin is the protocompile commit the reference buf is built with.
type ProtocompilePin struct {
	Module  string `json:"module"`
	Version string `json:"version"`
	Commit  string `json:"commit"`
}

// Load returns the embedded reference pin.
func Load() Pin {
	var pin Pin
	if err := json.Unmarshal(pinJSON, &pin); err != nil {
		panic(fmt.Sprintf("reference.json: %v", err))
	}
	return pin
}

var bufOnce = sync.OnceValues(func() (string, error) {
	return ensureBuf(context.Background(), Load().Buf)
})

// Buf returns the path of the pinned buf binary for the current platform. The
// binary is downloaded once into the user cache directory and its checksum is
// verified on every call. When the binary cannot be obtained the test is
// skipped, unless the CI environment variable is set, in which case it fails.
func Buf(tb testing.TB) string {
	tb.Helper()
	path, err := bufOnce()
	if err != nil {
		if os.Getenv("CI") != "" {
			tb.Fatalf("pinned buf is required in CI: %v", err)
		}
		tb.Skipf("pinned buf unavailable, skipping comparison with the reference (set CI=1 to fail instead): %v", err)
	}
	return path
}

func ensureBuf(ctx context.Context, pin BufPin) (string, error) {
	platform := runtime.GOOS + "/" + runtime.GOARCH
	asset, ok := pin.Assets[platform]
	if !ok {
		return "", fmt.Errorf("no buf %s asset pinned for %s", pin.Version, platform)
	}
	cacheDir, err := os.UserCacheDir()
	if err != nil {
		return "", fmt.Errorf("UserCacheDir: %w", err)
	}
	dir := filepath.Join(cacheDir, "easyp", "test", "buf", pin.Version)
	path := filepath.Join(dir, asset.Name)

	err = verify(path, asset.SHA256)
	if err == nil {
		return path, nil
	}
	if !errors.Is(err, os.ErrNotExist) {
		return "", fmt.Errorf("verify: %w", &locatedError{location: path, err: err})
	}
	url := pin.DownloadURL + asset.Name
	if err := download(ctx, url, dir, path, asset.SHA256); err != nil {
		return "", fmt.Errorf("download: %w", &locatedError{location: url, err: err})
	}
	return path, nil
}

// locatedError names the file or URL an operation failed on.
type locatedError struct {
	location string
	err      error
}

// Error implements error.
func (e *locatedError) Error() string {
	return e.location + ": " + e.err.Error()
}

// Unwrap returns the underlying error.
func (e *locatedError) Unwrap() error {
	return e.err
}

func verify(path, want string) error {
	f, err := os.Open(path)
	if err != nil {
		return fmt.Errorf("Open: %w", err)
	}
	defer func() {
		_ = f.Close()
	}()
	h := sha256.New()
	if _, err := io.Copy(h, f); err != nil {
		return fmt.Errorf("Copy: %w", err)
	}
	if got := hex.EncodeToString(h.Sum(nil)); got != want {
		return fmt.Errorf("checksum mismatch: got %s, want %s", got, want)
	}
	return nil
}

// download fetches url into a temporary file, verifies it and renames it to
// path, so concurrent test processes never observe a partial binary.
func download(ctx context.Context, url, dir, path, sha string) error {
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return fmt.Errorf("MkdirAll: %w", err)
	}
	ctx, cancel := context.WithTimeout(ctx, 5*time.Minute)
	defer cancel()
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, url, nil)
	if err != nil {
		return fmt.Errorf("NewRequestWithContext: %w", err)
	}
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		return fmt.Errorf("Do: %w", err)
	}
	defer func() {
		_ = resp.Body.Close()
	}()
	if resp.StatusCode != http.StatusOK {
		return fmt.Errorf("unexpected status %s", resp.Status)
	}

	tmp, err := os.CreateTemp(dir, ".download-*")
	if err != nil {
		return fmt.Errorf("CreateTemp: %w", err)
	}
	defer func() {
		_ = os.Remove(tmp.Name())
	}()
	if _, err := io.Copy(tmp, resp.Body); err != nil {
		_ = tmp.Close()
		return fmt.Errorf("Copy: %w", err)
	}
	if err := tmp.Close(); err != nil {
		return fmt.Errorf("Close: %w", err)
	}
	if err := verify(tmp.Name(), sha); err != nil {
		return fmt.Errorf("verify: %w", err)
	}
	if err := os.Chmod(tmp.Name(), 0o755); err != nil {
		return fmt.Errorf("Chmod: %w", err)
	}
	if err := os.Rename(tmp.Name(), path); err != nil {
		return fmt.Errorf("Rename: %w", err)
	}
	return nil
}

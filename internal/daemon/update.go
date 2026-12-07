package daemon

import (
	"context"
	"crypto/ed25519"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"fmt"
	"io"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"time"

	"github.com/axadrn/moin/internal/build"
)

// A release of moin is a binary, its checksums and their signature. The
// CLI takes no release binary that a release key did not sign: for itself
// with `moin update`, for a server with `moin update --server`, which
// sends it there over SSH.

const (
	maxBinarySize  = 300 << 20
	maxSumsSize    = 64 << 10
	downloadLimit  = 5 * time.Minute
	versionTimeout = 10 * time.Second
)

// getRelease starts the download of a file of a release.
func getRelease(ctx context.Context, url string) (io.ReadCloser, error) {
	request, err := http.NewRequestWithContext(ctx, http.MethodGet, url, nil)
	if err != nil {
		return nil, err
	}
	response, err := http.DefaultClient.Do(request)
	if err != nil {
		return nil, fmt.Errorf("download %s: %w", url, err)
	}
	if response.StatusCode != http.StatusOK {
		response.Body.Close()
		return nil, fmt.Errorf("download %s: %s", url, response.Status)
	}
	return response.Body, nil
}

// downloadRelease returns a small file of a release, at most limit bytes.
func downloadRelease(ctx context.Context, url string, limit int64) ([]byte, error) {
	body, err := getRelease(ctx, url)
	if err != nil {
		return nil, err
	}
	defer body.Close()
	data, err := io.ReadAll(io.LimitReader(body, limit+1))
	if err != nil {
		return nil, fmt.Errorf("download %s: %w", url, err)
	}
	if int64(len(data)) > limit {
		return nil, fmt.Errorf("download %s: larger than %d bytes", url, limit)
	}
	return data, nil
}

// signedByARelease reports whether one of the release keys signed sums.
func signedByARelease(sums, signature []byte) bool {
	for _, encoded := range build.ReleaseKeys {
		key, err := base64.StdEncoding.DecodeString(encoded)
		if err == nil && len(key) == ed25519.PublicKeySize && ed25519.Verify(key, sums, signature) {
			return true
		}
	}
	return false
}

// checksum returns the SHA-256 that sums, the output of sha256sum, lists
// for name.
func checksum(sums []byte, name string) (string, error) {
	for line := range strings.Lines(string(sums)) {
		sum, file, ok := strings.Cut(strings.TrimSpace(line), "  ")
		if ok && file == name && len(sum) == sha256.Size*2 {
			return strings.ToLower(sum), nil
		}
	}
	return "", fmt.Errorf("the release has no %s", name)
}

// FetchRelease downloads the moin binary of a release for goos and goarch
// and checks it the way every update does: a release key signed the
// checksums, and the binary matches them. It never returns a binary that
// fails a check.
func FetchRelease(ctx context.Context, version, goos, goarch string) ([]byte, error) {
	if !build.IsRelease(version) {
		return nil, fmt.Errorf("%q is not a release, like v1.2.3", version)
	}
	ctx, cancel := context.WithTimeout(ctx, downloadLimit)
	defer cancel()
	base := build.Releases + "/download/" + version + "/"
	sums, err := downloadRelease(ctx, base+"SHA256SUMS", maxSumsSize)
	if err != nil {
		return nil, err
	}
	signature, err := downloadRelease(ctx, base+"SHA256SUMS.sig", ed25519.SignatureSize)
	if err != nil {
		return nil, err
	}
	if !signedByARelease(sums, signature) {
		return nil, fmt.Errorf("the checksums of %s carry no valid release signature", version)
	}
	asset := build.Name + "-" + goos + "-" + goarch
	want, err := checksum(sums, asset)
	if err != nil {
		return nil, err
	}
	body, err := downloadRelease(ctx, base+asset, maxBinarySize)
	if err != nil {
		return nil, err
	}
	sum := sha256.Sum256(body)
	if got := hex.EncodeToString(sum[:]); got != want {
		return nil, fmt.Errorf("the download of %s does not match its signed SHA-256", asset)
	}
	return body, nil
}

// InstallRelease puts the signed release version in place of the binary
// at path, after it ran as that version. One rename, so nothing changes
// when a step fails.
func InstallRelease(ctx context.Context, version, path string) error {
	body, err := FetchRelease(ctx, version, runtime.GOOS, runtime.GOARCH)
	if err != nil {
		return err
	}
	return installBinary(ctx, body, version, path)
}

// installBinary writes body next to path, checks that it runs and says it
// is version, then moves it over path.
func installBinary(ctx context.Context, body []byte, version, path string) error {
	file, err := os.CreateTemp(filepath.Dir(path), "."+build.Name+"-update-*")
	if err != nil {
		return err
	}
	temp := file.Name()
	defer os.Remove(temp)
	_, err = file.Write(body)
	if err == nil {
		// On disk before the rename, so a power cut never leaves an empty binary.
		err = file.Sync()
	}
	if closeErr := file.Close(); err == nil {
		err = closeErr
	}
	if err == nil {
		err = os.Chmod(temp, 0o755)
	}
	if err != nil {
		return err
	}
	if err := checkVersion(ctx, temp, version); err != nil {
		return err
	}
	return os.Rename(temp, path)
}

// checkVersion runs the binary at path and checks the first line it
// prints, like "moin v1.2.3".
func checkVersion(ctx context.Context, path, version string) error {
	ctx, cancel := context.WithTimeout(ctx, versionTimeout)
	defer cancel()
	output, err := exec.CommandContext(ctx, path, "version").Output()
	if err != nil {
		return fmt.Errorf("the new binary does not run here: %w", err)
	}
	got, _, _ := strings.Cut(strings.TrimSpace(string(output)), "\n")
	if got != build.Name+" "+version {
		return fmt.Errorf("the new binary says %q, not %s %s", got, build.Name, version)
	}
	return nil
}

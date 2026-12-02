package build

import (
	"context"
	"errors"
	"net/http"
	"strings"
)

// Releases is where the releases live on GitHub: …/latest redirects to
// the newest, …/download/<version>/ holds its binaries, checksums and
// their signature.
var Releases = "https://github.com/axadrn/" + Name + "/releases"

// ReleaseKeys are the public Ed25519 keys whose signature a release must
// carry, base64: the key that signs every release and a spare kept
// offline. A server checks `moin update` with them, cli.sh on the site
// what it installs, cloud/deploy/update.sh what moin.run runs. The Deploy workflow checks that it signs with the
// first.
var ReleaseKeys = []string{
	"dkwXdu3Ecl8Rs4tfXxIrvipOfRa5R61tfWEdKISw3LA=", // RELEASE_SIGNING_KEY
	"K2CVHFrtBYK1IT7s++2/R/LZNxO6+jGPc68EZiUDKhQ=", // RELEASE_SIGNING_KEY_SPARE, offline
}

// AskLatest asks GitHub for the newest release: it reads where GitHub
// redirects the latest release page to, like …/releases/tag/v1.2.3. It
// sends nothing else.
func AskLatest(ctx context.Context) (string, error) {
	request, err := http.NewRequestWithContext(ctx, http.MethodHead, Releases+"/latest", nil)
	if err != nil {
		return "", err
	}
	client := http.Client{CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}
	response, err := client.Do(request)
	if err != nil {
		return "", err
	}
	response.Body.Close()
	_, latest, ok := strings.Cut(response.Header.Get("Location"), "/releases/tag/")
	if !ok || !IsRelease(latest) {
		return "", errors.New("GitHub named no release")
	}
	return latest, nil
}

package build

import (
	"context"
	"errors"
	"net/http"
	"strings"
)

var Releases = "https://github.com/axadrn/" + Name + "/releases"

const (
	releaseSigningKey = "dkwXdu3Ecl8Rs4tfXxIrvipOfRa5R61tfWEdKISw3LA="
	spareReleaseKey   = "K2CVHFrtBYK1IT7s++2/R/LZNxO6+jGPc68EZiUDKhQ="
)

var ReleaseKeys = []string{releaseSigningKey, spareReleaseKey}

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
		return "", errors.New("Could not find the newest version on GitHub. Try again later")
	}
	return latest, nil
}

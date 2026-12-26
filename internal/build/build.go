package build

import (
	"net/url"
	"os"
	"strings"
)

const Name = "moin"

var Version = "dev"

func Env(key string) string {
	return strings.ToUpper(Name) + "_" + key
}

func Getenv(key string) string {
	return os.Getenv(Env(key))
}

const defaultCloudURL = "https://cloud." + Name + ".run"

func CloudURL() string {
	if !IsRelease(Version) {
		if address := Getenv("CLOUD_URL"); address != "" {
			return strings.TrimRight(address, "/")
		}
	}
	return defaultCloudURL
}

func StatusHost(base string) string {
	parsed, err := url.Parse(strings.TrimSpace(base))
	if err != nil {
		return ""
	}
	host := strings.ToLower(parsed.Hostname())
	rest, ok := strings.CutPrefix(host, "cloud.")
	if !ok || rest == "" {
		return ""
	}
	return "status." + rest
}

func StatusPageURL(base, slug string) string {
	escaped := url.PathEscape(slug)
	if host := StatusHost(base); host != "" {
		return "https://" + host + "/" + escaped
	}
	return strings.TrimRight(strings.TrimSpace(base), "/") + "/s/" + escaped
}

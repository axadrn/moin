package build

import (
	"os"
	"strings"
)

const Name = "moin"

var Version = "dev"

func Getenv(key string) string {
	return os.Getenv(strings.ToUpper(Name) + "_" + key)
}

const defaultCloudURL = "https://" + Name + ".run"

func CloudURL() string {
	if address := Getenv("CLOUD_URL"); address != "" {
		return strings.TrimRight(address, "/")
	}
	return defaultCloudURL
}

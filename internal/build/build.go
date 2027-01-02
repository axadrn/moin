package build

import (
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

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

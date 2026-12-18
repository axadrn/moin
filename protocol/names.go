package protocol

import (
	"fmt"
	"math/rand/v2"
	"regexp"
	"time"
)

var appName = regexp.MustCompile(`^[a-z0-9][a-z0-9-]{0,62}$`)

func ValidAppName(name string) bool { return appName.MatchString(name) }

const CopyIDLayout = "20060102T150405Z"

var copyID = regexp.MustCompile(`^\d{8}T\d{6}Z(-\d{6})?$`)

func NewCopyID(at time.Time) string {
	return at.UTC().Format(CopyIDLayout) + "-" + fmt.Sprintf("%06d", 1+rand.IntN(999999))
}

func CopyTime(id string) (time.Time, bool) {
	if !copyID.MatchString(id) {
		return time.Time{}, false
	}
	at, err := time.Parse(CopyIDLayout, id[:len(CopyIDLayout)])
	return at, err == nil
}

func ValidCopyID(id string) bool {
	_, ok := CopyTime(id)
	return ok
}

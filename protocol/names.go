package protocol

import (
	"fmt"
	"math/rand/v2"
	"regexp"
	"time"
)

var appName = regexp.MustCompile(`^[a-z0-9][a-z0-9-]{0,62}$`)

func ValidAppName(name string) bool { return appName.MatchString(name) }

const BackupIDLayout = "20060102T150405Z"

var backupID = regexp.MustCompile(`^\d{8}T\d{6}Z-\d{6}$`)

func NewBackupID(at time.Time) string {
	return at.UTC().Format(BackupIDLayout) + "-" + fmt.Sprintf("%06d", 1+rand.IntN(999999))
}

func BackupTime(id string) (time.Time, bool) {
	if !backupID.MatchString(id) {
		return time.Time{}, false
	}
	at, err := time.Parse(BackupIDLayout, id[:len(BackupIDLayout)])
	return at, err == nil
}

func ValidBackupID(id string) bool {
	_, ok := BackupTime(id)
	return ok
}

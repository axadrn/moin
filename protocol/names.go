package protocol

import (
	"fmt"
	"math/rand/v2"
	"net"
	"regexp"
	"strings"
	"time"
)

var validName = regexp.MustCompile(`^[a-z0-9]([a-z0-9-]{0,61}[a-z0-9])?$`)

var validTLD = regexp.MustCompile(`^([a-z]{2,63}|xn--[a-z0-9-]{2,59})$`)

func ValidName(name string) bool { return validName.MatchString(name) }

func ValidDomain(d string) bool {
	if len(d) == 0 || len(d) > 253 || net.ParseIP(d) != nil {
		return false
	}
	labels := strings.Split(d, ".")
	if len(labels) < 2 {
		return false
	}
	for _, label := range labels {
		if !ValidName(label) {
			return false
		}
	}
	return validTLD.MatchString(labels[len(labels)-1])
}

func CheckName(name string) error {
	if !ValidName(name) {
		return fmt.Errorf("%q is not a valid name: lowercase letters, digits and dashes, 1 to 63 characters, starting and ending with a letter or digit", name)
	}
	return nil
}

var servicePattern = regexp.MustCompile(`^[a-zA-Z0-9][a-zA-Z0-9_.-]*$`)

func ValidService(name string) bool { return len(name) <= 63 && servicePattern.MatchString(name) }

const backupIDLayout = "20060102T150405Z"

var backupID = regexp.MustCompile(`^\d{8}T\d{6}Z-\d{6}$`)

func NewBackupID(at time.Time) string {
	return fmt.Sprintf("%s-%06d", at.UTC().Format(backupIDLayout), 1+rand.IntN(999999))
}

func BackupTime(id string) (time.Time, bool) {
	if !backupID.MatchString(id) {
		return time.Time{}, false
	}
	at, err := time.Parse(backupIDLayout, id[:len(backupIDLayout)])
	return at, err == nil
}

func ValidBackupID(id string) bool {
	_, ok := BackupTime(id)
	return ok
}

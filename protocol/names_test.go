package protocol

import (
	"strings"
	"testing"
)

func TestValidName(t *testing.T) {
	for name, ok := range map[string]bool{
		"a":                     true,
		"0":                     true,
		"ab":                    true,
		"web-1":                 true,
		"my-app-2":              true,
		strings.Repeat("a", 63): true,
		"":                      false,
		"-":                     false,
		"-a":                    false,
		"a-":                    false,
		"my-app-":               false,
		"Web-1":                 false,
		"my.server":             false,
		"my_server":             false,
		"anna@laptop":           false,
		"a b":                   false,
		"../x":                  false,
		"a\n":                   false,
		strings.Repeat("a", 64): false,
	} {
		if got := ValidName(name); got != ok {
			t.Errorf("ValidName(%q) = %t, want %t", name, got, ok)
		}
		if err := CheckName(name); (err == nil) != ok {
			t.Errorf("CheckName(%q) = %v, want ok=%t", name, err, ok)
		}
	}
}

func TestValidBackupID(t *testing.T) {
	for id, ok := range map[string]bool{
		"20261031T140200Z-123456": true,
		"20261031T140200Z":        false,
		"20261031T140200Z-":       false,
		"20261031T140200Z-manual": false,
		"20261331T140200Z":        false,
		"20261031T140200Z/../x":   false,
		"../20261031T140200Z":     false,
		"20261031T140200Z" + "\n": false,
		"2026-10-31":              false,
		"":                        false,
	} {
		if got := ValidBackupID(id); got != ok {
			t.Errorf("ValidBackupID(%q) = %t, want %t", id, got, ok)
		}
	}
}

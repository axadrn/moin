package protocol

import "testing"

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

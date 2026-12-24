package catalog

import (
	"encoding/hex"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestNewSecret(t *testing.T) {
	if got := NewSecret("APP_SECRET"); len(got) != 43 {
		t.Errorf("APP_SECRET = %d chars", len(got))
	}
	for name, size := range map[string]int{"SECRET_KEY_HEX": 64, "ENCRYPTION_KEY_HEX16": 32} {
		got := NewSecret(name)
		if _, err := hex.DecodeString(got); err != nil || len(got) != size {
			t.Errorf("%s = %q (%d chars), want %d hex digits", name, got, len(got), size)
		}
	}
	if NewSecret("A_HEX") == NewSecret("A_HEX") {
		t.Error("two secrets are the same")
	}
}

func TestEveryAppHasMonochromeSVG(t *testing.T) {
	entries, err := os.ReadDir(".")
	if err != nil {
		t.Fatal(err)
	}
	count := 0
	for _, entry := range entries {
		if !entry.IsDir() {
			continue
		}
		count++
		name := entry.Name()
		if _, err := os.Stat(filepath.Join(name, "logo.png")); err == nil {
			t.Errorf("%s: unexpected logo.png", name)
		}
		data, err := os.ReadFile(filepath.Join(name, "logo.svg"))
		if err != nil {
			t.Errorf("%s: missing logo.svg: %v", name, err)
			continue
		}
		svg := strings.TrimSpace(string(data))
		if !strings.HasPrefix(svg, "<svg") {
			t.Errorf("%s: logo.svg does not start with <svg", name)
		}
		if !strings.Contains(svg, "viewBox=") {
			t.Errorf("%s: logo.svg missing viewBox=", name)
		}
		lower := strings.ToLower(svg)
		if strings.Contains(lower, "<image") {
			t.Errorf("%s: logo.svg contains <image", name)
		}
		if strings.Contains(lower, "data:image") {
			t.Errorf("%s: logo.svg contains data:image", name)
		}
		if strings.Contains(lower, "<lineargradient") {
			t.Errorf("%s: logo.svg contains <linearGradient", name)
		}
	}
	if count == 0 {
		t.Fatal("no catalog apps found")
	}
}

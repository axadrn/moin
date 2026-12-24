package docsurl

import (
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
	"unicode"
)

func TestSectionsMatchDocsFilesAndHeadings(t *testing.T) {
	all := Sections()
	if len(all) == 0 {
		t.Fatal("Sections returned empty map")
	}
	for key, target := range all {
		if !strings.HasPrefix(target, "/docs") {
			t.Errorf("section %q -> %q does not start with /docs", key, target)
			continue
		}
		docPath, anchor, hasAnchor := strings.Cut(target, "#")
		slug := "getting-started"
		if docPath != "/docs" {
			slug = strings.TrimPrefix(docPath, "/docs/")
		}
		file := filepath.Join("..", "..", "site", "content", "docs", filepath.FromSlash(slug)+".md")
		data, err := os.ReadFile(file)
		if err != nil {
			t.Errorf("section %q -> %q: missing doc file %s: %v", key, target, file, err)
			continue
		}
		if hasAnchor {
			headings := headingSlugs(string(data))
			if !headings[anchor] {
				t.Errorf("section %q -> %q: anchor #%s not found in %s", key, target, anchor, file)
			}
		}
	}
}

func TestPathAndURL(t *testing.T) {
	if got := Path("env"); got != "/docs/deploy#env-vars" {
		t.Errorf("Path(env) = %q, want /docs/deploy#env-vars", got)
	}
	if got := Path("unknown-section"); got != "/docs" {
		t.Errorf("Path(unknown-section) = %q, want /docs", got)
	}
	if got := URL("backups"); got != Site+"/docs/backups" {
		t.Errorf("URL(backups) = %q, want %s/docs/backups", got, Site)
	}
	if got := URL("unknown-section"); got != Site+"/docs" {
		t.Errorf("URL(unknown-section) = %q, want %s/docs", got, Site)
	}
}

func TestSectionsReturnsCopy(t *testing.T) {
	copyMap := Sections()
	copyMap["env"] = "/mutated"
	copyMap["injected"] = "/injected"
	if got := Path("env"); got != "/docs/deploy#env-vars" {
		t.Errorf("mutating Sections() affected Path(env): got %q", got)
	}
	if got := Path("injected"); got != "/docs" {
		t.Errorf("mutating Sections() affected Path(injected): got %q", got)
	}
}

func headingSlugs(markdown string) map[string]bool {
	slugs := make(map[string]bool)
	counts := make(map[string]int)
	inCode := false
	for line := range strings.Lines(markdown) {
		trimmed := strings.TrimSpace(line)
		if strings.HasPrefix(trimmed, "```") {
			inCode = !inCode
			continue
		}
		if inCode || !strings.HasPrefix(trimmed, "#") {
			continue
		}
		hashes := 0
		for hashes < len(trimmed) && trimmed[hashes] == '#' {
			hashes++
		}
		if hashes == 0 || hashes >= len(trimmed) || trimmed[hashes] != ' ' {
			continue
		}
		text := strings.TrimSpace(trimmed[hashes:])
		slug := slugifyHeading(text)
		if slug == "" {
			continue
		}
		if n := counts[slug]; n > 0 {
			slugs[slug+"-"+strconv.Itoa(n)] = true
		} else {
			slugs[slug] = true
		}
		counts[slug]++
	}
	return slugs
}

func slugifyHeading(text string) string {
	var b strings.Builder
	for _, r := range strings.ToLower(text) {
		switch {
		case unicode.IsLetter(r) || unicode.IsDigit(r) || r == '-' || r == '_':
			b.WriteRune(r)
		case r == ' ':
			b.WriteByte('-')
		}
	}
	return b.String()
}

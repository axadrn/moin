package service

import (
	"regexp"
	"strings"
	"testing"
)

func TestMarkdownCodeBlockIDsUniqueAcrossParts(t *testing.T) {
	parts, err := NewParser().ParseParts([][]byte{
		[]byte("## Code\n\n```sh\necho one\n```\n"),
		[]byte("```sh\necho two\n```\n"),
	})
	if err != nil {
		t.Fatalf("ParseParts: %v", err)
	}
	combined := string(parts[0]) + "\n" + string(parts[1])
	re := regexp.MustCompile(`data-copy-target="#([^"]+)"`)
	matches := re.FindAllStringSubmatch(combined, -1)
	if len(matches) != 2 {
		t.Fatalf("found %d copy targets, want 2:\n%s", len(matches), combined)
	}
	seen := make(map[string]bool, len(matches))
	for _, m := range matches {
		id := m[1]
		if seen[id] {
			t.Errorf("duplicate copy target id %q", id)
		}
		seen[id] = true
		if !strings.Contains(combined, `<pre id="`+id+`"`) {
			t.Errorf("missing <pre id=%q> for copy target", id)
		}
	}
	if seen["code"] {
		t.Errorf("code block id collided with heading id \"code\"")
	}
	if strings.Count(combined, `<button type="button" class="moin-copy"`) != 2 {
		t.Errorf("expected 2 copy buttons with type=\"button\":\n%s", combined)
	}
}

func TestMarkdownTableUsesTableWrap(t *testing.T) {
	src := []byte("| Command | What it does |\n| --- | --- |\n| `moin app` | Lists apps |\n")
	html, _, err := NewParser().ParseWithFrontmatter(src)
	if err != nil {
		t.Fatalf("ParseWithFrontmatter: %v", err)
	}
	got := string(html)
	if !strings.Contains(got, `<div class="moin-table-wrap"><table class="moin-table">`) {
		t.Errorf("markdown table missing moin-table-wrap/moin-table:\n%s", got)
	}
	if !strings.Contains(got, `</table></div>`) {
		t.Errorf("markdown table missing closing </table></div>:\n%s", got)
	}
	if strings.Contains(got, "moin-scroll") {
		t.Errorf("markdown table must not emit legacy moin-scroll:\n%s", got)
	}
}

func TestMarkdownTableStampsDataLabels(t *testing.T) {
	src := []byte("| `moin command` | What & why | Who builds |\n| --- | --- | --- |\n| `moin app deploy` | Sends commit | Server |\n| `moin app rollback` | Rolls back | Server |\n")
	html, _, err := NewParser().ParseWithFrontmatter(src)
	if err != nil {
		t.Fatalf("ParseWithFrontmatter: %v", err)
	}
	got := string(html)
	for _, want := range []string{
		`<td data-label="moin command"><code>moin app deploy</code></td>`,
		`<td data-label="What &amp; why">Sends commit</td>`,
		`<td data-label="Who builds">Server</td>`,
		`<td data-label="moin command"><code>moin app rollback</code></td>`,
		`<td data-label="What &amp; why">Rolls back</td>`,
		`<td data-label="Who builds">Server</td>`,
	} {
		if !strings.Contains(got, want) {
			t.Errorf("markdown table missing %s:\n%s", want, got)
		}
	}
	if strings.Contains(got, `<th data-label=`) {
		t.Errorf("markdown table header cells must not receive data-label:\n%s", got)
	}
}

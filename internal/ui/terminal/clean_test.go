package terminal

import (
	"strings"
	"testing"

	"charm.land/lipgloss/v2"
	"github.com/charmbracelet/x/ansi"
)

func TestSanitizeAndAppLogStripControlSequences(t *testing.T) {
	cases := []struct {
		name string
		in   string
		want string
	}{
		{"csi_color_and_clear", "\x1b[31mred\x1b[0m\x1b[2J", "red"},
		{"osc52_bel", "\x1b]52;c;cHduZWQ=\x07safe", "safe"},
		{"osc52_st", "\x1b]52;c;cHduZWQ=\x1b\\safe", "safe"},
		{"osc52_unterminated", "hello\x1b]52;c;cHduZWQ=", "hello"},
		{"dcs", "\x1bP1$r0m\x1b\\safe", "safe"},
		{"esc_reset", "\x1bcsafe", "safe"},
		{"raw_c0_and_del", "\x00\x07\x08\r\n\x7fsafe", "safe"},
		{"raw_c1_csi", "\x9b2Jsafe", "safe"},
		{"utf8_c1_osc", "\u009d52;c;YWJj\u009csafe", "safe"},
		{"tabs_to_spaces", "a\tb", "a    b"},
		{"utf8_printable", "✓ deploy …", "✓ deploy …"},
	}
	for _, tc := range cases {
		if got := Sanitize(tc.in); got != tc.want {
			t.Errorf("%s: Sanitize(%q) = %q, want %q", tc.name, tc.in, got, tc.want)
		}
	}

	raw := "web | 2026-12-26T10:00:00Z \x1b]52;c;cHduZWQ=\x07\x1b[31mboom\x1b[0m\x07\x1bc"
	got := AppLog(raw)
	for _, forbidden := range []string{"\x1b]", "\x07", "cHduZWQ=", "\x1bc", "\x1b[31m"} {
		if strings.Contains(got, forbidden) {
			t.Errorf("AppLog kept forbidden sequence %q in %q", forbidden, got)
		}
	}
	if stripped := ansi.Strip(got); !strings.HasSuffix(stripped, "  boom") {
		t.Errorf("AppLog stripped = %q, want suffix %q", stripped, "  boom")
	}
}

func TestFitMeasuresTabsAndStripsUnsafeEscapes(t *testing.T) {
	got := Fit("a\tbcdef", 6)
	if strings.Contains(got, "\t") {
		t.Fatalf("Fit left raw tab in %q", got)
	}
	if w := lipgloss.Width(got); w != 6 {
		t.Fatalf("Fit(%q, 6) width = %d, want 6 (%q)", "a\tbcdef", w, got)
	}
	if got != "a    …" {
		t.Fatalf("Fit(%q, 6) = %q, want %q", "a\tbcdef", got, "a    …")
	}

	if got := Fit("a\tb", 10); got != "a    b" {
		t.Fatalf("Fit(%q, 10) = %q, want %q", "a\tb", got, "a    b")
	}
	if got := Fit("\x1b]52;c;YWJj\x07hello", 10); got != "hello" {
		t.Fatalf("Fit with OSC 52 = %q, want %q", got, "hello")
	}

	styled := Done("live")
	fitted := Fit(styled, 20)
	if !strings.Contains(fitted, "\x1b[") {
		t.Fatalf("Fit stripped SGR styling from %q", fitted)
	}
	if ansi.Strip(fitted) != ansi.Strip(styled) {
		t.Fatalf("Fit styled text = %q, want %q", ansi.Strip(fitted), ansi.Strip(styled))
	}
}

func TestTableStripsUnsafeEscapesWhilePreservingSGR(t *testing.T) {
	header := []string{"NAME\x1b]52;c;YWJj\x07", "STATE"}
	rows := [][]string{
		{"\x1b[2Jshop\x07\tb", Done("live")},
		{"\x1bP+q544e\x1b\\api\x00\x1b[>4;2m", Failed("crashed")},
	}
	out := Table(header, rows, 0)
	for _, forbidden := range []string{"\x1b]", "YWJj", "\x1b[2J", "\x07", "\t", "\x1bP", "\x00", "\x1b[>4;2m"} {
		if strings.Contains(out, forbidden) {
			t.Errorf("Table kept forbidden sequence %q in %q", forbidden, out)
		}
	}
	if !strings.Contains(out, "shop    b") || !strings.Contains(out, "api") {
		t.Errorf("Table missing expected cell content: %q", out)
	}
	if !strings.Contains(out, "\x1b[") {
		t.Errorf("Table stripped valid SGR styling: %q", out)
	}
}

func TestFitPreservesSafeHyperlinksAndStripsUnsafeOSC(t *testing.T) {
	link := lipgloss.NewStyle().Hyperlink("https://moin.run").Render("docs")
	got := Fit(link, 20)
	if got != link {
		t.Fatalf("Fit stripped safe hyperlink: got %q, want %q", got, link)
	}
	if ansi.Strip(got) != "docs" {
		t.Fatalf("Fit hyperlink stripped text = %q, want %q", ansi.Strip(got), "docs")
	}

	stLink := "\x1b]8;;https://moin.run/docs\x1b\\docs\x1b]8;;\x1b\\"
	if got := Fit(stLink, 20); got != stLink {
		t.Fatalf("Fit ST hyperlink = %q, want %q", got, stLink)
	}

	httpLink := "\x1b]8;;http://localhost:8080/ok\x07local\x1b]8;;\x07"
	if got := Fit(httpLink, 20); got != httpLink {
		t.Fatalf("Fit http hyperlink = %q, want %q", got, httpLink)
	}

	unclosed := "\x1b]8;;https://moin.run\x1b\\docs"
	if got := Fit(unclosed, 20); got != unclosed+"\x1b]8;;\x1b\\" {
		t.Fatalf("Fit unclosed hyperlink = %q, want auto-closed", got)
	}

	longLink := lipgloss.NewStyle().Hyperlink("https://moin.run").Render("documentation")
	if got := Fit(longLink, 6); lipgloss.Width(got) != 6 || ansi.Strip(got) != "docum…" {
		t.Fatalf("Fit truncated hyperlink = %q (width %d, stripped %q)", got, lipgloss.Width(got), ansi.Strip(got))
	}

	unsafe := []struct {
		name string
		in   string
		want string
	}{
		{"javascript_osc8", "\x1b]8;;javascript:alert(1)\x07click\x1b]8;;\x07", "click"},
		{"file_osc8", "\x1b]8;;file:///etc/passwd\x1b\\secret\x1b]8;;\x1b\\", "secret"},
		{"space_in_url", "\x1b]8;;https://moin.run/a b\x07bad\x1b]8;;\x07", "bad"},
		{"quote_in_url", "\x1b]8;;https://moin.run/\"q\"\x07bad\x1b]8;;\x07", "bad"},
		{"osc52", "\x1b]52;c;YWJj\x07hello", "hello"},
	}
	for _, tc := range unsafe {
		if got := Fit(tc.in, 20); got != tc.want {
			t.Errorf("%s: Fit(%q, 20) = %q, want %q", tc.name, tc.in, got, tc.want)
		}
	}

	if got := Sanitize(link); got != "docs" {
		t.Fatalf("Sanitize kept OSC 8 hyperlink: %q", got)
	}
	if got := AppLog("web | 2026-12-26T10:00:00Z " + link); strings.Contains(got, "\x1b]") {
		t.Fatalf("AppLog kept OSC 8 hyperlink: %q", got)
	}
}

func TestSanitizeIgnoresUTF80x9CContinuationInOSC(t *testing.T) {
	cases := []struct {
		name string
		in   string
		want string
	}{
		{"checkmark_in_osc", "\x1b]0;✓ built\x07ok", "ok"},
		{"umlaut_in_osc", "\x1b]0;Ü title\x1b\\ok", "ok"},
		{"quote_in_osc", "\x1b]0;“quoted”\x07ok", "ok"},
		{"truncated_0x9c_in_osc", "\x1b]0;\xe2\x9cbuilt\x07ok", "ok"},
		{"real_utf8_st", "\u009d0;✓ built\u009cok", "ok"},
	}
	for _, tc := range cases {
		if got := Sanitize(tc.in); got != tc.want {
			t.Errorf("%s: Sanitize(%q) = %q, want %q", tc.name, tc.in, got, tc.want)
		}
	}
}

package dotenv

import (
	"maps"
	"strings"
	"testing"
)

func TestValidKey(t *testing.T) {
	for _, good := range []string{"A", "_", "_1", "DATABASE_URL", "a1_B2"} {
		if !ValidKey(good) {
			t.Errorf("ValidKey(%q) = false, want true", good)
		}
	}
	for _, bad := range []string{"", "1ABC", "A-B", "A.B", "A=B", "A B", "Ä"} {
		if ValidKey(bad) {
			t.Errorf("ValidKey(%q) = true, want false", bad)
		}
	}
}

func TestFormatRoundTrip(t *testing.T) {
	env := map[string]string{"A": "plain", "B": "it's \"$5\"\nnow\r\\end", "C": "", "D": "${HOME}"}
	text := Format(env)
	if !strings.HasPrefix(text, "A=\"plain\"\nB=") {
		t.Errorf("Format = %q", text)
	}
	back, err := Parse(text)
	if err != nil || !maps.Equal(back, env) {
		t.Errorf("Parse(Format) = %q, %v; want %q", back, err, env)
	}
}

func TestParseErrorsNameOnlyTheLine(t *testing.T) {
	for _, text := range []string{"hunter2-secret", "OK=1\nhunter2-secret", "A='hunter2-secret", "A=\"hunter2-secret", "A=hunter2-secret\nA=hunter2-secret", "https://ada:hunter2@example.com/?a=b"} {
		_, err := Parse(text)
		if err == nil || strings.Contains(err.Error(), "hunter2") || !strings.HasPrefix(err.Error(), "line ") {
			t.Errorf("Parse(%q) = %v", text, err)
		}
	}
}

func TestParseRejectsTrailingAfterQuote(t *testing.T) {
	for _, text := range []string{
		`A="x"tail`,
		`A='it''s'`,
		`A="hunter2"tail`,
		`A='hunter2''s'`,
		`A="x" "y"`,
		`A='x' y`,
	} {
		_, err := Parse(text)
		if err == nil {
			t.Errorf("Parse(%q) succeeded, want error", text)
			continue
		}
		if !strings.HasPrefix(err.Error(), "line 1 ") {
			t.Errorf("Parse(%q) = %v, want line 1 error", text, err)
		}
		if strings.Contains(err.Error(), "hunter2") || strings.Contains(err.Error(), "tail") {
			t.Errorf("Parse(%q) error leaked input: %v", text, err)
		}
	}

	allowed := "A=\"x\" # ok\nB='y'\t# ok\nC=\"z\"   \t \nD=\"a # inside\" # outside\nE='b # inside' # outside\n"
	got, err := Parse(allowed)
	want := map[string]string{
		"A": "x",
		"B": "y",
		"C": "z",
		"D": "a # inside",
		"E": "b # inside",
	}
	if err != nil || !maps.Equal(got, want) {
		t.Errorf("Parse(allowed) = %q, %v; want %q", got, err, want)
	}
}

func TestParsePreservesUnknownBackslashes(t *testing.T) {
	text := strings.Join([]string{
		`WIN="C:\dir"`,
		`REGEX="\d+\w+\s*"`,
		`KNOWN="a\nb\rc\td\"e\\f\$g"`,
		`LIT_ESC="\\n"`,
		`END_SLASH="end\\"`,
		`SINGLE='C:\dir\n\t\"\\'`,
	}, "\n")
	got, err := Parse(text)
	want := map[string]string{
		"WIN":       `C:\dir`,
		"REGEX":     `\d+\w+\s*`,
		"KNOWN":     "a\nb\rc\td\"e\\f$g",
		"LIT_ESC":   `\n`,
		"END_SLASH": `end\`,
		"SINGLE":    `C:\dir\n\t\"\\`,
	}
	if err != nil || !maps.Equal(got, want) {
		t.Errorf("Parse = %q, %v; want %q", got, err, want)
	}
}

func TestParseHandlesInlineCommentsAndTabs(t *testing.T) {
	text := strings.Join([]string{
		"EMPTY_SPACE= # fill me in",
		"EMPTY_TIGHT=# fill me in",
		"EMPTY_TAB=\t# fill me in",
		"SPACE_COMMENT=val # note",
		"TAB_COMMENT=val\t# note",
		"MIXED_COMMENT=val \t # note",
		"KEEP_HASH=a#b",
		"COLOR=#fff",
		"PASSWORD=#abc123",
		"HASH_THEN_SPACE=a#b # note",
		"HASH_THEN_TAB=a#b\t# note",
		"export\tEXPORTED=ok\t# note",
	}, "\n")
	got, err := Parse(text)
	want := map[string]string{
		"EMPTY_SPACE":     "",
		"EMPTY_TIGHT":     "",
		"EMPTY_TAB":       "",
		"SPACE_COMMENT":   "val",
		"TAB_COMMENT":     "val",
		"MIXED_COMMENT":   "val",
		"KEEP_HASH":       "a#b",
		"COLOR":           "#fff",
		"PASSWORD":        "#abc123",
		"HASH_THEN_SPACE": "a#b",
		"HASH_THEN_TAB":   "a#b",
		"EXPORTED":        "ok",
	}
	if err != nil || !maps.Equal(got, want) {
		t.Errorf("Parse = %q, %v; want %q", got, err, want)
	}
}

func TestParseHandlesBOMCRLFLoneCRAndRejectsNUL(t *testing.T) {
	got, err := Parse("\uFEFFA=1\r\nB=2\rC=3\r\n")
	want := map[string]string{"A": "1", "B": "2", "C": "3"}
	if err != nil || !maps.Equal(got, want) {
		t.Errorf("Parse(BOM/CRLF/CR) = %q, %v; want %q", got, err, want)
	}

	for _, tc := range []struct {
		text     string
		wantLine string
	}{
		{text: "A=hunter2\x00secret", wantLine: "line 1 "},
		{text: "A=1\nB=hunter2\x00secret", wantLine: "line 2 "},
		{text: "A=1\rB=2\rC=hunter2\x00secret", wantLine: "line 3 "},
		{text: "\uFEFFA=1\r\n# hunter2\x00", wantLine: "line 2 "},
	} {
		_, err := Parse(tc.text)
		if err == nil {
			t.Errorf("Parse(%q) succeeded, want NUL error", tc.text)
			continue
		}
		if !strings.HasPrefix(err.Error(), tc.wantLine) {
			t.Errorf("Parse(%q) = %v, want prefix %q", tc.text, err, tc.wantLine)
		}
		if strings.Contains(err.Error(), "hunter2") {
			t.Errorf("Parse(%q) error leaked secret: %v", tc.text, err)
		}
	}
}

func TestParseMultilineQuotedValues(t *testing.T) {
	pem := "-----BEGIN PRIVATE KEY-----\nMIIEvQIBADANBgkqhkiG9w0BAQEF\n-----END PRIVATE KEY-----"
	text := "DOUBLE=\"" + pem + "\" # pem comment\nSINGLE='" + pem + "'\nNEXT=ok\n"
	got, err := Parse(text)
	want := map[string]string{
		"DOUBLE": pem,
		"SINGLE": pem,
		"NEXT":   "ok",
	}
	if err != nil || !maps.Equal(got, want) {
		t.Errorf("Parse(multiline) = %q, %v; want %q", got, err, want)
	}

	afterMultilineErr := "PEM=\"line1\nline2\nline3\"\nnot-a-valid-line"
	if _, err := Parse(afterMultilineErr); err == nil || !strings.HasPrefix(err.Error(), "line 4 ") {
		t.Errorf("Parse(error after multiline) = %v, want line 4 error", err)
	}

	for _, tc := range []struct {
		text     string
		wantLine string
	}{
		{text: "OK=1\nPEM=\"-----BEGIN KEY-----\nhunter2-secret\n-----END KEY-----", wantLine: "line 2:"},
		{text: "OK=1\nPEM='-----BEGIN KEY-----\nhunter2-secret\n-----END KEY-----", wantLine: "line 2:"},
		{text: "OK=1\nPEM=\"line1\nhunter2\"tail", wantLine: "line 3 "},
	} {
		_, err := Parse(tc.text)
		if err == nil {
			t.Errorf("Parse(%q) succeeded, want error", tc.text)
			continue
		}
		if !strings.HasPrefix(err.Error(), tc.wantLine) {
			t.Errorf("Parse(%q) = %v, want prefix %q", tc.text, err, tc.wantLine)
		}
		if strings.Contains(err.Error(), "hunter2") {
			t.Errorf("Parse(%q) error leaked secret: %v", tc.text, err)
		}
	}
}

func FuzzParseNeverPanicsOrLeaksSecrets(f *testing.F) {
	seeds := []string{
		"",
		"\uFEFFA=1\r\nB=2\rC=3",
		`A="x"tail`,
		`A='it''s'`,
		`A="C:\dir\n\t\"\\\$\d+"`,
		"KEY= # fill me in\nOTHER=val\t# note\nKEEP=a#b",
		"PEM=\"-----BEGIN KEY-----\nline2\n-----END KEY-----\"\nNEXT=ok",
		"PEM='line1\nline2\n",
		"A=1\nB=sec\x00ret",
		"export\tFOO=\"bar\" # ok",
	}
	for _, seed := range seeds {
		f.Add(seed)
	}
	const secret = "s3cr3t-sentinel-98765"
	f.Fuzz(func(t *testing.T, input string) {
		if _, err := Parse(input); err != nil && !strings.HasPrefix(err.Error(), "line ") {
			t.Fatalf("Parse error missing line prefix: %v", err)
		}
		for _, probe := range []string{
			input + secret,
			"A=" + secret + input,
			"A=\"" + secret + input,
			"A='" + secret + input,
		} {
			_, err := Parse(probe)
			if err == nil {
				continue
			}
			if strings.Contains(err.Error(), secret) {
				t.Fatalf("Parse error leaked secret: %v", err)
			}
			if !strings.HasPrefix(err.Error(), "line ") {
				t.Fatalf("Parse error missing line prefix: %v", err)
			}
		}
	})
}

package dotenv

import (
	"maps"
	"strings"
	"testing"
)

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

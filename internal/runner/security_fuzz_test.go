package runner

import (
	"slices"
	"strings"
	"testing"
	"unicode/utf8"

	"github.com/axadrn/moin/internal/build"
)

func FuzzShellWordsRoundTrip(f *testing.F) {
	seeds := []string{
		"",
		"   \t  ",
		"app logs --app shop",
		`app env set KEY="hello world" --app shop`,
		`app env set KEY='single '\''quoted'\'' value'`,
		`escaped\ space\ and\\backslash`,
		"line1\nline2\r\nline3",
		`"unclosed double quote`,
		`'unclosed single quote`,
		`trailing backslash\`,
		`"" '' "a\"b" 'a\b'`,
		`special $HOME ` + "`id`" + ` ; | & > < * ? ( )`,
		`'''`,
		`"""`,
		`\'\""\\`,
		"tabs\tseparated\twords",
	}
	for _, seed := range seeds {
		f.Add(seed)
	}

	f.Fuzz(func(t *testing.T, input string) {
		words, err := ShellWords(input)
		if err == nil {
			line := ShellLine(words)
			got, rtErr := ShellWords(line)
			if rtErr != nil {
				t.Fatalf("ShellWords(ShellLine(%q)) failed: %v (line=%q)", words, rtErr, line)
			}
			want := append([]string{build.Name}, words...)
			if !slices.Equal(got, want) {
				t.Fatalf("round-trip mismatch: got %q, want %q (line=%q)", got, want, line)
			}
		}
		if !utf8.ValidString(input) {
			return
		}
		line := ShellLine([]string{input})
		got, err := ShellWords(line)
		if err != nil {
			t.Fatalf("ShellWords(ShellLine([%q])) failed: %v (line=%q)", input, err, line)
		}
		want := []string{build.Name, input}
		if !slices.Equal(got, want) {
			t.Fatalf("single-arg round-trip mismatch: got %q, want %q (line=%q)", got, want, line)
		}
	})
}

func TestValidateArgsBlocksInternalServerCommands(t *testing.T) {
	commands := []Command{
		{Words: []string{}, Does: "Overview", Reads: true, Flags: []Flag{{Name: "json"}}},
		{Words: []string{"web"}, Does: "Web", Flags: []Flag{{Name: "port", Value: "<port>"}}},
		{Words: []string{"on-server"}, Does: "Internal"},
		{Words: []string{"on-server", "deploy"}, Does: "Internal deploy"},
		{Words: []string{"daemon"}, Does: "Daemon"},
		{Words: []string{"daemon", "run"}, Does: "Daemon run"},
		{Words: []string{"daemon", "unlock"}, Does: "Daemon unlock"},
		{Words: []string{"app", "logs"}, Does: "Logs", Reads: true, Flags: []Flag{
			{Name: "app", Value: "<app>"},
			{Name: "server", Value: "<server>"},
			{Name: "follow"},
		}},
		{Words: []string{"app", "rm"}, Does: "Remove app", Flags: []Flag{
			{Name: "app", Value: "<app>"},
			{Name: "yes"},
		}},
		{Words: []string{"app", "exec"}, Does: "Exec", Flags: []Flag{
			{Name: "app", Value: "<app>"},
		}},
		{Words: []string{"backup", "download"}, Does: "Download", Reads: true, Flags: []Flag{
			{Name: "out", Value: "<file|->"},
		}},
	}

	rejected := []struct {
		name       string
		args       []string
		wantSubstr string
	}{
		{"on-server bare", []string{"on-server"}, "on-server"},
		{"on-server subcommand", []string{"on-server", "deploy"}, "on-server"},
		{"on-server flag", []string{"on-server", "--json"}, "on-server"},
		{"daemon bare", []string{"daemon"}, "daemon"},
		{"daemon run", []string{"daemon", "run"}, "daemon"},
		{"daemon unlock", []string{"daemon", "unlock"}, "daemon"},
		{"web inside itself", []string{"web"}, "cannot run inside itself"},
		{"web with flag", []string{"web", "--port", "8080"}, "cannot run inside itself"},
		{"unknown command", []string{"server", "destroy"}, "unknown command"},
		{"unknown flag", []string{"app", "logs", "--evil"}, "unknown flag"},
		{"unknown flag with equals", []string{"app", "logs", "--evil=1"}, "unknown flag"},
		{"single dash short flag", []string{"app", "rm", "-y"}, "use --flag"},
		{"single dash long flag", []string{"app", "rm", "-yes"}, "use --flag"},
		{"single dash value flag", []string{"app", "logs", "-app", "shop"}, "use --flag"},
		{"bool flag with value", []string{"app", "logs", "--follow=true"}, "takes no value"},
		{"yes flag with value", []string{"app", "rm", "--yes=1"}, "takes no value"},
		{"value flag missing value", []string{"app", "logs", "--app"}, "needs a value"},
		{"out flag missing value", []string{"backup", "download", "--out"}, "needs a value"},
		{"stdin dash as separate value", []string{"backup", "download", "--out", "-"}, "name a file instead"},
		{"stdin dash with equals", []string{"backup", "download", "--out=-"}, "name a file instead"},
	}

	for _, tc := range rejected {
		t.Run("reject_"+tc.name, func(t *testing.T) {
			_, err := ValidateArgs(commands, tc.args)
			if err == nil {
				t.Fatalf("ValidateArgs(%v) succeeded, want error containing %q", tc.args, tc.wantSubstr)
			}
			if !strings.Contains(err.Error(), tc.wantSubstr) {
				t.Fatalf("ValidateArgs(%v) error = %q, want substring %q", tc.args, err.Error(), tc.wantSubstr)
			}
		})
	}

	allowed := [][]string{
		{},
		{"--json"},
		{"app", "logs", "--app", "shop", "--follow"},
		{"app", "logs", "--app=shop", "--server=web-1"},
		{"app", "exec", "--app", "shop", "--", "-la", "--unknown-remote-flag"},
		{"backup", "download", "--out", "snap.tar.gz"},
	}
	for _, args := range allowed {
		if _, err := ValidateArgs(commands, args); err != nil {
			t.Fatalf("ValidateArgs(%v) rejected valid args: %v", args, err)
		}
	}
}

func verifyMatchCases(t *testing.T, commands []Command) {
	t.Helper()
	cases := []struct {
		name      string
		words     []string
		wantWords []string
		wantOK    bool
	}{
		{"cloud status add", []string{"cloud", "status", "add", "public-page"}, []string{"cloud", "status", "add"}, true},
		{"cloud status rm", []string{"cloud", "status", "rm", "public-page", "--yes"}, []string{"cloud", "status", "rm"}, true},
		{"cloud status parent", []string{"cloud", "status", "--json"}, []string{"cloud", "status"}, true},
		{"cloud heartbeat add", []string{"cloud", "heartbeat", "add", "nightly"}, []string{"cloud", "heartbeat", "add"}, true},
		{"cloud heartbeat rm", []string{"cloud", "heartbeat", "rm", "nightly", "--yes"}, []string{"cloud", "heartbeat", "rm"}, true},
		{"cloud heartbeat parent", []string{"cloud", "heartbeat", "--json"}, []string{"cloud", "heartbeat"}, true},
		{"cloud parent", []string{"cloud", "--json"}, []string{"cloud"}, true},
		{"backup files", []string{"backup", "files", "snap-1", "--app", "shop"}, []string{"backup", "files"}, true},
		{"backup parent", []string{"backup", "--json"}, []string{"backup"}, true},
		{"preview add", []string{"preview", "add", "pr-42"}, []string{"preview", "add"}, true},
		{"preview parent", []string{"preview", "--json"}, []string{"preview"}, true},
		{"server create", []string{"server", "create", "web-1"}, []string{"server", "create"}, true},
		{"server parent", []string{"server", "--json"}, []string{"server"}, true},
		{"overview empty", []string{}, []string{}, true},
		{"overview flag only", []string{"--json"}, []string{}, true},
		{"unknown command", []string{"unknown", "action"}, nil, false},
		{"partial word no collision", []string{"server-extra", "create"}, nil, false},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			got, ok := Match(commands, tc.words)
			if ok != tc.wantOK {
				t.Fatalf("Match(%v) ok = %v, want %v (got %v)", tc.words, ok, tc.wantOK, got.Words)
			}
			if ok && !slices.Equal(got.Words, tc.wantWords) {
				t.Fatalf("Match(%v) words = %v, want %v", tc.words, got.Words, tc.wantWords)
			}
		})
	}
}

func TestMatchHandlesMultiWordActionsAndPrefixCollisions(t *testing.T) {
	commands := []Command{
		{Words: []string{}, Does: "Overview"},
		{Words: []string{"cloud"}, Does: "Cloud"},
		{Words: []string{"cloud", "status"}, Does: "Cloud status"},
		{Words: []string{"cloud", "status", "add"}, Does: "Add status page"},
		{Words: []string{"cloud", "status", "rm"}, Does: "Remove status page"},
		{Words: []string{"cloud", "heartbeat"}, Does: "Cloud heartbeat"},
		{Words: []string{"cloud", "heartbeat", "add"}, Does: "Add heartbeat"},
		{Words: []string{"cloud", "heartbeat", "rm"}, Does: "Remove heartbeat"},
		{Words: []string{"backup"}, Does: "Backup"},
		{Words: []string{"backup", "files"}, Does: "Backup files"},
		{Words: []string{"preview"}, Does: "Preview"},
		{Words: []string{"preview", "add"}, Does: "Add preview"},
		{Words: []string{"server"}, Does: "Server"},
		{Words: []string{"server", "create"}, Does: "Create server"},
	}

	t.Run("prefix_before_subcommand", func(t *testing.T) {
		verifyMatchCases(t, commands)
	})

	reversed := slices.Clone(commands)
	slices.Reverse(reversed)
	t.Run("subcommand_before_prefix", func(t *testing.T) {
		verifyMatchCases(t, reversed)
	})
}

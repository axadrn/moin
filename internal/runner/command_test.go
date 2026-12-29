package runner

import (
	"slices"
	"testing"

	"github.com/axadrn/moin/internal/build"
)

func TestValidateArgsRejectsSingleDashAndDaemonSubcommands(t *testing.T) {
	commands := []Command{
		{Words: []string{"app", "rm"}, Flags: []Flag{{Name: "yes"}}},
		{Words: []string{"daemon", "unlock"}},
	}
	if _, err := ValidateArgs(commands, []string{"app", "rm", "-yes"}); err == nil {
		t.Fatal("expected single-dash flag -yes to be rejected")
	}
	if _, err := ValidateArgs(commands, []string{"daemon", "unlock"}); err == nil {
		t.Fatal("expected daemon unlock to be rejected")
	}
	if _, err := ValidateArgs(commands, []string{"app", "rm", "--yes"}); err != nil {
		t.Fatalf("unexpected error for valid --yes flag: %v", err)
	}
}

func TestValidateArgsAllowsEnvSetFileDashOnly(t *testing.T) {
	if !AllowsDashFlag([]string{"env", "set"}, "file") {
		t.Fatal("AllowsDashFlag must allow env set --file")
	}
	if AllowsDashFlag([]string{"backup", "download"}, "out") || AllowsDashFlag([]string{"env", "set"}, "app") {
		t.Fatal("AllowsDashFlag must reject other commands and flags")
	}
	commands := []Command{
		{Words: []string{"env", "set"}, Flags: []Flag{
			{Name: "file", Value: "<file|->"},
			{Name: "app", Value: "<app>"},
			{Name: "server", Value: "<server>"},
		}},
		{Words: []string{"backup", "download"}, Reads: true, Flags: []Flag{
			{Name: "out", Value: "<file|->"},
			{Name: "key-file", Value: "<file|->"},
		}},
	}
	for _, args := range [][]string{
		{"env", "set", "--file", "-", "--app", "shop", "--server", "prod"},
		{"env", "set", "--file=-", "--app", "shop", "--server", "prod"},
	} {
		if _, err := ValidateArgs(commands, args); err != nil {
			t.Fatalf("ValidateArgs(%v) rejected env set --file -: %v", args, err)
		}
	}
	for _, args := range [][]string{
		{"backup", "download", "--out", "-"},
		{"backup", "download", "--key-file", "-"},
	} {
		if _, err := ValidateArgs(commands, args); err == nil {
			t.Fatalf("ValidateArgs(%v) must reject - for non-env file flags", args)
		}
	}
}

func TestShellLineQuoting(t *testing.T) {
	cases := []struct {
		name string
		args []string
		want string
	}{
		{"safe characters stay unquoted", []string{"app", "deploy", "--app=shop_1", "user@host:/var/data+1,2%3.tar"}, build.Name + " app deploy --app=shop_1 user@host:/var/data+1,2%3.tar"},
		{"empty arg quoted", []string{""}, build.Name + " ''"},
		{"newline quoted", []string{"a\nb"}, build.Name + " 'a\nb'"},
		{"comment hash quoted", []string{"#comment"}, build.Name + " '#comment'"},
		{"tilde quoted", []string{"~root"}, build.Name + " '~root'"},
		{"braces quoted", []string{"{a,b}"}, build.Name + " '{a,b}'"},
		{"brackets quoted", []string{"[a-z]"}, build.Name + " '[a-z]'"},
		{"bang quoted", []string{"hello!"}, build.Name + " 'hello!'"},
		{"single quote escaped", []string{"it's"}, build.Name + ` 'it'\''s'`},
		{"space quoted", []string{"hello world"}, build.Name + " 'hello world'"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			got := ShellLine(tc.args)
			if got != tc.want {
				t.Fatalf("ShellLine(%q) = %q, want %q", tc.args, got, tc.want)
			}
			parsed, err := ShellWords(got)
			if err != nil {
				t.Fatalf("ShellWords(%q) failed: %v", got, err)
			}
			wantWords := append([]string{build.Name}, tc.args...)
			if !slices.Equal(parsed, wantWords) {
				t.Fatalf("round-trip got %q, want %q", parsed, wantWords)
			}
		})
	}
}

func TestShellWordsDoubleQuoteEscapes(t *testing.T) {
	cases := []struct {
		name string
		in   string
		want []string
	}{
		{"regex backslash survives in double quotes", `"\d+"`, []string{`\d+`}},
		{"windows path survives in double quotes", `"C:\new\tab"`, []string{`C:\new\tab`}},
		{"double quote escape", `"a\"b"`, []string{`a"b`}},
		{"backslash escape", `"a\\b"`, []string{`a\b`}},
		{"dollar escape", `"\$HOME"`, []string{`$HOME`}},
		{"backtick escape", "\"\\`id\\`\"", []string{"`id`"}},
		{"single quote stays literal", `'\d\"\\'`, []string{`\d\"\\`}},
		{"unquoted backslash escapes any char", `a\ b \d`, []string{"a b", "d"}},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			got, err := ShellWords(tc.in)
			if err != nil {
				t.Fatalf("ShellWords(%q) err = %v", tc.in, err)
			}
			if !slices.Equal(got, tc.want) {
				t.Fatalf("ShellWords(%q) = %q, want %q", tc.in, got, tc.want)
			}
		})
	}
}

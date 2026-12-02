package cli

import (
	"bytes"
	"context"
	"errors"
	"strings"
	"testing"
)

// TestPasswordSetComesOnStdin: the password goes to the server on
// stdin, never on a command line, and is never printed.
func TestPasswordSetComesOnStdin(t *testing.T) {
	runs, stdin := fakeServer(t, `{"app":"shop","release":4,"addresses":["https://shop.example.com"]}`)
	var out bytes.Buffer
	if err := password(context.Background(), []string{"set", "--app", "shop", "--user", "ada", "--server", "prod"}, strings.NewReader("open sesame\n"), &out); err != nil {
		t.Fatal(err)
	}
	if got := readFile(t, stdin); got != "open sesame" {
		t.Errorf("the server read %q, want the password without its line break", got)
	}
	if ran := readFile(t, runs); !strings.Contains(ran, "here password set shop --user ada") || strings.Contains(ran, "sesame") {
		t.Errorf("ssh ran %q", ran)
	}
	if !strings.Contains(out.String(), "asks every visitor") || !strings.Contains(out.String(), "Webhooks") || !strings.Contains(out.String(), "password rm --app shop --server prod") || strings.Contains(out.String(), "sesame") {
		t.Errorf("out = %q", out.String())
	}
}

// TestPasswordSetNeedsOne: without a password nothing runs. Without
// --server it stops with the command to type.
func TestPasswordSetNeedsOne(t *testing.T) {
	runs, _ := fakeServer(t, "")
	err := password(context.Background(), []string{"set", "--app", "shop", "--server", "prod"}, strings.NewReader("\n"), &bytes.Buffer{})
	if err == nil || !strings.Contains(err.Error(), "password set --app <app> --server <server>") || readFile(t, runs) != "" {
		t.Fatalf("err = %v, ran %q: want a refusal", err, readFile(t, runs))
	}
	err = password(context.Background(), []string{"set", "--app", "shop"}, strings.NewReader("open sesame\n"), &bytes.Buffer{})
	if err == nil || !strings.Contains(err.Error(), "password set --app shop --server <server>") {
		t.Errorf("err = %v, want the command to type", err)
	}
}

// TestPasswordRmAsksFirst: everyone gets in again, after a question.
// The verb may come after a flag.
func TestPasswordRmAsksFirst(t *testing.T) {
	runs, _ := fakeServer(t, `{"app":"shop","release":5,"addresses":[]}`)
	err := password(context.Background(), []string{"rm", "--app", "shop", "--server", "prod"}, strings.NewReader(""), &bytes.Buffer{})
	if err == nil || !strings.Contains(err.Error(), "--yes") || readFile(t, runs) != "" {
		t.Fatalf("err = %v, ran %q: want a question first", err, readFile(t, runs))
	}
	var out bytes.Buffer
	if err := password(context.Background(), []string{"--app", "shop", "rm", "--server", "prod", "--yes"}, strings.NewReader(""), &out); err != nil {
		t.Fatal(err)
	}
	if ran := readFile(t, runs); !strings.Contains(ran, "here password rm shop") {
		t.Errorf("ssh ran %q", ran)
	}
	if !strings.Contains(out.String(), "everyone in again") {
		t.Errorf("out = %q", out.String())
	}
}

// TestPasswordShowsTheUser: moin password says whether the app asks
// for a password, and the user. It changes nothing.
func TestPasswordShowsTheUser(t *testing.T) {
	runs, _ := fakeServer(t, `{"user":"ada"}`)
	var out bytes.Buffer
	if err := password(context.Background(), []string{"--app", "shop", "--server", "prod"}, strings.NewReader("open sesame\n"), &out); err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(out.String(), "The user is ada") || !strings.Contains(out.String(), "password set --app shop --server prod") {
		t.Errorf("out = %q", out.String())
	}
	if ran := readFile(t, runs); !strings.Contains(ran, "here password show shop") || strings.Contains(ran, "set") {
		t.Errorf("ssh ran %q", ran)
	}
	out.Reset()
	if err := password(context.Background(), []string{"--app", "shop", "--server", "prod", "--json"}, strings.NewReader(""), &out); err != nil || !strings.Contains(out.String(), `"password": true`) || !strings.Contains(out.String(), `"user": "ada"`) {
		t.Errorf("err = %v, out %s", err, out.String())
	}
	fakeServer(t, `{"user":""}`)
	out.Reset()
	if err := password(context.Background(), []string{"--app", "shop", "--server", "prod"}, strings.NewReader(""), &out); err != nil || !strings.Contains(out.String(), "No password") {
		t.Errorf("err = %v, out %q", err, out.String())
	}
}

// TestPasswordOldFormsAreGone: password off and --user on the list stop
// with the new form and reach no server.
func TestPasswordOldFormsAreGone(t *testing.T) {
	runs, _ := fakeServer(t, "")
	for args, want := range map[string]string{
		"off --app shop --server prod":               "password rm --app <app> --server <server>",
		"--app shop --server prod --user ada":        "password set --app <app> --server <server> --user <name>",
		"--app shop --server prod --user=ada --json": "password set --app <app> --server <server> --user <name>",
	} {
		err := password(context.Background(), strings.Fields(args), strings.NewReader("open sesame\n"), &bytes.Buffer{})
		if err == nil || !strings.Contains(err.Error(), want) {
			t.Errorf("%s: %v, want %q", args, err, want)
		}
	}
	if readFile(t, runs) != "" {
		t.Error("ssh ran")
	}
}

// TestHerePasswordNeedsItsVerb: the server takes the old form of a CLI
// of another version for no other command: it is a usage error, which
// says to update both.
func TestHerePasswordNeedsItsVerb(t *testing.T) {
	for _, args := range [][]string{{"shop", "--user", "moin"}, {"shop", "--off"}, {"shop"}} {
		err := herePassword(context.Background(), t.TempDir(), args, strings.NewReader("open sesame\n"), &bytes.Buffer{})
		if !errors.As(err, new(usageError)) {
			t.Errorf("here password %q: %v, want a usage error", args, err)
		}
	}
}

// TestVerbOf: the verb is the first word that is no flag's value, with
// one dash or two.
func TestVerbOf(t *testing.T) {
	for args, want := range map[string]string{
		"set --app shop":            "set",
		"--app shop set":            "set",
		"-app set rm --server prod": "rm",
		"--app=shop rm":             "rm",
		"--app shop --server prod":  "",
		"--app shop -- set":         "",
	} {
		if verb, _ := verbOf(strings.Fields(args), "app", "server"); verb != want {
			t.Errorf("%s: %q, want %q", args, verb, want)
		}
	}
}

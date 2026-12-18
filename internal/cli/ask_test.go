package cli

import (
	"context"
	"errors"
	"io"
	"strings"
	"testing"
	"time"
)

func soon(t *testing.T) context.Context {
	ctx, cancel := context.WithTimeout(t.Context(), 10*time.Second)
	t.Cleanup(cancel)
	return ctx
}

func TestPickerYesStillAsks(t *testing.T) {
	runs := fakeSSH(t, `{"apps": [{"name": "shop"}]}`)
	if err := writeServers([]serverLine{{"web-1", "web-1", ""}}); err != nil {
		t.Fatal(err)
	}
	var out strings.Builder
	ctx := withTerminal(soon(t), strings.NewReader("\x1b"), colors(&out))
	err := run(ctx, []string{"app", "rm", "--app", "shop", "--yes"}, strings.NewReader(""), &out)
	if !errors.Is(err, errReported) || !strings.Contains(out.String(), "Nothing picked. Nothing ran.") {
		t.Errorf("app rm --yes: %v\n%s", err, out.String())
	}
	if ran := readFile(t, runs); strings.Contains(ran, "'rm'") {
		t.Errorf("it removed: ssh ran %q", ran)
	}
}

func TestMissingValuesStopWithoutATerminal(t *testing.T) {
	fakeSSH(t, `{"apps": [{"name": "shop"}]}`)
	if err := writeServers([]serverLine{{"web-1", "web-1", ""}}); err != nil {
		t.Fatal(err)
	}
	for _, args := range [][]string{
		{"server", "add"},
		{"key", "rm", "--server", "web-1"},
		{"domain", "add", "--app", "shop", "--server", "web-1"},
		{"app", "restart", "--server", "web-1"},
		{"app", "restart", "--app", "shop"},
		{"cloud", "connect"},
	} {
		stdin, _ := io.Pipe()
		err := run(soon(t), args, stdin, io.Discard)
		if err == nil || !strings.Contains(err.Error(), "`moin ") {
			t.Errorf("moin %s without a terminal: %v", strings.Join(args, " "), err)
		}
	}
}

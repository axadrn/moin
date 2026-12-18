package cli

import (
	"context"
	"errors"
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
	err := run(ctx, []string{"apps", "rm", "--app", "shop", "--yes"}, strings.NewReader(""), &out)
	if !errors.Is(err, errReported) || !strings.Contains(out.String(), "Nothing picked. Nothing ran.") {
		t.Errorf("apps rm --yes: %v\n%s", err, out.String())
	}
	if ran := readFile(t, runs); strings.Contains(ran, "'rm'") {
		t.Errorf("it removed: ssh ran %q", ran)
	}
}

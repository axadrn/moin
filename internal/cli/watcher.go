package cli

import (
	"context"
	"fmt"
	"io"
	"net/http"
	"os"
	"time"

	"github.com/axadrn/moin/internal/build"
	"github.com/axadrn/moin/internal/daemon"
	"github.com/axadrn/moin/internal/human"
	"github.com/axadrn/moin/internal/ui/terminal"
)

func watcherCommand(ctx context.Context, args []string, stdin io.Reader, stdout io.Writer) error {
	verb := ""
	if len(args) > 0 {
		verb = args[0]
	}
	switch verb {
	case "connect":
		return watcherConnect(ctx, args[1:], stdin, stdout)
	case "disconnect":
		return watcherDisconnect(ctx, args[1:], stdin, stdout)
	case "logout":
		flags := newFlags("watcher logout", "watcher logout")
		if err := flags.parse(args[1:]); err != nil {
			return err
		}
		if flags.NArg() > 0 {
			return flags.wrong()
		}
		return cloudLogout(ctx, stdout)
	}
	return watcherList(ctx, args, stdout)
}

type serverWatchers struct {
	Server string `json:"server"`
	Cloud  bool   `json:"cloud"`
	Error  string `json:"error,omitempty"`
}

func watcherList(ctx context.Context, args []string, stdout io.Writer) error {
	flags := newFlags("watcher", "watcher [--json], or watcher connect|disconnect|logout").withJSON()
	if err := flags.parse(args); err != nil {
		return err
	}
	if flags.NArg() > 0 {
		return fmt.Errorf("unknown command %q. `%s watcher` takes connect, disconnect or logout", flags.Arg(0), build.Name)
	}
	list, err := loadServers()
	if err != nil {
		return err
	}
	servers := []serverWatchers{}
	toCloud := ""
	for _, row := range askServers(ctx, list) {
		server := serverWatchers{Server: row.server, Cloud: row.status.Cloud}
		if row.err != nil {
			server.Error = explain(row.err)
		}
		if server.Cloud {
			toCloud = row.server
		}
		servers = append(servers, server)
	}
	var space *cloudWorkspace
	if session, err := loadCloudSession(); err == nil {
		space = &cloudWorkspace{}
		if _, err := session.call(ctx, http.MethodGet, "/api/cloud", nil, space); err != nil {
			printError(os.Stderr, err)
			space = nil
		} else {
			space.TrialDaysLeft = trialDaysLeft(*space, time.Now())
		}
	}
	if flags.json() {
		return printJSON(stdout, struct {
			Servers []serverWatchers `json:"servers"`
			Cloud   *cloudWorkspace  `json:"cloud"`
		}{servers, space})
	}
	if len(servers) == 0 {
		noServers(stdout)
	} else {
		printWatchers(stdout, servers)
	}
	switch {
	case space != nil:
		fmt.Fprintln(stdout)
		printCloud(stdout, *space)
	case toCloud != "":
		fmt.Fprintln(stdout)
		hint(stdout, "Sign in to see your plan of "+cloudName+":", build.Name+" watcher connect --server "+toCloud)
	}
	return nil
}

func printWatchers(stdout io.Writer, servers []serverWatchers) {
	rows := [][]string{}
	for _, server := range servers {
		if server.Error != "" {
			rows = append(rows, []string{terminal.Bold.Render(server.Server), terminal.Muted.Render(server.Error)})
			continue
		}
		watcher := terminal.Warning.Render(daemon.NoWatcher)
		if server.Cloud {
			watcher = cloudName
		}
		rows = append(rows, []string{terminal.Bold.Render(server.Server), watcher})
	}
	table(stdout, []string{"SERVER", "WATCHER"}, rows)
}

func printCloud(stdout io.Writer, space cloudWorkspace) {
	plan := space.Plan
	if space.TrialDaysLeft > 0 {
		plan = fmt.Sprintf("Trial, %d days left", space.TrialDaysLeft)
	}
	fmt.Fprintln(stdout, terminal.Bold.Render(cloudName)+"  "+space.Mail+"  "+terminal.Muted.Render(plan))
	if space.Status == "paid" || space.Storage > 0 {
		fmt.Fprintln(stdout, terminal.Muted.Render("Copies: "+human.Size(float64(space.Storage))+" of "+human.Size(float64(space.StorageLimit))))
	}
	if space.Billing != "" {
		fmt.Fprintln(stdout, terminal.Muted.Render("Billing: "+space.Billing))
	}
}

func watcherConnect(ctx context.Context, args []string, stdin io.Reader, stdout io.Writer) error {
	flags := newFlags("watcher connect", "watcher connect --server <server>").withServer()
	if err := flags.parse(args); err != nil {
		return err
	}
	server, _, err := serverFlags(ctx, flags, 0)
	if err != nil {
		return err
	}
	return cloudConnect(ctx, server, stdin, stdout)
}

func watcherDisconnect(ctx context.Context, args []string, stdin io.Reader, stdout io.Writer) error {
	flags := newFlags("watcher disconnect", "watcher disconnect --server <server> [--yes]").withServer().withYes()
	if err := flags.parse(args); err != nil {
		return err
	}
	server, _, err := serverFlags(ctx, flags, 0)
	if err != nil {
		return err
	}
	return cloudDisconnect(ctx, server, flags.yes(), stdin, stdout)
}

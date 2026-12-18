package cli

import (
	"context"
	"fmt"
	"io"
	"os"
	"strconv"
	"strings"

	"github.com/axadrn/moin/internal/build"
	"github.com/axadrn/moin/internal/daemon"
	"github.com/axadrn/moin/internal/human"
	"github.com/axadrn/moin/internal/ui/terminal"
)

var sqlThing = Thing{Name: "sql", Does: "Ask the app's database", Actions: []Action{
	{Args: `"<query>"`, Does: "Ask its database. --tables lists its tables", Flags: []Flag{
		{"db", "<name>", "the database, when the app has several"},
		{"limit", "<n>", "the most rows to show; default " + strconv.Itoa(daemon.SQLLimit)},
		{"tables", "", "list the tables of the database"},
		{"write", "", "let the statement change the data: " + build.Name + " asks first and takes a copy"},
		{"no-copy", "", "with --write: no copy of the database before it"},
		flagApp, flagServer, flagYes, flagJSON,
	}, Run: sqlCommand},
}}

func sqlCommand(ctx context.Context, c *Call) error {
	stdin, stdout := c.Stdin, c.Stdout
	tables := c.On("tables")
	database := c.Flag("db")
	limit, err := c.Int("limit", daemon.SQLLimit)
	if err != nil {
		return err
	}
	write := c.On("write")
	noCopy := c.On("no-copy")
	words := 1
	if tables {
		words = 0
	}
	app, rest, err := appFlags(ctx, c, words)
	if err != nil {
		return err
	}
	if len(rest) < words {
		return fmt.Errorf("say what to ask %s: `%s sql \"SELECT …\" --app %s --server %s`, or its tables with --tables", app, build.Name, app, c.Server())
	}
	line := []string{"sql", app, "--limit", strconv.Itoa(limit)}
	query := ""
	switch {
	case tables:
		line = append(line, "--tables")
	case write:
		query = rest[0]
		line = append(line, "--write")
		if noCopy {
			line = append(line, "--no-copy")
		}
	default:
		query = rest[0]
	}
	ctx = onStderr(ctx, stdin)
	prompts := colors(os.Stderr)
	return onApp(ctx, c, app, func(server string) error {
		if write && !tables {
			fmt.Fprintln(prompts, "  "+strings.ReplaceAll(strings.TrimSpace(query), "\n", "\n  "))
			question := fmt.Sprintf("Run this on %s? %s takes a copy of the database first.", app, build.Name)
			if noCopy {
				question = fmt.Sprintf("Run this on %s, without a copy of the database first?", app)
			}
			if err := confirm(ctx, c.Yes(), question); err != nil {
				return err
			}
		}
		result, err := askSQL(ctx, server, line, database, query)
		if err == nil && len(result.Choose) > 0 {
			var chosen string
			if chosen, err = chooseDatabase(ctx, app, result.Choose); err != nil {
				return err
			}
			result, err = askSQL(ctx, server, line, chosen, query)
		}
		if err != nil {
			return err
		}
		if c.JSON() {
			return printJSON(stdout, result)
		}
		if write && !tables {
			done(stdout, "%s changed in %s of %s", human.Counted(result.Affected, "row", "rows"), result.Database, app)
			if result.Copy != "" {
				hint(stdout, "Undo it with", restoreLine(app, server, "", daemon.BeforeSQL))
			}
			return nil
		}
		printRows(stdout, result)
		return nil
	})
}

func askSQL(ctx context.Context, server string, line []string, database, query string) (daemon.SQLResult, error) {
	if database != "" {
		line = append(line[:len(line):len(line)], "--db", database)
	}
	var result daemon.SQLResult
	err := sshAnswer(ctx, server, line, strings.NewReader(query), os.Stderr, &result)
	return result, err
}

func chooseDatabase(ctx context.Context, app string, databases []string) (string, error) {
	on, ok := onTerminal(ctx)
	if !ok {
		return "", fmt.Errorf("%s has several databases: %s. Name one with --db, like --db %s", app, strings.Join(databases, ", "), databases[0])
	}
	var choices []terminal.Choice
	for _, database := range databases {
		choices = append(choices, terminal.Choice{Name: database})
	}
	index, err := on.pick(ctx, "Which database?", choices, 0)
	if err != nil {
		return "", err
	}
	return databases[index], nil
}

const cellWidth = 60

func printRows(stdout io.Writer, result daemon.SQLResult) {
	if len(result.Rows) == 0 {
		fmt.Fprintln(stdout, terminal.Muted.Render("No rows."))
		return
	}
	rows := [][]string{}
	for _, row := range result.Rows {
		cells := make([]string, len(result.Columns))
		for index := range cells {
			switch {
			case index >= len(row):
			case row[index] == nil:
				cells[index] = terminal.Muted.Render("NULL")
			default:
				cells[index] = terminal.Fit(strings.Join(strings.Fields(*row[index]), " "), cellWidth)
			}
		}
		rows = append(rows, cells)
	}
	table(stdout, result.Columns, rows)
	if result.More {
		fmt.Fprintln(stdout, terminal.Muted.Render("Only the first "+human.Counted(len(result.Rows), "row", "rows")+". More with --limit, all of every value with --json."))
	}
}

func hereSQL(ctx context.Context, dir string, args []string, stdin io.Reader, stdout io.Writer) error {
	flags := newHereFlags("here sql", "here sql <app> [--db <name>] [--limit 200] [--tables] [--write] [--no-copy]")
	request := daemon.SQL{}
	flags.StringVar(&request.Database, "db", "", "the database")
	flags.IntVar(&request.Limit, "limit", daemon.SQLLimit, "the most rows")
	flags.BoolVar(&request.Tables, "tables", false, "the tables")
	flags.BoolVar(&request.Write, "write", false, "may change the data")
	flags.BoolVar(&request.NoCopy, "no-copy", false, "no copy before a write")
	var err error
	if request.App, err = hereApp(flags, args); err != nil {
		return err
	}
	query, err := io.ReadAll(io.LimitReader(stdin, 1<<20))
	if err != nil {
		return err
	}
	request.Query = string(query)
	value, err := daemon.SQLHere(ctx, dir, request, os.Stderr)
	return respond(stdout, value, err)
}

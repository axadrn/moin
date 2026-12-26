package cli

import (
	"context"
	"errors"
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

func sqlCommand(ctx context.Context, c *Call) error {
	tables := c.On("tables")
	limit, err := c.Int("limit", daemon.SQLLimit)
	if err != nil {
		return err
	}
	words := 1
	if tables {
		words = 0
	}
	if len(c.Args) > words {
		return c.wrong()
	}
	app := c.App()
	if len(c.Args) < words {
		return fmt.Errorf("say what to ask %s: `%s app sql \"SELECT …\" --app %s --server %s`, or its tables with --tables", app, build.Name, app, c.Server())
	}
	write, noBackup := c.On("write"), c.On("no-backup")
	line, query := buildSQLArgs(app, limit, tables, write, noBackup, c.Args)
	ctx = onStderr(ctx, c.Stdin)
	return onApp(ctx, c, app, func(server string) error {
		return runSQLOnServer(ctx, c, server, app, line, query, tables, write, noBackup)
	})
}

func buildSQLArgs(app string, limit int, tables, write, noBackup bool, args []string) ([]string, string) {
	line := []string{"sql", app, "--limit", strconv.Itoa(limit)}
	if tables {
		return append(line, "--tables"), ""
	}
	if !write {
		return line, args[0]
	}
	line = append(line, "--write")
	if noBackup {
		line = append(line, "--no-backup")
	}
	return line, args[0]
}

func runSQLOnServer(ctx context.Context, c *Call, server, app string, line []string, query string, tables, write, noBackup bool) error {
	if write && !tables {
		if err := confirmSQLWrite(ctx, colors(os.Stderr), app, query, c.Yes(), noBackup); err != nil {
			return err
		}
	}
	result, err := askSQL(ctx, server, line, c.Flag("db"), query)
	if err == nil && len(result.Choose) > 0 {
		chosen, err := chooseDatabase(ctx, app, result.Choose)
		if err != nil {
			return err
		}
		result, err = askSQL(ctx, server, line, chosen, query)
		if err != nil {
			return err
		}
	}
	if err != nil {
		return err
	}
	if c.JSON() {
		return printJSON(c.Stdout, result)
	}
	if write && !tables {
		done(c.Stdout, "%s changed in %s of %s", human.Counted(result.Affected, "row", "rows"), result.Database, app)
		if result.Backup != "" {
			hint(c.Stdout, "Undo it with", restoreLine(app, server, "", daemon.BeforeSQL))
		}
		return nil
	}
	printRows(c.Stdout, result)
	return nil
}

func confirmSQLWrite(ctx context.Context, prompts io.Writer, app, query string, yes, noBackup bool) error {
	fmt.Fprintln(prompts, "  "+strings.ReplaceAll(strings.TrimSpace(query), "\n", "\n  "))
	question := fmt.Sprintf("Run this on %s? %s takes a backup of the database first.", app, build.Name)
	if noBackup {
		question = fmt.Sprintf("Run this on %s, without a backup of the database first?", app)
	}
	return confirm(ctx, yes, question)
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
	rows := make([][]string, 0, len(result.Rows))
	for _, row := range result.Rows {
		cells := make([]string, len(result.Columns))
		for index := range cells {
			cells[index] = formatSQLCell(row, index)
		}
		rows = append(rows, cells)
	}
	table(stdout, result.Columns, rows)
	if result.More {
		fmt.Fprintln(stdout, terminal.Muted.Render("Only the first "+human.Counted(len(result.Rows), "row", "rows")+". More with --limit, all of every value with --json."))
	}
}

func formatSQLCell(row []*string, index int) string {
	if index >= len(row) {
		return ""
	}
	if row[index] == nil {
		return terminal.Muted.Render("NULL")
	}
	return terminal.Fit(strings.Join(strings.Fields(*row[index]), " "), cellWidth)
}

func onServerSQL(ctx context.Context, dir string, args []string, stdin io.Reader, stdout io.Writer) error {
	flags := newOnServerFlags("on-server sql", "on-server sql <app> [--db <name>] [--limit 200] [--tables] [--write] [--no-backup]")
	request := daemon.SQL{}
	flags.StringVar(&request.Database, "db", "", "the database")
	flags.IntVar(&request.Limit, "limit", daemon.SQLLimit, "the most rows")
	flags.BoolVar(&request.Tables, "tables", false, "the tables")
	flags.BoolVar(&request.Write, "write", false, "may change the data")
	flags.BoolVar(&request.NoBackup, "no-backup", false, "no backup before a write")
	var err error
	if request.App, err = onServerApp(flags, args); err != nil {
		return err
	}
	query, err := io.ReadAll(io.LimitReader(stdin, 1<<20+1))
	if err != nil {
		return err
	}
	if len(query) > 1<<20 {
		return errors.New("SQL query is more than 1 MB")
	}
	request.Query = string(query)
	value, err := daemon.SQLOnServer(ctx, dir, request, os.Stderr)
	return respond(stdout, value, err)
}

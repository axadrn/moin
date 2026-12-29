package cli

import (
	"context"
	"fmt"
	"io/fs"
	"strings"

	"github.com/axadrn/moin/catalog"
	"github.com/axadrn/moin/internal/build"
	"github.com/axadrn/moin/internal/ui/terminal"
)

var catalogThing = Thing{Name: "catalog", Does: "Open-source apps to set up with init --catalog", Actions: []Action{
	{Reads: true, Does: "List open-source apps to set up with " + build.Name + " init --catalog", Flags: []Flag{flagJSON}, Run: catalogList},
}}

type catalogEntry struct {
	Name     string `json:"name"`
	Title    string `json:"title"`
	Pitch    string `json:"pitch"`
	Category string `json:"category"`
	Website  string `json:"website"`
	Login    string `json:"login,omitempty"`
}

func catalogList(ctx context.Context, c *Call) error {
	stdout := c.Stdout
	if len(c.Args) > 0 {
		return c.wrong()
	}
	entries, err := catalogEntries()
	if err != nil {
		return err
	}
	if c.JSON() {
		return printJSON(stdout, entries)
	}
	rows := [][]string{}
	for _, entry := range entries {
		rows = append(rows, []string{terminal.Bold.Render(entry.Name), entry.Category, terminal.Muted.Render(entry.Pitch)})
	}
	table(stdout, []string{"NAME", "CATEGORY", "ABOUT"}, rows)
	fmt.Fprintln(stdout)
	hint(stdout, "Scaffold one with", build.Name+" init --catalog <name>")
	return nil
}

func catalogEntries() ([]catalogEntry, error) {
	folders, err := fs.ReadDir(catalog.Files, ".")
	if err != nil {
		return nil, err
	}
	entries := []catalogEntry{}
	for _, folder := range folders {
		body, err := fs.ReadFile(catalog.Files, folder.Name()+"/app.md")
		if err != nil {
			continue
		}
		fields := frontMatter(string(body))
		entries = append(entries, catalogEntry{
			Name:     folder.Name(),
			Title:    fields["name"],
			Pitch:    fields["pitch"],
			Category: fields["category"],
			Website:  fields["website"],
			Login:    fields["login"],
		})
	}
	return entries, nil
}

func frontMatter(text string) map[string]string {
	fields := map[string]string{}
	block, ok := strings.CutPrefix(text, "---\n")
	if !ok {
		return fields
	}
	block, _, _ = strings.Cut(block, "\n---")
	for line := range strings.Lines(block) {
		key, value, ok := strings.Cut(line, ":")
		if ok {
			fields[strings.TrimSpace(key)] = strings.Trim(strings.TrimSpace(value), `"`)
		}
	}
	return fields
}

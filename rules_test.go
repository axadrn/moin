package moin

import (
	"encoding/json"
	"go/ast"
	"go/parser"
	"go/token"
	"os"
	"os/exec"
	"regexp"
	"slices"
	"strings"
	"testing"

	"github.com/axadrn/moin/internal/cli"
)

func trackedFiles(t *testing.T, patterns ...string) []string {
	t.Helper()
	args := append([]string{"ls-files", "-z", "--"}, patterns...)
	out, err := exec.Command("git", args...).Output()
	if err != nil {
		t.Fatal(err)
	}
	var paths []string
	for _, path := range strings.Split(string(out), "\x00") {
		if path != "" {
			paths = append(paths, path)
		}
	}
	return paths
}

func TestNoComments(t *testing.T) {
	fset := token.NewFileSet()
	for _, path := range trackedFiles(t, "*.go") {
		if strings.HasSuffix(path, "_templ.go") {
			continue
		}
		file, err := parser.ParseFile(fset, path, nil, parser.ParseComments)
		if err != nil {
			t.Errorf("%s: %v", path, err)
			continue
		}
		for _, group := range file.Comments {
			for _, c := range group.List {
				if strings.HasPrefix(c.Text, "//go:") || strings.HasPrefix(c.Text, "// Code generated ") {
					continue
				}
				t.Errorf("%s: comment: %s", fset.Position(c.Pos()), c.Text)
			}
		}
	}
}

func TestProductNameOnlyInBuild(t *testing.T) {
	pattern := regexp.MustCompile(`(^|[^\w./#\\-])moin([^\w./#\\-]|$)`)
	fset := token.NewFileSet()
	for _, path := range trackedFiles(t, "*.go") {
		if strings.HasPrefix(path, "internal/build/") || strings.HasSuffix(path, "_test.go") || strings.HasSuffix(path, "_templ.go") {
			continue
		}
		file, err := parser.ParseFile(fset, path, nil, 0)
		if err != nil {
			t.Errorf("%s: %v", path, err)
			continue
		}
		ast.Inspect(file, func(n ast.Node) bool {
			if _, ok := n.(*ast.ImportSpec); ok {
				return false
			}
			lit, ok := n.(*ast.BasicLit)
			if !ok || lit.Kind != token.STRING {
				return true
			}
			if pattern.MatchString(lit.Value) {
				t.Errorf("%s: the product name in a string, use build.Name: %s", fset.Position(lit.Pos()), lit.Value)
			}
			return true
		})
	}
}

func TestOneWordPerThing(t *testing.T) {
	pattern := regexp.MustCompile(`(^|[^\w.-])(hub|control plane)([^\w.-]|$)`)
	fset := token.NewFileSet()
	for _, path := range trackedFiles(t, "*.go") {
		if strings.HasSuffix(path, "_test.go") || strings.HasSuffix(path, "_templ.go") || path == "cloud/internal/model/compare.go" {
			continue
		}
		file, err := parser.ParseFile(fset, path, nil, 0)
		if err != nil {
			t.Errorf("%s: %v", path, err)
			continue
		}
		ast.Inspect(file, func(n ast.Node) bool {
			if _, ok := n.(*ast.ImportSpec); ok {
				return false
			}
			lit, ok := n.(*ast.BasicLit)
			if !ok || lit.Kind != token.STRING {
				return true
			}
			if match := pattern.FindStringSubmatch(lit.Value); match != nil {
				t.Errorf("%s: %q is not a moin word: server, app, deploy, backup, bucket, check, daemon, watcher, moin cloud", fset.Position(lit.Pos()), match[2])
			}
			return true
		})
	}
	for _, path := range trackedFiles(t, "*.templ", "cloud/content/docs/*.md") {
		data, err := os.ReadFile(path)
		if err != nil {
			t.Errorf("%s: %v", path, err)
			continue
		}
		for i, line := range strings.Split(string(data), "\n") {
			if match := pattern.FindStringSubmatch(line); match != nil {
				t.Errorf("%s:%d: %q is not a moin word: server, app, deploy, backup, bucket, check, daemon, watcher, moin cloud", path, i+1, match[2])
			}
		}
	}
}

func TestOnlyTheTerminalKitStyles(t *testing.T) {
	fset := token.NewFileSet()
	for _, path := range trackedFiles(t, "*.go") {
		if strings.HasPrefix(path, "internal/ui/terminal/") || strings.HasPrefix(path, "internal/tui/") {
			continue
		}
		file, err := parser.ParseFile(fset, path, nil, parser.ImportsOnly)
		if err != nil {
			t.Errorf("%s: %v", path, err)
			continue
		}
		for _, imp := range file.Imports {
			importPath := strings.Trim(imp.Path.Value, "\"`")
			if strings.HasPrefix(importPath, "charm.land/lipgloss") || strings.HasPrefix(importPath, "charm.land/bubbletea") {
				t.Errorf("%s imports %s: styles come from internal/ui/terminal", path, importPath)
			}
		}
	}
}

func TestCommandTableShapes(t *testing.T) {
	var stdout, stderr strings.Builder
	if code := cli.Run([]string{"help", "--json"}, strings.NewReader(""), &stdout, &stderr); code != 0 {
		t.Fatalf("help --json exited %d: %s", code, stderr.String())
	}
	var groups []struct {
		Commands []struct {
			Words string `json:"words"`
			Args  string `json:"args"`
			Flags []struct {
				Name string `json:"name"`
			} `json:"flags"`
		} `json:"commands"`
	}
	if err := json.Unmarshal([]byte(stdout.String()), &groups); err != nil {
		t.Fatal(err)
	}
	destructive := []string{"rollback", "backups restore", "watcher disconnect", "daemon uninstall"}
	nonReading := []string{"rollback", "restart", "stop", "start", "exec", "secure", "update", "unlock"}
	for _, group := range groups {
		for _, row := range group.Commands {
			flags := make(map[string]bool, len(row.Flags))
			for _, flag := range row.Flags {
				flags[flag.Name] = true
			}
			if (strings.HasSuffix(row.Words, " rm") || slices.Contains(destructive, row.Words)) && !flags["yes"] {
				t.Errorf("%s %s: a destructive command takes --yes", row.Words, row.Args)
			}
			if !strings.Contains(row.Words, " ") && !slices.Contains(nonReading, row.Words) && !flags["json"] {
				t.Errorf("%q %s: a reading command takes --json", row.Words, row.Args)
			}
		}
	}
}

func TestCloudLayers(t *testing.T) {
	var layers []string
	for _, path := range trackedFiles(t, "cloud/internal") {
		layer, _, _ := strings.Cut(strings.TrimPrefix(path, "cloud/internal/"), "/")
		if !slices.Contains(layers, layer) {
			layers = append(layers, layer)
		}
	}
	slices.Sort(layers)
	if want := []string{"config", "db", "handler", "middleware", "model", "routes", "service", "ui"}; !slices.Equal(layers, want) {
		t.Errorf("cloud/internal has %v, want only the layers %v", layers, want)
	}
	above := map[string][]string{
		"service": {"handler", "routes", "middleware", "ui"},
		"model":   {"handler", "routes", "middleware", "service", "db", "ui"},
		"db":      {"handler", "routes", "middleware", "service", "model", "ui"},
		"ui":      {"handler", "routes", "service", "db"},
	}
	fset := token.NewFileSet()
	for _, path := range trackedFiles(t, "cloud/internal/*.go") {
		layer, _, _ := strings.Cut(strings.TrimPrefix(path, "cloud/internal/"), "/")
		file, err := parser.ParseFile(fset, path, nil, parser.ImportsOnly)
		if err != nil {
			t.Errorf("%s: %v", path, err)
			continue
		}
		for _, imp := range file.Imports {
			importPath := strings.Trim(imp.Path.Value, "\"")
			for _, up := range above[layer] {
				if importPath == "github.com/axadrn/moin/cloud/internal/"+up || strings.HasPrefix(importPath, "github.com/axadrn/moin/cloud/internal/"+up+"/") {
					t.Errorf("%s imports %s: %s may not import %s", path, importPath, layer, up)
				}
			}
		}
	}
}

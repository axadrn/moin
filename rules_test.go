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
			if _, err := os.Stat(path); err == nil {
				paths = append(paths, path)
			}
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
	pattern := regexp.MustCompile(`(^|[^\w.-])(hub|control plane|watchers?)([^\w.-]|$)`)
	fset := token.NewFileSet()
	for _, path := range trackedFiles(t, "*.go") {
		if strings.HasSuffix(path, "_test.go") || strings.HasSuffix(path, "_templ.go") || path == "site/internal/model/compare.go" || path == "internal/daemon/upgrade.go" {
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
				t.Errorf("%s: %q is not a moin word: server, app, deploy, backup, bucket, check, daemon, moin cloud", fset.Position(lit.Pos()), match[2])
			}
			return true
		})
	}
	for _, path := range trackedFiles(t, "*.templ", "site/content/docs/*.md", "site/content/docs/**/*.md") {
		data, err := os.ReadFile(path)
		if err != nil {
			t.Errorf("%s: %v", path, err)
			continue
		}
		for i, line := range strings.Split(string(data), "\n") {
			if match := pattern.FindStringSubmatch(line); match != nil {
				t.Errorf("%s:%d: %q is not a moin word: server, app, deploy, backup, bucket, check, daemon, moin cloud", path, i+1, match[2])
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
	var things []struct {
		Name    string `json:"name"`
		Does    string `json:"does"`
		Actions []struct {
			Name  string `json:"name"`
			Args  string `json:"args"`
			Does  string `json:"does"`
			Flags []struct {
				Name string `json:"name"`
			} `json:"flags"`
		} `json:"actions"`
	}
	if err := json.Unmarshal([]byte(stdout.String()), &things); err != nil {
		t.Fatal(err)
	}
	destructive := []string{"app rollback", "backup restore", "cloud disconnect", "daemon uninstall"}
	nonReading := []string{"update", "web"}
	for _, thing := range things {
		for _, action := range thing.Actions {
			words := strings.TrimSpace(thing.Name + " " + action.Name)
			flags := make(map[string]bool, len(action.Flags))
			for _, flag := range action.Flags {
				flags[flag.Name] = true
			}
			if (strings.HasSuffix(words, " rm") || slices.Contains(destructive, words)) && !flags["yes"] {
				t.Errorf("%s %s: a destructive command takes --yes", words, action.Args)
			}
			if !strings.Contains(words, " ") && !slices.Contains(nonReading, words) && !flags["json"] {
				t.Errorf("%q %s: a reading command takes --json", words, action.Args)
			}
		}
	}
}

func TestSiteLayers(t *testing.T) {
	var layers []string
	for _, path := range trackedFiles(t, "site/internal") {
		layer, _, _ := strings.Cut(strings.TrimPrefix(path, "site/internal/"), "/")
		if !slices.Contains(layers, layer) {
			layers = append(layers, layer)
		}
	}
	slices.Sort(layers)
	if want := []string{"config", "handler", "middleware", "model", "routes", "service", "ui"}; !slices.Equal(layers, want) {
		t.Errorf("site/internal has %v, want only the layers %v", layers, want)
	}
	above := map[string][]string{
		"config":     {"routes", "middleware", "handler", "service", "model", "ui"},
		"middleware": {"routes", "handler", "service", "model", "ui"},
		"handler":    {"routes", "config"},
		"service":    {"routes", "middleware", "handler", "config", "ui"},
		"model":      {"routes", "middleware", "handler", "service", "config", "ui"},
		"ui":         {"routes", "handler", "service", "config"},
	}
	fset := token.NewFileSet()
	for _, path := range trackedFiles(t, "site/internal/*.go") {
		layer, _, _ := strings.Cut(strings.TrimPrefix(path, "site/internal/"), "/")
		file, err := parser.ParseFile(fset, path, nil, parser.ImportsOnly)
		if err != nil {
			t.Errorf("%s: %v", path, err)
			continue
		}
		for _, imp := range file.Imports {
			importPath := strings.Trim(imp.Path.Value, "\"")
			for _, up := range above[layer] {
				if importPath == "github.com/axadrn/moin/site/internal/"+up || strings.HasPrefix(importPath, "github.com/axadrn/moin/site/internal/"+up+"/") {
					t.Errorf("%s imports %s: %s may not import %s", path, importPath, layer, up)
				}
			}
		}
	}
	for _, path := range trackedFiles(t, "site/*.go") {
		file, err := parser.ParseFile(fset, path, nil, parser.ImportsOnly)
		if err != nil {
			t.Errorf("%s: %v", path, err)
			continue
		}
		for _, imp := range file.Imports {
			importPath := strings.Trim(imp.Path.Value, "\"")
			if importPath == "github.com/axadrn/moin/cloud" || strings.HasPrefix(importPath, "github.com/axadrn/moin/cloud/") ||
				importPath == "database/sql" || importPath == "modernc.org/sqlite" {
				t.Errorf("%s imports %s: site must stay stateless and independent of cloud", path, importPath)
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
		"config":     {"routes", "middleware", "handler", "service", "model", "db", "ui"},
		"middleware": {"routes", "handler", "service", "model", "db", "ui"},
		"handler":    {"routes", "middleware", "config", "db"},
		"service":    {"routes", "middleware", "handler", "config", "ui"},
		"model":      {"routes", "middleware", "handler", "service", "config", "db", "ui"},
		"db":         {"routes", "middleware", "handler", "service", "config", "model", "ui"},
		"ui":         {"routes", "middleware", "handler", "service", "config", "db"},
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

func TestWebLayers(t *testing.T) {
	var layers []string
	for _, path := range trackedFiles(t, "internal/web") {
		rest := strings.TrimPrefix(path, "internal/web/")
		if !strings.Contains(rest, "/") {
			continue
		}
		layer, _, _ := strings.Cut(rest, "/")
		if !slices.Contains(layers, layer) {
			layers = append(layers, layer)
		}
	}
	slices.Sort(layers)
	if want := []string{"handler", "middleware", "model", "routes", "service", "ui"}; !slices.Equal(layers, want) {
		t.Errorf("internal/web has %v, want only the layers %v", layers, want)
	}
	above := map[string][]string{
		"model":      {"handler", "middleware", "routes", "service", "ui"},
		"ui":         {"routes", "middleware", "handler", "service"},
		"service":    {"routes", "middleware", "handler", "ui"},
		"middleware": {"routes", "handler", "service", "ui"},
		"handler":    {"routes", "middleware"},
	}
	fset := token.NewFileSet()
	for _, path := range trackedFiles(t, "internal/web/*.go") {
		rest := strings.TrimPrefix(path, "internal/web/")
		if !strings.Contains(rest, "/") {
			continue
		}
		layer, _, _ := strings.Cut(rest, "/")
		file, err := parser.ParseFile(fset, path, nil, parser.ImportsOnly)
		if err != nil {
			t.Errorf("%s: %v", path, err)
			continue
		}
		for _, imp := range file.Imports {
			importPath := strings.Trim(imp.Path.Value, "\"")
			for _, up := range above[layer] {
				if importPath == "github.com/axadrn/moin/internal/web/"+up || strings.HasPrefix(importPath, "github.com/axadrn/moin/internal/web/"+up+"/") {
					t.Errorf("%s imports %s: %s may not import %s", path, importPath, layer, up)
				}
			}
		}
	}
}

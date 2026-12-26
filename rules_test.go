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
	"strconv"
	"strings"
	"testing"

	"github.com/axadrn/moin/internal/cli"
	"gopkg.in/yaml.v3"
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
		if path == "" {
			continue
		}
		if _, err := os.Stat(path); err != nil {
			continue
		}
		paths = append(paths, path)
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

func TestNoHardcodedSiteURLs(t *testing.T) {
	fset := token.NewFileSet()
	for _, path := range trackedFiles(t, "*.go") {
		if strings.HasPrefix(path, "internal/docsurl/") ||
			strings.HasSuffix(path, "_test.go") ||
			strings.HasSuffix(path, "_templ.go") {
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
			value := unquotedStringLit(n)
			if strings.Contains(strings.ToLower(value), "https://moin.run") {
				t.Errorf("%s: hardcoded site URL, use internal/docsurl: %q", fset.Position(n.Pos()), value)
			}
			return true
		})
	}
	for _, path := range trackedFiles(t, "*.templ") {
		data, err := os.ReadFile(path)
		if err != nil {
			t.Errorf("%s: %v", path, err)
			continue
		}
		for i, line := range strings.Split(string(data), "\n") {
			if strings.Contains(strings.ToLower(line), "https://moin.run") {
				t.Errorf("%s:%d: hardcoded site URL, use internal/docsurl", path, i+1)
			}
		}
	}
}

func TestOneWordPerThing(t *testing.T) {
	pattern := regexp.MustCompile(`(^|[^\w.-])(hub|control plane|watchers?)([^\w.-]|$)`)
	fset := token.NewFileSet()
	for _, path := range trackedFiles(t, "*.go") {
		if strings.HasSuffix(path, "_test.go") || strings.HasSuffix(path, "_templ.go") || path == "site/internal/model/compare.go" {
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
			Reads bool   `json:"reads"`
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
	rawReads := []string{"backup download"}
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
			isReading := action.Reads || (!strings.Contains(words, " ") && !slices.Contains(nonReading, words))
			if isReading && !slices.Contains(rawReads, words) && !flags["json"] {
				t.Errorf("%q %s: a reading command takes --json", words, action.Args)
			}
		}
	}
}

func checkLayers(t *testing.T, root string, wantLayers []string, above map[string][]string) {
	t.Helper()
	var layers []string
	prefix := root + "/"
	for _, path := range trackedFiles(t, root) {
		layer, _, ok := strings.Cut(strings.TrimPrefix(path, prefix), "/")
		if !ok && !strings.HasSuffix(root, "/internal") {
			continue
		}
		if !slices.Contains(layers, layer) {
			layers = append(layers, layer)
		}
	}
	slices.Sort(layers)
	if !slices.Equal(layers, wantLayers) {
		t.Errorf("%s has %v, want only the layers %v", root, layers, wantLayers)
	}
	fset := token.NewFileSet()
	importPrefix := "github.com/axadrn/moin/" + root + "/"
	for _, path := range trackedFiles(t, root+"/*.go") {
		layer, _, ok := strings.Cut(strings.TrimPrefix(path, prefix), "/")
		if !ok {
			continue
		}
		file, err := parser.ParseFile(fset, path, nil, parser.ImportsOnly)
		if err != nil {
			t.Errorf("%s: %v", path, err)
			continue
		}
		checkLayerImports(t, path, layer, importPrefix, above[layer], file.Imports)
	}
}

func checkLayerImports(t *testing.T, path, layer, importPrefix string, forbidden []string, imports []*ast.ImportSpec) {
	t.Helper()
	for _, imp := range imports {
		importPath := strings.Trim(imp.Path.Value, "\"")
		for _, up := range forbidden {
			if importPath == importPrefix+up || strings.HasPrefix(importPath, importPrefix+up+"/") {
				t.Errorf("%s imports %s: %s may not import %s", path, importPath, layer, up)
			}
		}
	}
}

func TestSiteLayers(t *testing.T) {
	checkLayers(t, "site/internal",
		[]string{"config", "handler", "middleware", "model", "routes", "service", "ui"},
		map[string][]string{
			"config":     {"routes", "middleware", "handler", "service", "model", "ui"},
			"middleware": {"routes", "handler", "service", "model", "ui"},
			"handler":    {"routes", "config"},
			"service":    {"routes", "middleware", "handler", "config", "ui"},
			"model":      {"routes", "middleware", "handler", "service", "config", "ui"},
			"ui":         {"routes", "handler", "service", "config"},
		},
	)
	fset := token.NewFileSet()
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
	checkLayers(t, "cloud/internal",
		[]string{"config", "db", "handler", "middleware", "model", "routes", "service", "ui"},
		map[string][]string{
			"config":     {"routes", "middleware", "handler", "service", "model", "db", "ui"},
			"middleware": {"routes", "handler", "service", "model", "db", "ui"},
			"handler":    {"routes", "middleware", "config", "db"},
			"service":    {"routes", "middleware", "handler", "config", "ui"},
			"model":      {"routes", "middleware", "handler", "service", "config", "db", "ui"},
			"db":         {"routes", "middleware", "handler", "service", "config", "model", "ui"},
			"ui":         {"routes", "middleware", "handler", "service", "config", "db"},
		},
	)
}

func TestWebLayers(t *testing.T) {
	checkLayers(t, "internal/web",
		[]string{"handler", "middleware", "model", "routes", "service", "ui"},
		map[string][]string{
			"model":      {"handler", "middleware", "routes", "service", "ui"},
			"ui":         {"routes", "middleware", "handler", "service"},
			"service":    {"routes", "middleware", "handler", "ui"},
			"middleware": {"routes", "handler", "service", "ui"},
			"handler":    {"routes", "middleware"},
		},
	)
}

func TestSQLiteURIsEscaped(t *testing.T) {
	fset := token.NewFileSet()
	for _, path := range trackedFiles(t, "*.go") {
		if strings.HasSuffix(path, "_test.go") || strings.HasSuffix(path, "_templ.go") {
			continue
		}
		file, err := parser.ParseFile(fset, path, nil, 0)
		if err != nil {
			t.Errorf("%s: %v", path, err)
			continue
		}
		hasSQL := importedPackageName(file, "database/sql") != "" || callsSQLOpen(file)
		urlPkg := importedPackageName(file, "net/url")
		ast.Inspect(file, func(n ast.Node) bool {
			if bin, ok := n.(*ast.BinaryExpr); hasSQL && ok && concatenatesFileURI(bin) {
				t.Errorf("%s: raw sqlite file URI concatenation, build it with url.URL", fset.Position(bin.Pos()))
				return false
			}
			if lit, ok := n.(*ast.CompositeLit); urlPkg != "" && ok && isFileURLMissingOmitHost(lit, urlPkg) {
				t.Errorf("%s: sqlite file url.URL must set OmitHost: true", fset.Position(lit.Pos()))
			}
			return true
		})
	}
}

func importedPackageName(file *ast.File, target string) string {
	for _, imp := range file.Imports {
		importPath, err := strconv.Unquote(imp.Path.Value)
		if err != nil || importPath != target {
			continue
		}
		if imp.Name == nil {
			if i := strings.LastIndex(importPath, "/"); i >= 0 {
				return importPath[i+1:]
			}
			return importPath
		}
		if imp.Name.Name == "_" || imp.Name.Name == "." {
			return ""
		}
		return imp.Name.Name
	}
	return ""
}

func callsSQLOpen(file *ast.File) bool {
	found := false
	ast.Inspect(file, func(n ast.Node) bool {
		if found {
			return false
		}
		call, ok := n.(*ast.CallExpr)
		if !ok {
			return true
		}
		sel, ok := call.Fun.(*ast.SelectorExpr)
		if !ok || sel.Sel.Name != "Open" {
			return true
		}
		pkg, ok := sel.X.(*ast.Ident)
		if ok && pkg.Name == "sql" {
			found = true
			return false
		}
		return true
	})
	return found
}

func isFileURLMissingOmitHost(lit *ast.CompositeLit, urlPkg string) bool {
	sel, ok := lit.Type.(*ast.SelectorExpr)
	if !ok || sel.Sel.Name != "URL" {
		return false
	}
	pkg, ok := sel.X.(*ast.Ident)
	if !ok || pkg.Name != urlPkg {
		return false
	}
	fileScheme := false
	omitHost := false
	for _, elt := range lit.Elts {
		kv, ok := elt.(*ast.KeyValueExpr)
		if !ok {
			continue
		}
		key, ok := kv.Key.(*ast.Ident)
		if !ok {
			continue
		}
		if key.Name == "Scheme" && strings.EqualFold(unquotedStringLit(kv.Value), "file") {
			fileScheme = true
		}
		ident, ok := kv.Value.(*ast.Ident)
		if key.Name == "OmitHost" && ok && ident.Name == "true" {
			omitHost = true
		}
	}
	return fileScheme && !omitHost
}

func unquotedStringLit(n ast.Node) string {
	lit, ok := n.(*ast.BasicLit)
	if !ok || lit.Kind != token.STRING {
		return ""
	}
	value, err := strconv.Unquote(lit.Value)
	if err != nil {
		return ""
	}
	return value
}

func concatenatesFileURI(expr ast.Expr) bool {
	bin, ok := expr.(*ast.BinaryExpr)
	if !ok || bin.Op != token.ADD {
		return false
	}
	return addChainHasFilePrefix(bin)
}

func addChainHasFilePrefix(expr ast.Expr) bool {
	switch node := expr.(type) {
	case *ast.ParenExpr:
		return addChainHasFilePrefix(node.X)
	case *ast.BinaryExpr:
		if node.Op != token.ADD {
			return false
		}
		return addChainHasFilePrefix(node.X) || addChainHasFilePrefix(node.Y)
	case *ast.BasicLit:
		return strings.HasPrefix(strings.ToLower(unquotedStringLit(node)), "file:")
	default:
		return false
	}
}

func TestNoQueryOnlyWithVacuumInto(t *testing.T) {
	for _, path := range trackedFiles(t, "*.go") {
		if path == "rules_test.go" || strings.HasSuffix(path, "_templ.go") {
			continue
		}
		data, err := os.ReadFile(path)
		if err != nil {
			t.Errorf("%s: %v", path, err)
			continue
		}
		text := strings.ToLower(string(data))
		if strings.Contains(text, "query_only") && strings.Contains(text, "vacuum into") {
			t.Errorf("%s: combines query_only with VACUUM INTO, which fails with SQLITE_READONLY", path)
		}
	}
}

func TestFlatControlFlow(t *testing.T) {
	fset := token.NewFileSet()
	for _, path := range trackedFiles(t, "*.go") {
		if strings.HasSuffix(path, "_test.go") || strings.HasSuffix(path, "_templ.go") {
			continue
		}
		file, err := parser.ParseFile(fset, path, nil, 0)
		if err != nil {
			t.Errorf("%s: %v", path, err)
			continue
		}
		checkControlDepth(file, 0, func(pos token.Pos, depth int) {
			t.Errorf("%s: control flow nested %d levels deep (max 3)", fset.Position(pos), depth)
		})
	}
}

func checkControlDepth(root ast.Node, depth int, report func(token.Pos, int)) {
	if root == nil {
		return
	}
	ast.Inspect(root, func(node ast.Node) bool {
		if node == nil || node == root {
			return true
		}
		switch s := node.(type) {
		case *ast.IfStmt:
			checkIfDepth(s, depth, report)
			return false
		case *ast.ForStmt, *ast.RangeStmt, *ast.SwitchStmt, *ast.TypeSwitchStmt, *ast.SelectStmt:
			next := depth + 1
			if next >= 4 {
				report(node.Pos(), next)
				return false
			}
			checkControlDepth(node, next, report)
			return false
		}
		return true
	})
}

func checkIfDepth(s *ast.IfStmt, depth int, report func(token.Pos, int)) {
	next := depth + 1
	if next >= 4 {
		report(s.Pos(), next)
		return
	}
	checkControlDepth(s.Init, depth, report)
	checkControlDepth(s.Cond, depth, report)
	checkControlDepth(s.Body, next, report)
	if elseIf, ok := s.Else.(*ast.IfStmt); ok {
		checkIfDepth(elseIf, depth, report)
		return
	}
	checkControlDepth(s.Else, next, report)
}

func TestNoPythonHeredocStdinCollision(t *testing.T) {
	for _, path := range trackedFiles(t, "scripts/*.sh", "scripts/**/*.sh") {
		data, err := os.ReadFile(path)
		if err != nil {
			t.Errorf("%s: %v", path, err)
			continue
		}
		checkPythonHeredocCollision(t, path, string(data))
	}
}

func checkPythonHeredocCollision(t *testing.T, path, text string) {
	t.Helper()
	heredoc := regexp.MustCompile(`\bpython3\s+-\s+<<-?`)
	singlePipe := regexp.MustCompile(`(^|[^|])\|([^|]|$)`)
	for i, line := range strings.Split(text, "\n") {
		loc := heredoc.FindStringIndex(line)
		if loc == nil {
			continue
		}
		before, after := line[:loc[0]], line[loc[1]:]
		if singlePipe.MatchString(before) || strings.Contains(before, "<<<") || strings.Contains(after, "<<<") {
			t.Errorf("%s:%d: python3 - << collides with stdin (pipe or <<<); use python3 <(cat <<'PY' ... PY)", path, i+1)
		}
	}
}

func TestNoEmDashes(t *testing.T) {
	paths := trackedFiles(t,
		"site/content/docs/*.md",
		"site/content/docs/**/*.md",
		"site/content/changelog.md",
		"site/internal/ui/*.templ",
		"site/internal/ui/**/*.templ",
		"internal/web/ui/*.templ",
		"internal/web/ui/**/*.templ",
		"cloud/internal/ui/*.templ",
		"cloud/internal/ui/**/*.templ",
		"internal/tui/*.go",
	)
	for _, path := range paths {
		checkNoEmDashes(t, path)
	}
}

func checkNoEmDashes(t *testing.T, path string) {
	t.Helper()
	data, err := os.ReadFile(path)
	if err != nil {
		t.Errorf("%s: %v", path, err)
		return
	}
	for i, line := range strings.Split(string(data), "\n") {
		if strings.ContainsRune(line, '\u2014') {
			t.Errorf("%s:%d: em-dash is forbidden in docs and UI copy", path, i+1)
		}
	}
}

func TestDocsTOCStaysShort(t *testing.T) {
	paths := trackedFiles(t, "site/content/docs/*.md", "site/content/docs/**/*.md")
	for _, path := range paths {
		if count := countDocH2Headings(t, path); count > 8 {
			t.Errorf("%s: has %d ## headings (max 8)", path, count)
		}
	}
}

func countDocH2Headings(t *testing.T, path string) int {
	t.Helper()
	data, err := os.ReadFile(path)
	if err != nil {
		t.Errorf("%s: %v", path, err)
		return 0
	}
	inFence := false
	count := 0
	for _, line := range strings.Split(string(data), "\n") {
		trimmed := strings.TrimSpace(line)
		if strings.HasPrefix(trimmed, "```") || strings.HasPrefix(trimmed, "~~~") {
			inFence = !inFence
			continue
		}
		if !inFence && strings.HasPrefix(line, "## ") {
			count++
		}
	}
	return count
}

func TestCatalogNoPublishedHostPorts(t *testing.T) {
	paths := trackedFiles(t, "catalog/*/compose.yml")
	if len(paths) == 0 {
		t.Fatal("no catalog compose files found")
	}
	for _, path := range paths {
		checkNoPublishedHostPorts(t, path)
	}
}

func checkNoPublishedHostPorts(t *testing.T, path string) {
	t.Helper()
	data, err := os.ReadFile(path)
	if err != nil {
		t.Errorf("%s: %v", path, err)
		return
	}
	var compose struct {
		Services map[string]struct {
			Ports []any `yaml:"ports"`
		} `yaml:"services"`
	}
	if err := yaml.Unmarshal(data, &compose); err != nil {
		t.Errorf("%s: %v", path, err)
		return
	}
	for name, service := range compose.Services {
		if len(service.Ports) > 0 {
			t.Errorf("%s: service %s publishes host ports; use expose instead", path, name)
		}
	}
}

func TestNoSleepInTests(t *testing.T) {
	allowed := map[string]bool{
		"internal/daemon/backup_docker_test.go:backupNow":                                   true,
		"internal/daemon/backup_docker_test.go:testBackupPostgres":                          true,
		"internal/daemon/backup_mysql_docker_test.go:testBackupMySQL":                       true,
		"internal/daemon/leak_docker_test.go:answers":                                       true,
		"internal/daemon/password_docker_test.go:TestAppPassword":                           true,
		"internal/daemon/sql_docker_test.go:testSQL":                                        true,
		"internal/runner/process_test.go:TestProcessCancelKillsProcessGroup":                true,
		"internal/runner/process_test.go:TestProcessSlowConsumerReceivesFinalLineAfterExit": true,
		"internal/runner/process_test.go:TestProcessWorkDoesNotLeakGoroutines":              true,
		"internal/runner/process_test.go:TestRunnerHelperProcess":                           true,
		"internal/web/service/runner_test.go:TestWebServiceHelperProcess":                   true,
	}
	used := make(map[string]bool, len(allowed))
	fset := token.NewFileSet()
	for _, path := range trackedFiles(t, "*_test.go") {
		checkNoSleepInFile(t, fset, path, allowed, used)
	}
	for key := range allowed {
		if !used[key] {
			t.Errorf("%s: allowlisted in TestNoSleepInTests but no longer calls time.Sleep", key)
		}
	}
}

func checkNoSleepInFile(t *testing.T, fset *token.FileSet, path string, allowed, used map[string]bool) {
	t.Helper()
	file, err := parser.ParseFile(fset, path, nil, 0)
	if err != nil {
		t.Errorf("%s: %v", path, err)
		return
	}
	timePkg := importedPackageName(file, "time")
	if timePkg == "" {
		return
	}
	for _, decl := range file.Decls {
		funcName := "<top>"
		if fn, ok := decl.(*ast.FuncDecl); ok {
			funcName = fn.Name.Name
		}
		key := path + ":" + funcName
		ast.Inspect(decl, func(n ast.Node) bool {
			if !isTimeSleepRef(n, timePkg) {
				return true
			}
			if allowed[key] {
				used[key] = true
				return true
			}
			t.Errorf("%s: %s calls time.Sleep; wait on a channel, pipe, or readiness check instead", fset.Position(n.Pos()), key)
			return true
		})
	}
}

func isTimeSleepRef(n ast.Node, timePkg string) bool {
	sel, ok := n.(*ast.SelectorExpr)
	if !ok || sel.Sel.Name != "Sleep" {
		return false
	}
	pkg, ok := sel.X.(*ast.Ident)
	return ok && pkg.Name == timePkg
}

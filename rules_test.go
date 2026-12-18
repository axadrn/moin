package moin

import (
	"go/parser"
	"go/token"
	"os/exec"
	"strings"
	"testing"
)

func TestNoComments(t *testing.T) {
	out, err := exec.Command("git", "ls-files", "-z", "--", "*.go").Output()
	if err != nil {
		t.Fatal(err)
	}
	fset := token.NewFileSet()
	for _, path := range strings.Split(string(out), "\x00") {
		if path == "" || strings.HasSuffix(path, "_templ.go") {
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

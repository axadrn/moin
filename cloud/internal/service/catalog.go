package service

import (
	"errors"
	"fmt"
	"html/template"
	"io/fs"
	"path"
	"regexp"
	"slices"
	"strings"

	catalogfiles "github.com/axadrn/moin/catalog"
	"github.com/axadrn/moin/cloud/internal/model"
)

var (
	slugPattern  = regexp.MustCompile(`^[a-z0-9]([a-z0-9-]{0,40}[a-z0-9])?$`)
	imagePattern = regexp.MustCompile(`^[a-z0-9.-]+(:[0-9]+)?(/[a-z0-9._-]+)+$|^[a-z0-9._-]+(/[a-z0-9._-]+)*$`)
)

func LoadCatalog(files fs.FS) ([]model.CatalogEntry, error) {
	folders, err := fs.ReadDir(files, ".")
	if err != nil {
		return nil, err
	}
	parser := NewParser()
	var entries []model.CatalogEntry
	for _, folder := range folders {
		if !folder.IsDir() {
			continue
		}
		entry, err := loadEntry(parser, files, folder.Name(), folder.Name())
		if err != nil {
			return nil, fmt.Errorf("catalog %s: %w", folder.Name(), err)
		}
		entries = append(entries, entry)
	}
	slices.SortFunc(entries, func(a, b model.CatalogEntry) int {
		return strings.Compare(strings.ToLower(a.Name), strings.ToLower(b.Name))
	})
	return entries, nil
}

func loadEntry(parser *Parser, files fs.FS, dir, slug string) (model.CatalogEntry, error) {
	if !slugPattern.MatchString(slug) {
		return model.CatalogEntry{}, errors.New("the folder name is not a slug: lowercase letters, digits and dashes")
	}
	source, err := fs.ReadFile(files, path.Join(dir, "app.md"))
	if err != nil {
		return model.CatalogEntry{}, err
	}
	body, meta, err := parser.ParseWithFrontmatter(source)
	if err != nil {
		return model.CatalogEntry{}, err
	}
	text := func(key string) string {
		value, _ := meta[key].(string)
		return strings.TrimSpace(value)
	}
	entry := model.CatalogEntry{
		Slug: slug, Name: text("name"), Pitch: text("pitch"), Category: text("category"),
		Website: text("website"), Source: text("source"), License: text("license"),
		Image: text("image"), Database: text("database"), Login: text("login"),
		Body: template.HTML(body),
	}
	entry.Compose, err = fs.ReadFile(files, path.Join(dir, "compose.yml"))
	if err != nil {
		return model.CatalogEntry{}, err
	}
	for _, logo := range []struct{ file, kind string }{{"logo.svg", "image/svg+xml"}, {"logo.png", "image/png"}} {
		body, err := fs.ReadFile(files, path.Join(dir, logo.file))
		if errors.Is(err, fs.ErrNotExist) {
			continue
		}
		if err != nil {
			return model.CatalogEntry{}, err
		}
		entry.Logo, entry.LogoType = body, logo.kind
		break
	}
	return entry, validateEntry(entry)
}

func validateEntry(e model.CatalogEntry) error {
	switch {
	case e.Name == "" || e.Pitch == "":
		return errors.New("name and pitch are required")
	case !slices.Contains(model.CatalogCategories, e.Category):
		return fmt.Errorf("category %q is none of %s", e.Category, strings.Join(model.CatalogCategories, ", "))
	case !imagePattern.MatchString(e.Image):
		return fmt.Errorf("image %q is not an image without a tag", e.Image)
	case !strings.Contains(string(e.Compose), e.Image+":${"+catalogfiles.VersionVar+"}"):
		return fmt.Errorf("compose.yml must run %s:${%s}", e.Image, catalogfiles.VersionVar)
	case e.Database != "" && e.DatabaseName() == "":
		return errors.New("database is postgres, sqlite, mysql, mongodb, clickhouse or empty")
	case !strings.HasPrefix(e.Website, "https://"):
		return errors.New("website must be an https:// link")
	}
	return nil
}

func SimilarEntries(entries []model.CatalogEntry, e model.CatalogEntry, n int) []model.CatalogEntry {
	var similar []model.CatalogEntry
	for _, other := range entries {
		if other.Category == e.Category && other.Slug != e.Slug && len(similar) < n {
			similar = append(similar, other)
		}
	}
	return similar
}

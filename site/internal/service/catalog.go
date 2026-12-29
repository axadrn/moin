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
	"github.com/axadrn/moin/protocol"
	"github.com/axadrn/moin/site/internal/model"
)

var imagePattern = regexp.MustCompile(`^[a-z0-9.-]+(:[0-9]+)?(/[a-z0-9._-]+)+$|^[a-z0-9._-]+(/[a-z0-9._-]+)*$`)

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
		entry, err := loadEntry(parser, files, folder.Name())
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

func loadEntry(parser *Parser, files fs.FS, slug string) (model.CatalogEntry, error) {
	if err := protocol.CheckName(slug); err != nil {
		return model.CatalogEntry{}, err
	}
	source, err := fs.ReadFile(files, path.Join(slug, "app.md"))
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
	entry.Compose, err = fs.ReadFile(files, path.Join(slug, "compose.yml"))
	if err != nil {
		return model.CatalogEntry{}, err
	}
	if logo, err := fs.ReadFile(files, path.Join(slug, "logo.svg")); err == nil {
		entry.Logo, entry.LogoType = logo, "image/svg+xml"
	} else if !errors.Is(err, fs.ErrNotExist) {
		return model.CatalogEntry{}, err
	}
	return entry, validateEntry(entry)
}

func validateEntry(e model.CatalogEntry) error {
	switch {
	case e.Name == "" || e.Pitch == "":
		return errors.New("name and pitch are required")
	case !slices.Contains(catalogfiles.Categories, e.Category):
		return fmt.Errorf("category %q is none of %s", e.Category, strings.Join(catalogfiles.Categories, ", "))
	case !imagePattern.MatchString(e.Image):
		return fmt.Errorf("image %q is not an image without a tag", e.Image)
	case !runsImage(e.Compose, e.Image):
		return fmt.Errorf("compose.yml must run %s:${VERSION:-<tag>} with a default tag", e.Image)
	case e.Database != "" && e.DatabaseName() == "":
		return errors.New("database is postgres, sqlite, mysql, mongodb, clickhouse or empty")
	case !strings.HasPrefix(e.Website, "https://"):
		return errors.New("website must be an https:// link")
	}
	return nil
}

func runsImage(compose []byte, image string) bool {
	return regexp.MustCompile(regexp.QuoteMeta(image) + `:\$\{VERSION:-[A-Za-z0-9_][A-Za-z0-9_.-]*\}`).Match(compose)
}

func SimilarEntries(entries []model.CatalogEntry, e model.CatalogEntry, limit int) []model.CatalogEntry {
	similar := slices.DeleteFunc(slices.Clone(entries), func(other model.CatalogEntry) bool {
		return other.Category != e.Category || other.Slug == e.Slug
	})
	return similar[:min(len(similar), limit)]
}

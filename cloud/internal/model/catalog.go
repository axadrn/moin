package model

import "html/template"

type CatalogEntry struct {
	Slug     string
	Name     string
	Pitch    string
	Category string
	Website  string
	Source   string
	License  string
	Image    string
	Database string
	Login    string
	Body     template.HTML
	Compose  []byte
	Logo     []byte
	LogoType string
}

var CatalogCategories = []string{"AI", "Analytics", "Automation", "Monitoring", "Communication", "Websites", "Productivity", "Documents", "Reading", "Developer tools", "Security", "Marketing", "Finance", "Media"}

var databaseNames = map[string]string{
	"postgres": "Postgres", "sqlite": "SQLite",
	"mysql": "MySQL", "mongodb": "MongoDB", "clickhouse": "ClickHouse",
}

func (e CatalogEntry) BackedUp() bool { return e.Database != "" }

func (e CatalogEntry) DatabaseName() string { return databaseNames[e.Database] }

package protocol

type Detected struct {
	Kind           string              `json:"kind"`
	Builder        string              `json:"builder,omitempty"`
	Manifest       string              `json:"manifest,omitempty"`
	File           string              `json:"file,omitempty"`
	Image          string              `json:"image,omitempty"`
	Volumes        []string            `json:"volumes,omitempty"`
	Domains        []string            `json:"domains,omitempty"`
	ServiceDomains map[string][]string `json:"service_domains,omitempty"`
	Instant        string              `json:"instant,omitempty"`
	Service        string              `json:"service"`
	Port           int                 `json:"port"`
	Databases      []Database          `json:"databases"`
	NoBackup       []Database          `json:"no_backup,omitempty"`
}

type Database struct {
	Path       string `json:"path"`
	HostPath   string `json:"host_path"`
	HostFolder string `json:"host_folder,omitempty"`
	Kind       string `json:"kind,omitempty"`
	Service    string `json:"service,omitempty"`
	Name       string `json:"name,omitempty"`
}

const (
	DatabaseSQLite     = ""
	DatabasePostgres   = "postgres"
	DatabaseMySQL      = "mysql"
	DatabaseMongo      = "mongo"
	DatabaseClickHouse = "clickhouse"
	DatabaseFiles      = "files"
)

func (d Database) Postgres() bool { return d.Kind == DatabasePostgres }

func (d Database) MySQL() bool { return d.Kind == DatabaseMySQL }

func ServiceKey(kind, service string) string { return kind + "-" + service }

func (d Database) Engine() string {
	switch d.Kind {
	case DatabaseSQLite:
		return "SQLite"
	case DatabasePostgres:
		return "Postgres"
	case DatabaseMySQL:
		return "MySQL"
	case DatabaseMongo:
		return "MongoDB"
	case DatabaseClickHouse:
		return "ClickHouse"
	case DatabaseFiles:
		return "Files"
	}
	return ""
}

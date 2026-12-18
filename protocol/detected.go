package protocol

type Detected struct {
	Kind           string              `json:"kind"`
	Builder        string              `json:"builder,omitempty"`
	Image          string              `json:"image,omitempty"`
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

const DatabasePostgres = "postgres"

func (d Database) Postgres() bool { return d.Kind == DatabasePostgres }

func PostgresKey(service string) string { return "postgres-" + service }

const DatabaseMySQL = "mysql"

func (d Database) MySQL() bool { return d.Kind == DatabaseMySQL }

func MySQLKey(service string) string { return "mysql-" + service }

const (
	DatabaseSQLite     = ""
	DatabaseMongo      = "mongo"
	DatabaseClickHouse = "clickhouse"
)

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
	}
	return ""
}

func (d Database) BackedUp() bool {
	switch d.Kind {
	case DatabaseSQLite, DatabasePostgres, DatabaseMySQL, DatabaseMongo, DatabaseClickHouse:
		return true
	}
	return false
}

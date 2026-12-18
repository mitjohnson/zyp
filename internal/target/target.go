package target

type Kind string

const (
	KindFile     Kind = "file"
	KindSQLite   Kind = "sqlite"
	KindPostgres Kind = "postgres"
)

type Target struct {
	Name       string
	Kind       Kind
	Source     string
	Repository string
	Compress   bool
	Provider   string
	Options    map[string]string `json:"Options,omitempty"`

	// Provider specific metadata, ex. docker container ID
	Meta map[string]string `json:"Meta,omitempty"`
}

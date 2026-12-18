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

// ID is the target's storage name. Providers are part of it, so they can't clash.
func (t Target) ID() string {
	return t.Name + "@" + t.Provider
}

package target

import (
	"fmt"
	"path/filepath"
	"strings"
)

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
	// Root is the host directory Source must stay inside once symlinks are followed.
	Root    string            `json:"Root,omitempty"`
	Options map[string]string `json:"Options,omitempty"`

	// Provider specific metadata, ex. docker container ID
	Meta map[string]string `json:"Meta,omitempty"`
}

// ID is the target's storage name. Providers are part of it, so they can't clash.
func (t Target) ID() string {
	return t.Name + "@" + t.Provider
}

// ResolveIn follows the symlinks in path, and errors if the result leaves root.
func ResolveIn(path, root string) (string, error) {
	resolved, err := filepath.EvalSymlinks(path)
	if err != nil {
		return "", err
	}
	if root == "" {
		return resolved, nil
	}

	resolvedRoot, err := filepath.EvalSymlinks(root)
	if err != nil {
		return "", err
	}
	rel, err := filepath.Rel(resolvedRoot, resolved)
	if err != nil || rel == ".." || strings.HasPrefix(rel, ".."+string(filepath.Separator)) {
		return "", fmt.Errorf("%s resolves to %s, outside %s", path, resolved, root)
	}
	return resolved, nil
}

package collector

import (
	"context"
	"zyp/internal/provider"
	"zyp/internal/target"
	"zyp/internal/workdir"
)

type Dump struct {
	Target target.Target
	Path   string
}

type Collector interface {
	Collect(ctx context.Context, t target.Target, wd *workdir.WorkDir) (Dump, error)
}

type Constructor func(providers []provider.Provider) Collector

var registry = map[target.Kind]Constructor{}

func Register(kind target.Kind, schema target.KindSchema, constructor Constructor) {
	target.RegisterKind(kind, schema)
	registry[kind] = constructor
}

func Registered() map[target.Kind]Constructor {
	return registry
}

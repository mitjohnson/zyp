package file

import (
	"context"
	"fmt"
	"os"
	"zyp/internal/collector"
	"zyp/internal/provider"
	"zyp/internal/target"
	"zyp/internal/workdir"
)

type Collector struct{}

func init() {
	collector.Register(target.KindFile, target.KindSchema{SourceKey: "file-path", SourceType: target.SourcePath}, func(_ []provider.Provider) collector.Collector {
		return &Collector{}
	})
}

func (s *Collector) Collect(_ context.Context, t target.Target, _ *workdir.WorkDir) (collector.Dump, error) {
	if t.Kind != target.KindFile {
		return collector.Dump{}, fmt.Errorf("invalid target kind: %s", t.Kind)
	}

	resolved, err := target.ResolveIn(t.Source, t.Root)
	if err != nil {
		return collector.Dump{}, fmt.Errorf("resolve %s: %w", t.Source, err)
	}
	file, statErr := os.Stat(resolved)
	if statErr != nil {
		return collector.Dump{}, fmt.Errorf("stat %s: %w", t.Source, statErr)
	}

	if !file.IsDir() && !file.Mode().IsRegular() {
		return collector.Dump{}, fmt.Errorf("%s is not a regular file or directory", t.Source)
	}

	return collector.Dump{Target: t, Path: t.Source}, nil
}

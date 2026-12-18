package app

import (
	"context"
	"errors"
	"fmt"
	"testing"

	"zyp/internal/collector"
	"zyp/internal/provider"
	"zyp/internal/target"
	"zyp/internal/workdir"
)

// cancellingCollector records each target it's asked to collect, and
// cancels the run when it reaches cancelOn, failing the way a tool does
// when its context ends.
type cancellingCollector struct {
	calls    *[]string
	cancelOn string
	cancel   context.CancelCauseFunc
	cause    error
}

func (c cancellingCollector) Collect(ctx context.Context, t target.Target, _ *workdir.WorkDir) (collector.Dump, error) {
	*c.calls = append(*c.calls, t.Name)
	if t.Name == c.cancelOn {
		c.cancel(c.cause)
		return collector.Dump{}, fmt.Errorf("collect %s: %w", t.Name, ctx.Err())
	}
	return collector.Dump{Target: t, Path: "/scratch/" + t.Name}, nil
}

const testKind target.Kind = "cancel-test"

// Kinds can only be registered once, so each test swaps in its own collector.
var currentCollector cancellingCollector

func init() {
	collector.Register(testKind, target.KindSchema{SourceKey: "path", SourceType: target.SourcePath}, func([]provider.Provider) collector.Collector { return currentCollector })
}

func TestCollectDumpsCancellation(t *testing.T) {
	errStop := errors.New("stop requested")
	targets := []target.Target{
		{Name: "first", Kind: testKind},
		{Name: "second", Kind: testKind},
		{Name: "third", Kind: testKind},
	}

	t.Run("already cancelled: no collector runs", func(t *testing.T) {
		var calls []string
		ctx, cancel := context.WithCancelCause(context.Background())
		cancel(errStop)
		currentCollector = cancellingCollector{calls: &calls, cancel: cancel}

		dumps, err := collectDumps(ctx, targets, nil, nil)

		if len(calls) != 0 {
			t.Errorf("collectors called for %v, want none", calls)
		}
		if len(dumps) != 0 || err != nil {
			t.Errorf("collectDumps() = %v, %v; want no dumps and no per-target errors", dumps, err)
		}
	})

	t.Run("cancelled mid-run: later targets are skipped, nothing logged per target", func(t *testing.T) {
		var calls []string
		ctx, cancel := context.WithCancelCause(context.Background())
		defer cancel(nil)
		currentCollector = cancellingCollector{calls: &calls, cancelOn: "second", cancel: cancel, cause: errStop}

		dumps, err := collectDumps(ctx, targets, nil, nil)

		if want := []string{"first", "second"}; fmt.Sprint(calls) != fmt.Sprint(want) {
			t.Errorf("collected %v, want %v (third must not start)", calls, want)
		}
		if len(dumps) != 1 || dumps[0].Target.Name != "first" {
			t.Errorf("dumps = %v, want only first", dumps)
		}
		if err != nil {
			t.Errorf("collectDumps() error = %v, want nil: the cancellation is reported once by Run", err)
		}
		if cause := context.Cause(ctx); !errors.Is(cause, errStop) {
			t.Errorf("context.Cause = %v, want %v", cause, errStop)
		}
	})
}

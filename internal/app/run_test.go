package app

import (
	"context"
	"errors"
	"testing"

	"zyp/internal/provider"
	"zyp/internal/target"
)

type fakeProvider struct {
	name    string
	targets []target.Target
	err     error
}

func (f fakeProvider) Name() string { return f.name }

func (f fakeProvider) Discover(context.Context) ([]target.Target, error) {
	return f.targets, f.err
}

func (f fakeProvider) HealthCheck(context.Context) error { return nil }

func TestDiscoverAllTargets(t *testing.T) {
	errA := errors.New("container a: bad label")
	errB := errors.New("container b: bad label")
	valid := []target.Target{{Name: "good", Kind: target.KindSQLite}}

	t.Run("joined errors are split per container and valid targets are kept", func(t *testing.T) {
		p := fakeProvider{name: "docker", targets: valid, err: errors.Join(errA, errB)}

		results, err := DiscoverAllTargets(context.Background(), []provider.Provider{p})

		if err == nil {
			t.Fatal("err = nil, want an error")
		}
		if got := len(flattenErrors(err)); got != 2 {
			t.Errorf("flattened error count = %d, want 2", got)
		}
		if !errors.Is(err, errA) || !errors.Is(err, errB) {
			t.Errorf("err = %v, want both original errors reachable", err)
		}
		for _, e := range flattenErrors(err) {
			want := "discover docker: "
			if got := e.Error(); len(got) < len(want) || got[:len(want)] != want {
				t.Errorf("error %q missing %q prefix", got, want)
			}
		}
		if got := results["docker"]; len(got) != 1 || got[0].Name != "good" {
			t.Errorf("results[docker] = %+v, want the valid target", got)
		}
	})

	t.Run("no errors returns nil", func(t *testing.T) {
		p := fakeProvider{name: "docker", targets: valid}

		results, err := DiscoverAllTargets(context.Background(), []provider.Provider{p})

		if err != nil {
			t.Errorf("err = %v, want nil", err)
		}
		if len(results["docker"]) != 1 {
			t.Errorf("results[docker] = %+v, want 1 target", results["docker"])
		}
	})
}

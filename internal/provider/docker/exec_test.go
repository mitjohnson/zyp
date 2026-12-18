package docker

import (
	"context"
	"errors"
	"strings"
	"testing"
	"time"

	"zyp/internal/target"
)

var execTarget = target.Target{Name: "app-db", Meta: map[string]string{"docker.containerID": "container-id"}}

func TestExec(t *testing.T) {
	errBoom := errors.New("boom")

	tests := []struct {
		name          string
		fake          fakeContainerLister
		noContainer   bool
		wantStdout    string
		wantErrIs     error
		wantErrSubstr string
	}{
		{
			name:       "streams stdout to the writer and keeps stderr out of it",
			fake:       fakeContainerLister{execStdout: "-- dump line 1\n-- dump line 2\n", execStderr: "pg_dump: warning\n"},
			wantStdout: "-- dump line 1\n-- dump line 2\n",
		},
		{
			name:          "non-zero exit code errors with stderr",
			fake:          fakeContainerLister{execStdout: "partial", execStderr: "pg_dump: connection refused", execExitCode: 1},
			wantStdout:    "partial",
			wantErrSubstr: "exited 1: pg_dump: connection refused",
		},
		{
			name:          "target without a container errors before exec",
			noContainer:   true,
			wantErrSubstr: "no container",
		},
		{
			name:      "create error is wrapped",
			fake:      fakeContainerLister{createErr: errBoom},
			wantErrIs: errBoom,
		},
		{
			name:      "attach error is wrapped",
			fake:      fakeContainerLister{attachErr: errBoom},
			wantErrIs: errBoom,
		},
		{
			name:       "inspect error is wrapped",
			fake:       fakeContainerLister{execStdout: "out", inspectErr: errBoom},
			wantStdout: "out",
			wantErrIs:  errBoom,
		},
	}

	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			p := &Provider{cli: &test.fake}
			tgt := execTarget
			if test.noContainer {
				tgt = target.Target{Name: "app-db"}
			}

			var stdout strings.Builder
			err := p.Exec(context.Background(), tgt, []string{"pg_dump", "db"}, nil, &stdout)

			wantErr := test.wantErrIs != nil || test.wantErrSubstr != ""
			if (err != nil) != wantErr {
				t.Fatalf("Exec() error = %v, wantErr %v", err, wantErr)
			}
			if test.wantErrIs != nil && !errors.Is(err, test.wantErrIs) {
				t.Errorf("Exec() error = %v, want it to wrap %v", err, test.wantErrIs)
			}
			if test.wantErrSubstr != "" && !strings.Contains(err.Error(), test.wantErrSubstr) {
				t.Errorf("Exec() error = %v, want it to contain %q", err, test.wantErrSubstr)
			}
			if stdout.String() != test.wantStdout {
				t.Errorf("stdout = %q, want %q", stdout.String(), test.wantStdout)
			}
		})
	}
}

func TestExecStopsWhenCancelled(t *testing.T) {
	errStop := errors.New("stop requested")
	ctx, cancel := context.WithCancelCause(context.Background())
	time.AfterFunc(50*time.Millisecond, func() { cancel(errStop) })

	p := &Provider{cli: &fakeContainerLister{execHang: true}}

	done := make(chan error, 1)
	go func() {
		var stdout strings.Builder
		done <- p.Exec(ctx, execTarget, []string{"pg_dump", "db"}, nil, &stdout)
	}()

	select {
	case err := <-done:
		if !errors.Is(err, errStop) {
			t.Errorf("Exec() error = %v, want it to wrap the cancellation cause %v", err, errStop)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("Exec() didn't return after its context was cancelled")
	}
}

package app

import (
	"errors"
	"fmt"
	"testing"
)

func TestReported(t *testing.T) {
	if err := Reported("backup", nil); err != nil {
		t.Errorf("Reported(nil) = %v, want nil", err)
	}

	errA := errors.New("a")
	errB := errors.New("b")
	errC := errors.New("c")

	tests := []struct {
		name    string
		err     error
		wantMsg string
	}{
		{
			name:    "single error",
			err:     errA,
			wantMsg: "backup finished with 1 error (logged above)",
		},
		{
			name:    "nested joins are counted per error",
			err:     errors.Join(errA, errors.Join(errB, fmt.Errorf("wrapped: %w", errC)), nil),
			wantMsg: "backup finished with 3 errors (logged above)",
		},
	}

	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			got := Reported("backup", test.err)
			if got.Error() != test.wantMsg {
				t.Errorf("Error() = %q, want %q", got.Error(), test.wantMsg)
			}
			if !errors.Is(got, errA) {
				t.Errorf("errors.Is(got, errA) = false, want the logged errors to stay reachable")
			}
		})
	}
}

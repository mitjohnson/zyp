package target

import "testing"

func TestTargetID(t *testing.T) {
	tests := []struct {
		name   string
		target Target
		want   string
	}{
		{name: "docker target", target: Target{Name: "app-db", Provider: "docker"}, want: "app-db@docker"},
		{name: "same name from another provider", target: Target{Name: "app-db", Provider: "file"}, want: "app-db@file"},
	}

	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			if got := test.target.ID(); got != test.want {
				t.Errorf("ID() = %q, want %q", got, test.want)
			}
		})
	}
}

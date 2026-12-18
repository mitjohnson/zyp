package target

import (
	"errors"
	"reflect"
	"testing"
)

const (
	testPathKind Kind = "test-path"
	testURIKind  Kind = "test-uri"
)

func init() {
	RegisterKind(testPathKind, KindSchema{SourceKey: "file-path", SourceType: SourcePath})
	RegisterKind(testURIKind, KindSchema{
		SourceKey:  "uri",
		SourceType: SourceURI,
		Keys:       []string{"token"},
		Validate: func(_ string, options map[string]string) error {
			if options["token"] == "bad" {
				return errors.New("token is bad")
			}
			return nil
		},
	})
}

func TestParseSpec(t *testing.T) {
	tests := []struct {
		name       string
		values     map[string]string
		want       Spec
		wantErrMsg string
	}{
		{
			name: "common keys and the source",
			values: map[string]string{
				"kind": "test-path", "name": "app-db", "repository": "offsite",
				"compress": "true", "file-path": "/srv/app/app.db",
			},
			want: Spec{Kind: testPathKind, Name: "app-db", Repository: "offsite", Compress: true, Source: "/srv/app/app.db"},
		},
		{
			name:   "kind options go in Options, the source doesn't",
			values: map[string]string{"kind": "test-uri", "uri": "x://host", "token": "abc"},
			want:   Spec{Kind: testURIKind, Source: "x://host", Options: map[string]string{"token": "abc"}},
		},
		{
			name:       "unknown keys are listed in order, with the prefix",
			values:     map[string]string{"kind": "test-path", "pth": "/x", "compres": "true"},
			wantErrMsg: "unknown key(s) targets.app.compres, targets.app.pth",
		},
		{
			name:       "missing kind",
			values:     map[string]string{"file-path": "/x"},
			wantErrMsg: "targets.app.kind key is not set",
		},
		{
			name:       "unregistered kind",
			values:     map[string]string{"kind": "mysql"},
			wantErrMsg: "unsupported kind mysql",
		},
		{
			name:       "option of another kind",
			values:     map[string]string{"kind": "test-path", "file-path": "/x", "token": "abc"},
			wantErrMsg: "key targets.app.token does not apply to kind test-path",
		},
		{
			name:       "compress is not a bool",
			values:     map[string]string{"kind": "test-path", "file-path": "/x", "compress": "yes"},
			wantErrMsg: `targets.app.compress must be true or false, got "yes"`,
		},
		{
			name:       "missing source",
			values:     map[string]string{"kind": "test-uri"},
			wantErrMsg: "targets.app.uri key is not set",
		},
		{
			name:       "the kind's own validation runs, with the prefix",
			values:     map[string]string{"kind": "test-uri", "uri": "x://host", "token": "bad"},
			wantErrMsg: "targets.app.token is bad",
		},
	}

	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			got, err := ParseSpec(test.values, "targets.app.", "key")

			if test.wantErrMsg != "" {
				if err == nil || err.Error() != test.wantErrMsg {
					t.Fatalf("err = %v, want %q", err, test.wantErrMsg)
				}
				return
			}
			if err != nil {
				t.Fatalf("err = %v, want nil", err)
			}
			if !reflect.DeepEqual(got, test.want) {
				t.Errorf("spec = %+v, want %+v", got, test.want)
			}
		})
	}
}

func TestRegisterKind(t *testing.T) {
	tests := []struct {
		name      string
		kind      Kind
		wantPanic bool
	}{
		{name: "new kind", kind: "test-new"},
		{name: "kind already registered", kind: testPathKind, wantPanic: true},
	}

	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			if !test.wantPanic {
				t.Cleanup(func() { delete(kinds, test.kind) })
			}
			defer func() {
				if panicked := recover() != nil; panicked != test.wantPanic {
					t.Errorf("panicked = %v, want %v", panicked, test.wantPanic)
				}
			}()
			RegisterKind(test.kind, KindSchema{SourceKey: "file-path", SourceType: SourcePath})
		})
	}
}

func TestIsSpecKey(t *testing.T) {
	tests := []struct {
		name string
		key  string
		want bool
	}{
		{name: "common key", key: "compress", want: true},
		{name: "a kind's source key", key: "file-path", want: true},
		{name: "a kind's option", key: "token", want: true},
		{name: "unknown key", key: "pth", want: false},
	}

	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			if got := IsSpecKey(test.key); got != test.want {
				t.Errorf("IsSpecKey(%q) = %v, want %v", test.key, got, test.want)
			}
		})
	}
}

func TestSpecBuild(t *testing.T) {
	tests := []struct {
		name       string
		spec       Spec
		targetName string
		source     string
		meta       map[string]string
		want       Target
		wantErrMsg string
	}{
		{
			name:       "copies the shared fields, options and meta",
			spec:       Spec{Kind: testURIKind, Repository: "offsite", Compress: true, Options: map[string]string{"token": "abc"}},
			targetName: "app-db",
			source:     "x://host",
			meta:       map[string]string{"docker.containerID": "id"},
			want: Target{
				Name: "app-db", Kind: testURIKind, Source: "x://host",
				Repository: "offsite", Compress: true,
				Options: map[string]string{"token": "abc"},
				Meta:    map[string]string{"docker.containerID": "id"},
			},
		},
		{
			name:       "invalid name",
			spec:       Spec{Kind: testPathKind},
			targetName: "-bad",
			source:     "/srv/photos",
			wantErrMsg: `target name "-bad" is not valid: use up to 64 letters, digits, '.', '_' or '-', starting with a letter or digit`,
		},
		{
			name:       "path traversal in the source",
			spec:       Spec{Kind: testPathKind},
			targetName: "photos",
			source:     "/srv/../etc",
			wantErrMsg: "detected potential path traversal, skipping target",
		},
	}

	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			got, err := test.spec.Build(test.targetName, test.source, test.meta)

			if test.wantErrMsg != "" {
				if err == nil || err.Error() != test.wantErrMsg {
					t.Fatalf("err = %v, want %q", err, test.wantErrMsg)
				}
				return
			}
			if err != nil {
				t.Fatalf("err = %v, want nil", err)
			}
			if !reflect.DeepEqual(got, test.want) {
				t.Errorf("target = %+v, want %+v", got, test.want)
			}
		})
	}
}

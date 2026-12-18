package target

import (
	"errors"
	"fmt"
	"maps"
	"regexp"
	"slices"
	"strconv"
	"strings"
)

var (
	safeNamePattern  = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9._-]{0,63}$`)
	traversalPattern = regexp.MustCompile(`(^|/)\.\.(/|$)`)
)

var commonKeys = []string{"kind", "name", "repository", "compress"}

type SourceType int

const (
	// SourcePath is relative to wherever the provider says, ex. inside a container.
	SourcePath SourceType = iota + 1
	// SourceURI is passed through as written, and may hold credentials.
	SourceURI
)

type KindSchema struct {
	SourceKey  string
	SourceType SourceType
	Keys       []string
	// Exec kinds run commands where their data lives, ex. pg_dump in a container.
	Exec bool
	// Validate's errors start with the key they are about, ex. "pg-uri must be ...".
	Validate func(source string, options map[string]string) error
}

var kinds = map[Kind]KindSchema{}

func RegisterKind(kind Kind, schema KindSchema) {
	if _, dup := kinds[kind]; dup {
		panic(fmt.Sprintf("target: kind %s registered twice", kind))
	}
	kinds[kind] = schema
}

func LookupKind(kind Kind) (KindSchema, bool) {
	schema, ok := kinds[kind]
	return schema, ok
}

func IsSpecKey(key string) bool {
	if slices.Contains(commonKeys, key) {
		return true
	}
	for _, schema := range kinds {
		if key == schema.SourceKey || slices.Contains(schema.Keys, key) {
			return true
		}
	}
	return false
}

type Spec struct {
	Kind       Kind
	Name       string
	Repository string
	Compress   bool
	Source     string
	Options    map[string]string
}

// ParseSpec reads the keys every provider shares. prefix and noun only
// shape error messages, ex. "zyp.db." and "label".
func ParseSpec(values map[string]string, prefix, noun string) (Spec, error) {
	keys := slices.Sorted(maps.Keys(values))

	var unknown []string
	for _, key := range keys {
		if !IsSpecKey(key) {
			unknown = append(unknown, prefix+key)
		}
	}
	if len(unknown) > 0 {
		return Spec{}, fmt.Errorf("unknown %s(s) %s", noun, strings.Join(unknown, ", "))
	}

	kind := Kind(values["kind"])
	if kind == "" {
		return Spec{}, fmt.Errorf("%skind %s is not set", prefix, noun)
	}
	schema, ok := kinds[kind]
	if !ok {
		return Spec{}, fmt.Errorf("unsupported kind %s", kind)
	}

	spec := Spec{Kind: kind, Name: values["name"], Repository: values["repository"]}
	for _, key := range keys {
		switch {
		case slices.Contains(commonKeys, key):
		case key == schema.SourceKey:
			spec.Source = values[key]
		case slices.Contains(schema.Keys, key):
			if spec.Options == nil {
				spec.Options = map[string]string{}
			}
			spec.Options[key] = values[key]
		default:
			return Spec{}, fmt.Errorf("%s %s%s does not apply to kind %s", noun, prefix, key, kind)
		}
	}

	if raw, ok := values["compress"]; ok {
		var err error
		if spec.Compress, err = strconv.ParseBool(raw); err != nil {
			return Spec{}, fmt.Errorf("%scompress must be true or false, got %q", prefix, raw)
		}
	}

	if spec.Source == "" {
		return Spec{}, fmt.Errorf("%s%s %s is not set", prefix, schema.SourceKey, noun)
	}
	if schema.Validate != nil {
		if err := schema.Validate(spec.Source, spec.Options); err != nil {
			return Spec{}, fmt.Errorf("%s%w", prefix, err)
		}
	}

	return spec, nil
}

func (s Spec) Build(name, source string, meta map[string]string) (Target, error) {
	if !safeNamePattern.MatchString(name) {
		return Target{}, fmt.Errorf("target name %q is not valid: use up to 64 letters, digits, '.', '_' or '-', starting with a letter or digit", name)
	}
	if traversalPattern.MatchString(source) {
		return Target{}, errors.New("detected potential path traversal, skipping target")
	}

	return Target{
		Name:       name,
		Kind:       s.Kind,
		Source:     source,
		Repository: s.Repository,
		Compress:   s.Compress,
		Options:    s.Options,
		Meta:       meta,
	}, nil
}

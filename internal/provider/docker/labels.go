package docker

import (
	"fmt"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"zyp/internal/target"

	"github.com/docker/docker/api/types/container"
)

var (
	// pg_dump's --restrict-key requires a non-empty alphanumeric string
	pgRestrictKeyPattern = regexp.MustCompile(`^[A-Za-z0-9]+$`)
	safeNamePattern      = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9._-]{0,63}$`)
	traversalPattern     = regexp.MustCompile(`(^|/)\.\.(/|$)`)
)

type containerLookup func(name string) (id string, ok bool)

type kindResolver func(containerName string, labels map[string]string, mounts []container.MountPoint) (source string, err error)

const labelPrefix = "zyp."

var commonLabels = []string{"zyp.enable", "zyp.kind", "zyp.name", "zyp.repository", "zyp.compress"}

type kindSpec struct {
	resolve kindResolver
	labels  []string
}

var kindSpecs = map[target.Kind]kindSpec{
	target.KindSQLite:   {resolve: resolveHostPath, labels: []string{"zyp.file-path"}},
	target.KindFile:     {resolve: resolveHostPath, labels: []string{"zyp.file-path"}},
	target.KindPostgres: {resolve: resolvePostgres, labels: []string{"zyp.pg-uri", "zyp.pg-restrict-key", "zyp.pg-container"}},
}

// isKnownLabel reports whether key is a label zyp understands for any kind.
func isKnownLabel(key string) bool {
	if slices.Contains(commonLabels, key) {
		return true
	}
	for _, spec := range kindSpecs {
		if slices.Contains(spec.labels, key) {
			return true
		}
	}
	return false
}

// parseBoolLabel parses a boolean label with strconv.ParseBool. set is false
// when the label is absent.
func parseBoolLabel(containerName string, labels map[string]string, key string) (value, set bool, err error) {
	raw, set := labels[key]
	if !set {
		return false, false, nil
	}
	value, err = strconv.ParseBool(raw)
	if err != nil {
		return false, true, fmt.Errorf("container %s: %s must be true or false, got %q", containerName, key, raw)
	}
	return value, true, nil
}

func parseLabels(containerName, containerID string, labels map[string]string, mounts []container.MountPoint, lookup containerLookup) (target.Target, bool, error) {
	var keys []string
	for key := range labels {
		if strings.HasPrefix(key, labelPrefix) {
			keys = append(keys, key)
		}
	}
	if len(keys) == 0 {
		return target.Target{}, false, nil
	}
	slices.Sort(keys)

	enabled, enableSet, enableErr := parseBoolLabel(containerName, labels, "zyp.enable")
	if enableErr == nil && enableSet && !enabled {
		return target.Target{}, false, nil
	}

	var unknown []string
	for _, key := range keys {
		if !isKnownLabel(key) {
			unknown = append(unknown, key)
		}
	}

	if len(unknown) > 0 {
		return target.Target{}, false, fmt.Errorf("container %s: unknown label(s) %s", containerName, strings.Join(unknown, ", "))
	}

	if enableErr != nil {
		return target.Target{}, false, enableErr
	}
	if !enableSet {
		return target.Target{}, false, fmt.Errorf("container %s: has zyp.* labels but zyp.enable is not set", containerName)
	}

	rawKind := labels["zyp.kind"]
	if rawKind == "" {
		return target.Target{}, false, fmt.Errorf("container %s: zyp.kind label is not set", containerName)
	}

	kind := target.Kind(rawKind)
	spec, ok := kindSpecs[kind]
	if !ok {
		return target.Target{}, false, fmt.Errorf("container %s: unsupported kind %s", containerName, rawKind)
	}

	for _, key := range keys {
		if !slices.Contains(commonLabels, key) && !slices.Contains(spec.labels, key) {
			return target.Target{}, false, fmt.Errorf("container %s: label %s does not apply to kind %s", containerName, key, kind)
		}
	}

	compress, _, err := parseBoolLabel(containerName, labels, "zyp.compress")
	if err != nil {
		return target.Target{}, false, err
	}

	repository := labels["zyp.repository"]
	name := labels["zyp.name"]
	if name == "" {
		name = containerName
	}

	source, err := spec.resolve(containerName, labels, mounts)
	if err != nil {
		return target.Target{}, false, err
	}

	if traversalPattern.MatchString(source) || !safeNamePattern.MatchString(name) {
		return target.Target{}, false, fmt.Errorf("container %s: detected potential path traversal, skipping target", containerName)
	}

	meta := map[string]string{"docker.containerID": containerID}
	if restrictKey := labels["zyp.pg-restrict-key"]; restrictKey != "" {
		if !pgRestrictKeyPattern.MatchString(restrictKey) {
			return target.Target{}, false, fmt.Errorf("container %s: zyp.pg-restrict-key must be non-empty and alphanumeric (pg_dump's own requirement)", containerName)
		}
		meta["postgres.restrict-key"] = restrictKey
	}

	if pgContainer, set := labels["zyp.pg-container"]; set {
		if !safeNamePattern.MatchString(pgContainer) {
			return target.Target{}, false, fmt.Errorf("container %s: zyp.pg-container %q is not a valid container name", containerName, pgContainer)
		}
		var id string
		var found bool
		if lookup != nil {
			id, found = lookup(pgContainer)
		}
		if !found {
			return target.Target{}, false, fmt.Errorf("container %s: zyp.pg-container %q is not a running container", containerName, pgContainer)
		}
		meta["docker.containerID"] = id
		meta["docker.pg-container"] = pgContainer
	}

	target := target.Target{
		Name:       name,
		Kind:       kind,
		Source:     source,
		Repository: repository,
		Compress:   compress,
		Meta:       meta,
	}
	return target, true, nil
}

func resolveHostPath(containerName string, labels map[string]string, mounts []container.MountPoint) (string, error) {
	backupPath := labels["zyp.file-path"]

	if backupPath == "" {
		return "", fmt.Errorf("container %s: zyp.file-path label is not set", containerName)
	}

	for _, mount := range mounts {
		if backupPath == mount.Destination || strings.HasPrefix(backupPath, mount.Destination+"/") {
			return mount.Source + strings.TrimPrefix(backupPath, mount.Destination), nil
		}
	}

	return "", fmt.Errorf("container %s: zyp.file-path %s not found", containerName, backupPath)
}

func resolvePostgres(containerName string, labels map[string]string, _ []container.MountPoint) (string, error) {
	postgresURI := labels["zyp.pg-uri"]
	if postgresURI == "" {
		return "", fmt.Errorf("container %s: zyp.pg-uri label is not set", containerName)
	}

	return postgresURI, nil
}

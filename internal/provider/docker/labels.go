package docker

import (
	"fmt"
	"regexp"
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

type kindResolver func(containerName string, labels map[string]string, mounts []container.MountPoint) (source string, err error)

var kindResolvers = map[target.Kind]kindResolver{
	target.KindSQLite:   resolveHostPath,
	target.KindFile:     resolveHostPath,
	target.KindPostgres: resolvePostgres,
}

func parseLabels(containerName, containerID string, labels map[string]string, mounts []container.MountPoint) (target.Target, bool, error) {
	if labels["zyp.enable"] != "true" {
		return target.Target{}, false, nil
	}

	repository := labels["zyp.repository"]
	compress := labels["zyp.compress"] == "true"
	name := labels["zyp.name"]
	if name == "" {
		name = containerName
	}

	rawKind := labels["zyp.kind"]
	if rawKind == "" {
		return target.Target{}, false, fmt.Errorf("container %s: zyp.kind label is not set", containerName)
	}

	kind := target.Kind(rawKind)
	resolve, ok := kindResolvers[kind]
	if !ok {
		return target.Target{}, false, fmt.Errorf("container %s: unsupported kind %s", containerName, rawKind)
	}

	source, err := resolve(containerName, labels, mounts)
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

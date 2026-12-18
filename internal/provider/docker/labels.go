package docker

import (
	"errors"
	"fmt"
	"maps"
	"net/url"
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
	// Group names have no dots, so a label's segments stay unambiguous.
	groupNamePattern = regexp.MustCompile(`^[a-z0-9][a-z0-9_-]{0,31}$`)
)

const labelPrefix = "zyp."

var labelKinds = map[string][]target.Kind{
	"kind":            nil,
	"name":            nil,
	"repository":      nil,
	"compress":        nil,
	"file-path":       {target.KindSQLite, target.KindFile},
	"pg-uri":          {target.KindPostgres},
	"pg-restrict-key": {target.KindPostgres},
	"pg-container":    {target.KindPostgres},
}

func parseLabels(containerName, containerID string, labels map[string]string, mounts []container.MountPoint, running map[string]string) ([]target.Target, error) {
	rawEnable, enableSet := labels["zyp.enable"]
	enabled, enableErr := strconv.ParseBool(rawEnable)
	if enableSet && enableErr == nil && !enabled {
		return nil, nil
	}

	// Split the zyp.* labels by group. The container's own are group "".
	groups := map[string]map[string]string{}
	var unknown []string

	for label, value := range labels {
		rest, ok := strings.CutPrefix(label, labelPrefix)
		if !ok || label == "zyp.enable" {
			continue
		}
		group, key, grouped := strings.Cut(rest, ".")
		if !grouped {
			group, key = "", rest
		}
		_, known := labelKinds[key]
		if (!grouped && !known) || (grouped && (group == "" || key == "" || strings.Contains(key, "."))) {
			unknown = append(unknown, label)
			continue
		}
		if groups[group] == nil {
			groups[group] = map[string]string{}
		}
		groups[group][key] = value
	}

	if !enableSet && len(groups) == 0 && len(unknown) == 0 {
		return nil, nil
	}
	if len(unknown) > 0 {
		slices.Sort(unknown)
		return nil, fmt.Errorf("container %s: unknown label(s) %s", containerName, strings.Join(unknown, ", "))
	}
	if !enableSet {
		return nil, fmt.Errorf("container %s: has zyp.* labels but zyp.enable is not set", containerName)
	}
	if enableErr != nil {
		return nil, fmt.Errorf("container %s: zyp.enable must be true or false, got %q", containerName, rawEnable)
	}

	own := groups[""]
	if raw, ok := own["compress"]; ok {
		if _, err := strconv.ParseBool(raw); err != nil {
			return nil, fmt.Errorf("container %s: zyp.compress must be true or false, got %q", containerName, raw)
		}
	}
	if len(groups) == 0 {
		groups[""] = map[string]string{}
	}

	var targets []target.Target
	var errs []error
	for _, group := range slices.Sorted(maps.Keys(groups)) {
		values := groups[group]
		owner := "container " + containerName

		if group == "" {
			isTarget := len(groups) == 1
			for key := range values {
				if key != "repository" && key != "compress" {
					isTarget = true
				}
			}
			if !isTarget {
				continue
			}
		} else {
			owner = fmt.Sprintf("container %s (group %s)", containerName, group)
			if _, reserved := labelKinds[group]; reserved || group == "enable" || !groupNamePattern.MatchString(group) {
				errs = append(errs, fmt.Errorf("%s: invalid group name %q: use up to 32 lowercase letters, digits, '_' or '-', not a label name like kind", owner, group))
				continue
			}
			for _, key := range []string{"repository", "compress"} {
				if _, set := values[key]; !set && own[key] != "" {
					values[key] = own[key]
				}
			}
		}

		t, err := parseGroup(containerName, containerID, group, values, mounts, running)
		if err != nil {
			errs = append(errs, fmt.Errorf("%s: %w", owner, err))
			continue
		}
		targets = append(targets, t)
	}

	return targets, errors.Join(errs...)
}

func parseGroup(containerName, containerID, group string, values map[string]string, mounts []container.MountPoint, running map[string]string) (target.Target, error) {
	prefix := labelPrefix
	if group != "" {
		prefix += group + "."
	}

	var unknown []string
	for _, key := range slices.Sorted(maps.Keys(values)) {
		if _, known := labelKinds[key]; !known {
			unknown = append(unknown, prefix+key)
		}
	}
	if len(unknown) > 0 {
		return target.Target{}, fmt.Errorf("unknown label(s) %s", strings.Join(unknown, ", "))
	}

	kind := target.Kind(values["kind"])
	switch kind {
	case "":
		return target.Target{}, fmt.Errorf("%skind label is not set", prefix)
	case target.KindSQLite, target.KindFile, target.KindPostgres:
	default:
		return target.Target{}, fmt.Errorf("unsupported kind %s", kind)
	}
	for _, key := range slices.Sorted(maps.Keys(values)) {
		if kinds := labelKinds[key]; kinds != nil && !slices.Contains(kinds, kind) {
			return target.Target{}, fmt.Errorf("label %s%s does not apply to kind %s", prefix, key, kind)
		}
	}

	var compress bool
	if raw, ok := values["compress"]; ok {
		var err error
		if compress, err = strconv.ParseBool(raw); err != nil {
			return target.Target{}, fmt.Errorf("%scompress must be true or false, got %q", prefix, raw)
		}
	}

	name := values["name"]
	if name == "" {
		name = containerName
		if group != "" {
			name += "-" + group
		}
	}
	if !safeNamePattern.MatchString(name) {
		return target.Target{}, fmt.Errorf("target name %q is not valid: use up to 64 letters, digits, '.', '_' or '-', starting with a letter or digit", name)
	}

	var source string
	switch kind {
	case target.KindSQLite, target.KindFile:
		filePath := values["file-path"]
		if filePath == "" {
			return target.Target{}, fmt.Errorf("%sfile-path label is not set", prefix)
		}

		matched := ""
		for _, mount := range mounts {
			if len(mount.Destination) <= len(matched) {
				continue
			}
			if filePath == mount.Destination || strings.HasPrefix(filePath, mount.Destination+"/") {
				matched = mount.Destination
				source = mount.Source + strings.TrimPrefix(filePath, mount.Destination)
			}
		}
		if source == "" {
			return target.Target{}, fmt.Errorf("%sfile-path %s not found", prefix, filePath)
		}
	case target.KindPostgres:
		source = values["pg-uri"]
		if source == "" {
			return target.Target{}, fmt.Errorf("%spg-uri label is not set", prefix)
		}

		uri, err := url.Parse(source)
		if err != nil || (uri.Scheme != "postgres" && uri.Scheme != "postgresql") {
			return target.Target{}, fmt.Errorf("%spg-uri must be a postgres:// or postgresql:// URI", prefix)
		}
		if _, set := uri.User.Password(); set && uri.Query().Has("password") {
			return target.Target{}, fmt.Errorf("%spg-uri sets a password both before the @ and in the query string: keep one", prefix)
		}
	}
	if traversalPattern.MatchString(source) {
		return target.Target{}, errors.New("detected potential path traversal, skipping target")
	}

	meta := map[string]string{"docker.containerID": containerID}
	if group != "" {
		meta["docker.group"] = group
	}

	if restrictKey := values["pg-restrict-key"]; restrictKey != "" {
		if !pgRestrictKeyPattern.MatchString(restrictKey) {
			return target.Target{}, fmt.Errorf("%spg-restrict-key must be non-empty and alphanumeric (pg_dump's own requirement)", prefix)
		}
		meta["postgres.restrict-key"] = restrictKey
	}

	if pgContainer, set := values["pg-container"]; set {
		if !safeNamePattern.MatchString(pgContainer) {
			return target.Target{}, fmt.Errorf("%spg-container %q is not a valid container name", prefix, pgContainer)
		}
		id, found := running[pgContainer]
		if !found {
			return target.Target{}, fmt.Errorf("%spg-container %q is not a running container", prefix, pgContainer)
		}
		meta["docker.containerID"] = id
		meta["docker.pg-container"] = pgContainer
	}

	return target.Target{
		Name:       name,
		Kind:       kind,
		Source:     source,
		Repository: values["repository"],
		Compress:   compress,
		Meta:       meta,
	}, nil
}

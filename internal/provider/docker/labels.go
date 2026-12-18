package docker

import (
	"errors"
	"fmt"
	"maps"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"zyp/internal/target"

	"github.com/docker/docker/api/types/container"
)

var (
	// Group names have no dots, so a label's segments stay unambiguous.
	groupNamePattern     = regexp.MustCompile(`^[a-z0-9][a-z0-9_-]{0,31}$`)
	containerNamePattern = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9_.-]*$`)
)

const labelPrefix = "zyp."

// execContainerKey is docker's own key, not shared with other providers.
const execContainerKey = "pg-container"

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
		known := key == execContainerKey || target.IsSpecKey(key)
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
			if group == execContainerKey || target.IsSpecKey(group) || group == "enable" || !groupNamePattern.MatchString(group) {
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

	execContainer, execContainerSet := values[execContainerKey]
	// values is this group's own map, built by parseLabels.
	delete(values, execContainerKey)

	spec, err := target.ParseSpec(values, prefix, "label")
	if err != nil {
		return target.Target{}, err
	}
	schema, _ := target.LookupKind(spec.Kind)

	if execContainerSet {
		if !schema.Exec {
			return target.Target{}, fmt.Errorf("label %s%s does not apply to kind %s", prefix, execContainerKey, spec.Kind)
		}
		if !containerNamePattern.MatchString(execContainer) {
			return target.Target{}, fmt.Errorf("%s%s %q is not a valid container name", prefix, execContainerKey, execContainer)
		}
	}

	name := spec.Name
	if name == "" {
		name = containerName
		if group != "" {
			name += "-" + group
		}
	}

	source := spec.Source
	var root string
	if schema.SourceType == target.SourcePath {
		source = ""
		matched := ""
		for _, mount := range mounts {
			if len(mount.Destination) <= len(matched) {
				continue
			}
			if spec.Source == mount.Destination || strings.HasPrefix(spec.Source, mount.Destination+"/") {
				matched = mount.Destination
				root = mount.Source
				source = mount.Source + strings.TrimPrefix(spec.Source, mount.Destination)
			}
		}
		if source == "" {
			return target.Target{}, fmt.Errorf("%s%s %s not found", prefix, schema.SourceKey, spec.Source)
		}
	}

	meta := map[string]string{"docker.containerID": containerID}
	if group != "" {
		meta["docker.group"] = group
	}

	if execContainerSet {
		id, found := running[execContainer]
		if !found {
			return target.Target{}, fmt.Errorf("%s%s %q is not a running container", prefix, execContainerKey, execContainer)
		}
		meta["docker.containerID"] = id
		meta["docker."+execContainerKey] = execContainer
	}

	t, err := spec.Build(name, source, meta)
	if err != nil {
		return target.Target{}, err
	}
	t.Root = root
	return t, nil
}

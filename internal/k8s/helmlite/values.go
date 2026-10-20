package helmlite

import (
	"fmt"
	"strings"

	"github.com/goccy/go-yaml"
)

// ParseValues reads a user's values YAML.
func ParseValues(text string) (map[string]any, error) {
	values := map[string]any{}
	if strings.TrimSpace(text) == "" {
		return values, nil
	}
	if len(text) > 1<<20 {
		return nil, fmt.Errorf("%w: values are larger than 1 MB", ErrInvalid)
	}
	var parsed any
	if err := yaml.Unmarshal([]byte(text), &parsed); err != nil {
		return nil, fmt.Errorf("%w: values: %v", ErrInvalid, err)
	}
	if parsed == nil {
		return values, nil
	}
	table, ok := normalize(parsed).(map[string]any)
	if !ok {
		return nil, fmt.Errorf("%w: values must be a map", ErrInvalid)
	}
	return table, nil
}

// Prepare applies aliases, drops disabled dependencies (condition and tags)
// and returns the values the templates see: the user's values over the
// chart defaults, subchart sections and globals included. It reports what
// it could not honour (import-values).
func Prepare(chart *Chart, user map[string]any) (map[string]any, []string, error) {
	var warnings []string
	if user == nil {
		user = map[string]any{}
	}
	// Conditions are read from the values with the defaults applied.
	probe := Coalesce(chart, deepCopy(user).(map[string]any))
	if err := processDependencies(chart, probe, probe, &warnings); err != nil {
		return nil, warnings, err
	}
	return Coalesce(chart, deepCopy(user).(map[string]any)), warnings, nil
}

// processDependencies keeps the subcharts that are enabled; scope is the
// values of this chart, top those of the whole release (for tags).
func processDependencies(chart *Chart, scope, top map[string]any, warnings *[]string) error {
	byName := map[string]*Chart{}
	for _, sub := range chart.Dependencies {
		byName[sub.Name()] = sub
	}
	var kept []*Chart
	listed := map[string]bool{}
	for _, dependency := range chart.Metadata.Dependencies {
		sub := byName[dependency.Name]
		listed[dependency.Name] = true
		if sub == nil {
			// A dependency that was not vendored into charts/.
			return fmt.Errorf("%w: dependency %s is not included in the chart archive (run helm dependency build)", ErrInvalid, dependency.Name)
		}
		if dependency.Alias != "" {
			copied := *sub
			metadata := *sub.Metadata
			metadata.Name = dependency.Alias
			copied.Metadata = &metadata
			sub = &copied
		}
		if len(dependency.ImportValues) > 0 {
			*warnings = append(*warnings, "import-values of "+dependency.Name+" is not supported")
		}
		if !enabled(dependency, scope, top) {
			continue
		}
		kept = append(kept, sub)
	}
	// Subcharts in charts/ that Chart.yaml does not list are always used.
	for _, sub := range chart.Dependencies {
		if !listed[sub.Name()] {
			kept = append(kept, sub)
		}
	}
	chart.Dependencies = kept
	for _, sub := range kept {
		section, _ := scope[sub.Name()].(map[string]any)
		if section == nil {
			section = map[string]any{}
		}
		if err := processDependencies(sub, section, top, warnings); err != nil {
			return err
		}
	}
	return nil
}

func enabled(dependency *Dependency, scope, top map[string]any) bool {
	// The first condition path that holds a boolean decides.
	for _, condition := range strings.Split(dependency.Condition, ",") {
		condition = strings.TrimSpace(condition)
		if condition == "" {
			continue
		}
		if value, ok := lookupPath(scope, condition).(bool); ok {
			return value
		}
	}
	if len(dependency.Tags) > 0 {
		tags, _ := top["tags"].(map[string]any)
		any := false
		seen := false
		for _, tag := range dependency.Tags {
			if value, ok := tags[tag].(bool); ok {
				seen = true
				any = any || value
			}
		}
		if seen {
			return any
		}
	}
	return true
}

func lookupPath(values map[string]any, dotted string) any {
	var current any = values
	for _, part := range strings.Split(dotted, ".") {
		table, ok := current.(map[string]any)
		if !ok {
			return nil
		}
		current = table[part]
	}
	return current
}

// Coalesce merges the chart's defaults under dest (dest wins; a null in
// dest removes the default) and does the same for every subchart section,
// passing the globals down.
func Coalesce(chart *Chart, dest map[string]any) map[string]any {
	coalesceTables(dest, deepCopy(chart.Values).(map[string]any))
	for _, sub := range chart.Dependencies {
		section, ok := dest[sub.Name()].(map[string]any)
		if !ok {
			if dest[sub.Name()] != nil {
				continue // not a table: leave it alone
			}
			section = map[string]any{}
			dest[sub.Name()] = section
		}
		coalesceGlobals(section, dest)
		Coalesce(sub, section)
	}
	return dest
}

// coalesceGlobals copies the parent's globals into a subchart section;
// what the section already sets wins.
func coalesceGlobals(section, parent map[string]any) {
	parentGlobals, _ := parent["global"].(map[string]any)
	if len(parentGlobals) == 0 {
		return
	}
	globals, _ := section["global"].(map[string]any)
	if globals == nil {
		globals = map[string]any{}
	}
	for key, value := range parentGlobals {
		existing, present := globals[key]
		switch {
		case !present:
			globals[key] = deepCopy(value)
		case isTable(existing) && isTable(value):
			coalesceTables(existing.(map[string]any), deepCopy(value).(map[string]any))
		}
	}
	section["global"] = globals
}

func coalesceTables(dest, src map[string]any) {
	for key, value := range src {
		existing, present := dest[key]
		switch {
		case !present:
			dest[key] = value
		case existing == nil:
			delete(dest, key)
		case isTable(existing) && isTable(value):
			coalesceTables(existing.(map[string]any), value.(map[string]any))
		}
	}
	// A null the user set for a key the defaults do not have.
	for key, value := range dest {
		if value == nil {
			if _, inSource := src[key]; !inSource {
				delete(dest, key)
			}
		}
	}
}

func isTable(value any) bool {
	_, ok := value.(map[string]any)
	return ok
}

func deepCopy(value any) any {
	switch typed := value.(type) {
	case map[string]any:
		out := make(map[string]any, len(typed))
		for key, item := range typed {
			out[key] = deepCopy(item)
		}
		return out
	case []any:
		out := make([]any, len(typed))
		for index, item := range typed {
			out[index] = deepCopy(item)
		}
		return out
	default:
		return value
	}
}

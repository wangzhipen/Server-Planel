package helmlite

import (
	"encoding/json"
	"fmt"
	"regexp"
	"sort"
	"strconv"
	"strings"
)

// toTOML encodes a values map as TOML, as Helm's toToml does: scalars and
// arrays of scalars first, then tables, then arrays of tables, keys sorted.
// Anything that is not a map renders as an empty string, like Helm.
func toTOML(value any) string {
	data, err := json.Marshal(value)
	if err != nil {
		return ""
	}
	var generic map[string]any
	if json.Unmarshal(data, &generic) != nil {
		return ""
	}
	var out strings.Builder
	writeTable(&out, nil, generic)
	return out.String()
}

var bareKey = regexp.MustCompile(`^[A-Za-z0-9_-]+$`)

func tomlKey(key string) string {
	if bareKey.MatchString(key) {
		return key
	}
	return strconv.Quote(key)
}

func tomlPath(path []string) string {
	keys := make([]string, len(path))
	for index, key := range path {
		keys[index] = tomlKey(key)
	}
	return strings.Join(keys, ".")
}

func writeTable(out *strings.Builder, path []string, table map[string]any) {
	keys := make([]string, 0, len(table))
	for key := range table {
		keys = append(keys, key)
	}
	sort.Strings(keys)
	var tables, arrays []string
	for _, key := range keys {
		switch value := table[key].(type) {
		case nil:
			// TOML has no null: the key is left out.
		case map[string]any:
			tables = append(tables, key)
		case []any:
			if len(value) > 0 && allTables(value) {
				arrays = append(arrays, key)
				continue
			}
			fmt.Fprintf(out, "%s = %s\n", tomlKey(key), tomlValue(value))
		default:
			fmt.Fprintf(out, "%s = %s\n", tomlKey(key), tomlValue(value))
		}
	}
	for _, key := range tables {
		child := append(append([]string{}, path...), key)
		if out.Len() > 0 {
			out.WriteString("\n")
		}
		fmt.Fprintf(out, "[%s]\n", tomlPath(child))
		writeTable(out, child, table[key].(map[string]any))
	}
	for _, key := range arrays {
		child := append(append([]string{}, path...), key)
		for _, item := range table[key].([]any) {
			if out.Len() > 0 {
				out.WriteString("\n")
			}
			fmt.Fprintf(out, "[[%s]]\n", tomlPath(child))
			writeTable(out, child, item.(map[string]any))
		}
	}
}

func allTables(values []any) bool {
	for _, value := range values {
		if _, ok := value.(map[string]any); !ok {
			return false
		}
	}
	return true
}

func tomlValue(value any) string {
	switch typed := value.(type) {
	case string:
		return strconv.Quote(typed)
	case bool:
		return strconv.FormatBool(typed)
	case float64:
		if typed == float64(int64(typed)) {
			return strconv.FormatInt(int64(typed), 10)
		}
		return strconv.FormatFloat(typed, 'f', -1, 64)
	case []any:
		parts := make([]string, 0, len(typed))
		for _, item := range typed {
			parts = append(parts, tomlValue(item))
		}
		return "[" + strings.Join(parts, ", ") + "]"
	case map[string]any:
		keys := make([]string, 0, len(typed))
		for key := range typed {
			keys = append(keys, key)
		}
		sort.Strings(keys)
		parts := make([]string, 0, len(keys))
		for _, key := range keys {
			parts = append(parts, tomlKey(key)+" = "+tomlValue(typed[key]))
		}
		return "{" + strings.Join(parts, ", ") + "}"
	}
	return strconv.Quote(fmt.Sprint(value))
}

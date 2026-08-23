package aiops

import (
	"encoding/json"
	"sort"
	"strings"
)

// Context is the explicit whitelist for AI operational context. Callers may
// fill only these sections; credentials and arbitrary environment maps are
// intentionally not represented by the type.
type Context struct {
	Dashboard     map[string]any   `json:"dashboard,omitempty"`
	Monitoring    map[string]any   `json:"monitoring,omitempty"`
	FilesMetadata map[string]any   `json:"filesMetadata,omitempty"`
	Software      map[string]any   `json:"software,omitempty"`
	Services      map[string]any   `json:"services,omitempty"`
	Processes     map[string]any   `json:"processes,omitempty"`
	Docker        map[string]any   `json:"docker,omitempty"`
	Website       map[string]any   `json:"website,omitempty"`
	Database      map[string]any   `json:"database,omitempty"`
	Backup        map[string]any   `json:"backup,omitempty"`
	Logs          map[string]any   `json:"logs,omitempty"`
	Tasks         map[string]any   `json:"tasks,omitempty"`
	Knowledge     []KnowledgeEntry `json:"knowledge,omitempty"`
	ReadOnly      bool             `json:"readOnly"`
}

var allowedSections = map[string]bool{"dashboard": true, "monitoring": true, "filesMetadata": true, "software": true, "services": true, "processes": true, "docker": true, "website": true, "database": true, "backup": true, "logs": true, "tasks": true}

// BuildContext copies only named sections and rejects sensitive keys/values.
// It is intentionally deterministic, making the serialized context suitable
// for audit evidence and contract tests.
func BuildContext(input map[string]map[string]any) (Context, error) {
	output := Context{ReadOnly: true}
	for section, fields := range input {
		if !allowedSections[section] {
			continue
		}
		copyFields := map[string]any{}
		keys := make([]string, 0, len(fields))
		for key := range fields {
			keys = append(keys, key)
		}
		sort.Strings(keys)
		for _, key := range keys {
			if IsSensitive(key) {
				return Context{}, ErrSensitive
			}
			value := fields[key]
			encoded, _ := json.Marshal(value)
			if IsSensitive(string(encoded)) {
				return Context{}, ErrSensitive
			}
			copyFields[key] = value
		}
		switch section {
		case "dashboard":
			output.Dashboard = copyFields
		case "monitoring":
			output.Monitoring = copyFields
		case "filesMetadata":
			output.FilesMetadata = copyFields
		case "software":
			output.Software = copyFields
		case "services":
			output.Services = copyFields
		case "processes":
			output.Processes = copyFields
		case "docker":
			output.Docker = copyFields
		case "website":
			output.Website = copyFields
		case "database":
			output.Database = copyFields
		case "backup":
			output.Backup = copyFields
		case "logs":
			output.Logs = copyFields
		case "tasks":
			output.Tasks = copyFields
		}
	}
	return output, nil
}

func (c Context) String() string { data, _ := json.Marshal(c); return strings.TrimSpace(string(data)) }

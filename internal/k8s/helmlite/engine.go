package helmlite

import (
	"bytes"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"path"
	"sort"
	"strconv"
	"strings"
	"text/template"

	"github.com/Masterminds/sprig/v3"
	"github.com/goccy/go-yaml"
)

// Release is what templates see as .Release.
type ReleaseInfo struct {
	Name      string
	Namespace string
	Revision  int
	IsInstall bool
	IsUpgrade bool
	Service   string
}

// Options describe the cluster and the release for rendering.
type Options struct {
	Release ReleaseInfo
	// KubeVersion is the cluster's version ("v1.30.4+k3s1").
	KubeVersion string
	// APIVersions are the group versions (and group/version/Kind) the
	// cluster serves, for .Capabilities.APIVersions.Has.
	APIVersions []string
	// Lookup reads a live object (the user's permissions); nil returns
	// nothing, as "helm template" does.
	Lookup func(apiVersion, kind, namespace, name string) (map[string]any, error)
}

// VersionSet is .Capabilities.APIVersions.
type VersionSet []string

// Has reports whether the cluster serves an API version.
func (v VersionSet) Has(version string) bool {
	for _, item := range v {
		if item == version {
			return true
		}
	}
	return false
}

// KubeVersion is .Capabilities.KubeVersion.
type KubeVersion struct {
	Version    string
	Major      string
	Minor      string
	GitVersion string
}

func (k KubeVersion) String() string { return k.Version }

// Capabilities is .Capabilities.
type Capabilities struct {
	KubeVersion KubeVersion
	APIVersions VersionSet
	HelmVersion map[string]string
}

func parseKubeVersion(version string) KubeVersion {
	if version == "" {
		version = "v1.30.0"
	}
	clean := strings.TrimPrefix(version, "v")
	major, rest, _ := strings.Cut(clean, ".")
	minor, _, _ := strings.Cut(rest, ".")
	minor = strings.TrimRightFunc(minor, func(r rune) bool { return r < '0' || r > '9' })
	plain := version
	if before, _, ok := strings.Cut(version, "+"); ok {
		plain = before
	}
	return KubeVersion{Version: plain, Major: major, Minor: minor, GitVersion: version}
}

// Files is .Files of one chart.
type Files map[string][]byte

func (f Files) GetBytes(name string) []byte { return f[name] }
func (f Files) Get(name string) string      { return string(f[name]) }

// Glob returns the files matching a pattern ("**" matches across directories).
func (f Files) Glob(pattern string) Files {
	out := Files{}
	for name, data := range f {
		if globMatch(pattern, name) {
			out[name] = data
		}
	}
	return out
}

func globMatch(pattern, name string) bool {
	if strings.Contains(pattern, "**") {
		prefix, suffix, _ := strings.Cut(pattern, "**")
		if !strings.HasPrefix(name, prefix) {
			return false
		}
		suffix = strings.TrimPrefix(suffix, "/")
		if suffix == "" {
			return true
		}
		rest := strings.TrimPrefix(name, prefix)
		for {
			if ok, _ := path.Match(suffix, rest); ok {
				return true
			}
			_, after, found := strings.Cut(rest, "/")
			if !found {
				return false
			}
			rest = after
		}
	}
	ok, _ := path.Match(pattern, name)
	return ok
}

func (f Files) sorted() []string {
	names := make([]string, 0, len(f))
	for name := range f {
		names = append(names, name)
	}
	sort.Strings(names)
	return names
}

// AsConfig renders the files as ConfigMap data.
func (f Files) AsConfig() string {
	data := map[string]string{}
	for _, name := range f.sorted() {
		data[path.Base(name)] = string(f[name])
	}
	return toYAML(data)
}

// AsSecrets renders the files as Secret data (base64).
func (f Files) AsSecrets() string {
	data := map[string]string{}
	for _, name := range f.sorted() {
		data[path.Base(name)] = base64.StdEncoding.EncodeToString(f[name])
	}
	return toYAML(data)
}

// Lines splits a file into lines.
func (f Files) Lines(name string) []string {
	text := string(f[name])
	if text == "" {
		return []string{}
	}
	return strings.Split(strings.TrimSuffix(text, "\n"), "\n")
}

type renderable struct {
	name    string // full template path, e.g. app/charts/db/templates/svc.yaml
	data    map[string]any
	library bool
	top     bool
}

// Render renders every template of the chart and its enabled subcharts
// with prepared values (see Prepare). The result maps template paths to
// their output; NOTES.txt of the top chart is included.
func Render(chart *Chart, values map[string]any, options Options) (map[string]string, error) {
	capabilities := Capabilities{KubeVersion: parseKubeVersion(options.KubeVersion), APIVersions: VersionSet(options.APIVersions), HelmVersion: map[string]string{"Version": "v3.16.3"}}
	release := map[string]any{
		"Name": options.Release.Name, "Namespace": options.Release.Namespace, "Revision": options.Release.Revision,
		"IsInstall": options.Release.IsInstall, "IsUpgrade": options.Release.IsUpgrade, "Service": "Helm",
	}
	root := template.New("gotpl").Option("missingkey=zero")
	var items []renderable
	var walk func(c *Chart, base string, values map[string]any, top bool) error
	walk = func(c *Chart, base string, values map[string]any, top bool) error {
		files := Files{}
		for _, file := range c.Files {
			files[file.Name] = file.Data
		}
		subcharts := map[string]any{}
		for _, sub := range c.Dependencies {
			section, _ := values[sub.Name()].(map[string]any)
			subcharts[sub.Name()] = map[string]any{"Values": section, "Chart": metadataMap(sub.Metadata)}
		}
		for _, file := range c.Templates {
			name := base + "/" + file.Name
			if _, err := root.New(name).Parse(string(file.Data)); err != nil {
				return fmt.Errorf("%s: %w", name, err)
			}
			data := map[string]any{
				"Values": values, "Release": release, "Chart": metadataMap(c.Metadata), "Capabilities": capabilities,
				"Files": files, "Subcharts": subcharts,
				"Template": map[string]any{"Name": name, "BasePath": base + "/templates"},
			}
			items = append(items, renderable{name: name, data: data, library: c.IsLibrary(), top: top})
		}
		for _, sub := range c.Dependencies {
			section, _ := values[sub.Name()].(map[string]any)
			if section == nil {
				section = map[string]any{}
			}
			if err := walk(sub, base+"/charts/"+sub.Name(), section, false); err != nil {
				return err
			}
		}
		return nil
	}
	root.Funcs(funcMap(root, options))
	if err := walk(chart, chart.Name(), values, true); err != nil {
		return nil, err
	}
	out := map[string]string{}
	for _, item := range items {
		base := path.Base(item.name)
		if item.library || strings.HasPrefix(base, "_") {
			continue
		}
		if strings.EqualFold(base, "NOTES.txt") && !item.top {
			continue
		}
		var buffer bytes.Buffer
		if err := root.ExecuteTemplate(&buffer, item.name, item.data); err != nil {
			return nil, cleanError(err)
		}
		out[item.name] = strings.ReplaceAll(buffer.String(), "<no value>", "")
	}
	return out, nil
}

func metadataMap(metadata *Metadata) map[string]any {
	return map[string]any{
		"Name": metadata.Name, "Home": metadata.Home, "Sources": metadata.Sources, "Version": metadata.Version,
		"Description": metadata.Description, "Keywords": metadata.Keywords, "Maintainers": metadata.Maintainers,
		"Icon": metadata.Icon, "APIVersion": metadata.APIVersion, "Condition": metadata.Condition, "Tags": metadata.Tags,
		"AppVersion": metadata.AppVersion, "Deprecated": metadata.Deprecated, "Annotations": metadata.Annotations,
		"KubeVersion": metadata.KubeVersion, "Dependencies": metadata.Dependencies, "Type": metadata.Type,
	}
}

// cleanError shortens text/template's error to the useful part.
func cleanError(err error) error {
	message := err.Error()
	message = strings.TrimPrefix(message, "template: ")
	return errors.New(message)
}

const recursionLimit = 1000

func funcMap(root *template.Template, options Options) template.FuncMap {
	functions := sprig.TxtFuncMap()
	delete(functions, "env")
	delete(functions, "expandenv")
	depth := map[string]int{}
	functions["include"] = func(name string, data any) (string, error) {
		depth[name]++
		defer func() { depth[name]-- }()
		if depth[name] > recursionLimit {
			return "", fmt.Errorf("rendering template has a nested reference name: %s", name)
		}
		var buffer bytes.Buffer
		if err := root.ExecuteTemplate(&buffer, name, data); err != nil {
			return "", err
		}
		return buffer.String(), nil
	}
	counter := 0
	functions["tpl"] = func(text string, data any) (string, error) {
		clone, err := root.Clone()
		if err != nil {
			return "", err
		}
		counter++
		name := "tpl-" + strconv.Itoa(counter)
		parsed, err := clone.New(name).Option("missingkey=zero").Parse(text)
		if err != nil {
			return "", fmt.Errorf("cannot parse template %q: %w", text, err)
		}
		var buffer bytes.Buffer
		if err := parsed.Execute(&buffer, data); err != nil {
			return "", fmt.Errorf("error during tpl function execution for %q: %w", text, err)
		}
		return strings.ReplaceAll(buffer.String(), "<no value>", ""), nil
	}
	functions["required"] = func(message string, value any) (any, error) {
		if value == nil {
			return nil, errors.New(message)
		}
		if text, ok := value.(string); ok && text == "" {
			return nil, errors.New(message)
		}
		return value, nil
	}
	functions["toYaml"] = func(value any) string { return strings.TrimSuffix(toYAML(value), "\n") }
	functions["toYamlPretty"] = functions["toYaml"]
	functions["mustToYaml"] = func(value any) (string, error) { return strings.TrimSuffix(toYAML(value), "\n"), nil }
	functions["fromYaml"] = func(text string) map[string]any {
		out := map[string]any{}
		var parsed any
		if err := yaml.Unmarshal([]byte(text), &parsed); err != nil {
			out["Error"] = err.Error()
			return out
		}
		if table, ok := normalize(parsed).(map[string]any); ok {
			return table
		}
		return out
	}
	functions["fromYamlArray"] = func(text string) []any {
		var parsed any
		if err := yaml.Unmarshal([]byte(text), &parsed); err != nil {
			return []any{err.Error()}
		}
		list, _ := normalize(parsed).([]any)
		return list
	}
	functions["toJson"] = func(value any) string {
		data, err := json.Marshal(value)
		if err != nil {
			return ""
		}
		return string(data)
	}
	functions["mustToJson"] = func(value any) (string, error) {
		data, err := json.Marshal(value)
		return string(data), err
	}
	functions["fromJson"] = func(text string) map[string]any {
		out := map[string]any{}
		if err := json.Unmarshal([]byte(text), &out); err != nil {
			out["Error"] = err.Error()
		}
		return out
	}
	functions["fromJsonArray"] = func(text string) []any {
		var out []any
		if err := json.Unmarshal([]byte(text), &out); err != nil {
			return []any{err.Error()}
		}
		return out
	}
	functions["toToml"] = func(any) string { return "" }
	functions["lookup"] = func(apiVersion, kind, namespace, name string) (map[string]any, error) {
		if options.Lookup == nil {
			return map[string]any{}, nil
		}
		object, err := options.Lookup(apiVersion, kind, namespace, name)
		if err != nil || object == nil {
			return map[string]any{}, nil
		}
		return object, nil
	}
	return functions
}

// toYAML marshals like Helm (through JSON: sorted keys, plain numbers).
func toYAML(value any) string {
	data, err := json.Marshal(value)
	if err != nil {
		return ""
	}
	var generic any
	if err := json.Unmarshal(data, &generic); err != nil {
		return ""
	}
	if generic == nil {
		return "null\n"
	}
	out, err := yaml.MarshalWithOptions(sortedYAML(generic), yaml.IndentSequence(false), yaml.UseLiteralStyleIfMultiline(true))
	if err != nil {
		return ""
	}
	// Empty lines inside block literals carry no indentation in Helm's
	// output (checksums of rendered config depend on it).
	lines := strings.Split(string(out), "\n")
	for index, line := range lines {
		if strings.TrimLeft(line, " ") == "" {
			lines[index] = ""
		}
	}
	return strings.Join(lines, "\n")
}

// sortedYAML turns maps into ordered maps so keys come out sorted.
func sortedYAML(value any) any {
	switch typed := value.(type) {
	case map[string]any:
		keys := make([]string, 0, len(typed))
		for key := range typed {
			keys = append(keys, key)
		}
		sort.Strings(keys)
		out := make(yaml.MapSlice, 0, len(keys))
		for _, key := range keys {
			out = append(out, yaml.MapItem{Key: key, Value: sortedYAML(typed[key])})
		}
		return out
	case []any:
		out := make([]any, len(typed))
		for index, item := range typed {
			out[index] = sortedYAML(item)
		}
		return out
	default:
		return value
	}
}

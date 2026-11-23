// Package helmlite renders Helm charts without the Helm SDK (which would
// add some 35 MB to the panel): chart archives, values, templates with the
// sprig and Helm functions, and the Helm v3 release record, so releases the
// panel writes are seen by the helm CLI and the other way round.
package helmlite

import (
	"archive/tar"
	"bytes"
	"compress/gzip"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"path"
	"sort"
	"strings"

	"github.com/goccy/go-yaml"
)

// Limits for one chart archive (including its subcharts).
const (
	MaxArchive = 20 << 20
	maxFiles   = 5000
)

var ErrInvalid = errors.New("invalid chart")

// Metadata is Chart.yaml; the JSON names match Helm's release record.
type Metadata struct {
	Name         string            `json:"name"`
	Home         string            `json:"home,omitempty"`
	Sources      []string          `json:"sources,omitempty"`
	Version      string            `json:"version"`
	Description  string            `json:"description,omitempty"`
	Keywords     []string          `json:"keywords,omitempty"`
	Maintainers  []any             `json:"maintainers,omitempty"`
	Icon         string            `json:"icon,omitempty"`
	APIVersion   string            `json:"apiVersion"`
	Condition    string            `json:"condition,omitempty"`
	Tags         string            `json:"tags,omitempty"`
	AppVersion   string            `json:"appVersion,omitempty"`
	Deprecated   bool              `json:"deprecated,omitempty"`
	Annotations  map[string]string `json:"annotations,omitempty"`
	KubeVersion  string            `json:"kubeVersion,omitempty"`
	Dependencies []*Dependency     `json:"dependencies,omitempty"`
	Type         string            `json:"type,omitempty"`
}

// Dependency is one entry of Chart.yaml dependencies.
type Dependency struct {
	Name         string   `json:"name"`
	Version      string   `json:"version,omitempty"`
	Repository   string   `json:"repository"`
	Condition    string   `json:"condition,omitempty"`
	Tags         []string `json:"tags,omitempty"`
	Enabled      bool     `json:"enabled,omitempty"`
	ImportValues []any    `json:"import-values,omitempty"`
	Alias        string   `json:"alias,omitempty"`
}

// File is a file of a chart; Data is base64 in JSON, as in Helm.
type File struct {
	Name string `json:"name"`
	Data []byte `json:"data"`
}

// Chart is a loaded chart. Subcharts are not part of the JSON (as in Helm).
type Chart struct {
	Metadata  *Metadata      `json:"metadata"`
	Lock      any            `json:"lock"`
	Templates []*File        `json:"templates"`
	Values    map[string]any `json:"values"`
	Schema    []byte         `json:"schema"`
	Files     []*File        `json:"files"`

	CRDs []*File `json:"-"`
	// RawValues is values.yaml as written (with its comments).
	RawValues    []byte   `json:"-"`
	Dependencies []*Chart `json:"-"`
}

// Name is the chart's name (its alias once dependencies are processed).
func (c *Chart) Name() string { return c.Metadata.Name }

// IsLibrary charts only provide named templates.
func (c *Chart) IsLibrary() bool { return c.Metadata.Type == "library" }

const maxSubchartDepth = 5

// LoadArchive reads a chart .tgz.
func LoadArchive(data []byte) (*Chart, error) {
	remaining := 4 * MaxArchive
	return loadArchiveBounded(data, 0, &remaining)
}

func loadArchiveBounded(data []byte, depth int, remaining *int) (*Chart, error) {
	if depth > maxSubchartDepth {
		return nil, fmt.Errorf("%w: subchart nesting too deep", ErrInvalid)
	}
	if len(data) > MaxArchive {
		return nil, fmt.Errorf("%w: the archive is larger than %d MB", ErrInvalid, MaxArchive>>20)
	}
	reader, err := gzip.NewReader(bytes.NewReader(data))
	if err != nil {
		return nil, fmt.Errorf("%w: not a gzip archive", ErrInvalid)
	}
	defer reader.Close()
	files := map[string][]byte{}
	tr := tar.NewReader(io.LimitReader(reader, int64(*remaining)+1))
	for {
		header, err := tr.Next()
		if err == io.EOF {
			break
		}
		if err != nil {
			return nil, fmt.Errorf("%w: %v", ErrInvalid, err)
		}
		if header.Typeflag != tar.TypeReg && header.Typeflag != tar.TypeRegA {
			continue
		}
		name := path.Clean(strings.ReplaceAll(header.Name, "\\", "/"))
		if strings.HasPrefix(name, "/") || strings.HasPrefix(name, "../") || name == ".." {
			return nil, fmt.Errorf("%w: unsafe path %s", ErrInvalid, header.Name)
		}
		// Every chart file sits under one top directory (the chart name).
		_, rest, ok := strings.Cut(name, "/")
		if !ok {
			continue
		}
		body, err := io.ReadAll(io.LimitReader(tr, MaxArchive+1))
		if err != nil {
			return nil, fmt.Errorf("%w: %v", ErrInvalid, err)
		}
		*remaining -= len(body)
		if len(files) >= maxFiles || *remaining < 0 {
			return nil, fmt.Errorf("%w: the chart is too large", ErrInvalid)
		}
		files[rest] = body
	}
	return loadFilesBounded(files, depth, remaining)
}

// loadFiles builds a chart from its files (paths relative to the chart).
func loadFiles(files map[string][]byte) (*Chart, error) {
	remaining := 4 * MaxArchive
	return loadFilesBounded(files, 0, &remaining)
}

func loadFilesBounded(files map[string][]byte, depth int, remaining *int) (*Chart, error) {
	if depth > maxSubchartDepth {
		return nil, fmt.Errorf("%w: subchart nesting too deep", ErrInvalid)
	}
	raw, ok := files["Chart.yaml"]
	if !ok {
		return nil, fmt.Errorf("%w: Chart.yaml is missing", ErrInvalid)
	}
	metadata := &Metadata{}
	if err := decodeYAML(raw, metadata); err != nil {
		return nil, fmt.Errorf("%w: Chart.yaml: %v", ErrInvalid, err)
	}
	if metadata.Name == "" {
		return nil, fmt.Errorf("%w: Chart.yaml has no name", ErrInvalid)
	}
	if metadata.APIVersion == "" {
		metadata.APIVersion = "v1"
	}
	chart := &Chart{Metadata: metadata, Values: map[string]any{}}
	// apiVersion v1 charts keep their dependencies in requirements.yaml.
	if requirements, ok := files["requirements.yaml"]; ok && len(metadata.Dependencies) == 0 {
		var parsed struct {
			Dependencies []*Dependency `json:"dependencies"`
		}
		if decodeYAML(requirements, &parsed) == nil {
			metadata.Dependencies = parsed.Dependencies
		}
	}
	subcharts := map[string]map[string][]byte{}
	names := make([]string, 0, len(files))
	for name := range files {
		names = append(names, name)
	}
	sort.Strings(names)
	for _, name := range names {
		data := files[name]
		switch {
		case name == "Chart.yaml":
		case name == "values.yaml":
			chart.RawValues = data
			values := map[string]any{}
			if err := yaml.Unmarshal(data, &values); err != nil {
				return nil, fmt.Errorf("%w: values.yaml: %v", ErrInvalid, err)
			}
			chart.Values = normalize(values).(map[string]any)
		case name == "values.schema.json":
			chart.Schema = data
		case strings.HasPrefix(name, "templates/"):
			chart.Templates = append(chart.Templates, &File{Name: name, Data: data})
		case strings.HasPrefix(name, "crds/"):
			chart.CRDs = append(chart.CRDs, &File{Name: name, Data: data})
			chart.Files = append(chart.Files, &File{Name: name, Data: data})
		case strings.HasPrefix(name, "charts/"):
			rest := strings.TrimPrefix(name, "charts/")
			if dir, inner, ok := strings.Cut(rest, "/"); ok {
				if subcharts[dir] == nil {
					subcharts[dir] = map[string][]byte{}
				}
				subcharts[dir][inner] = data
				continue
			}
			if strings.HasSuffix(rest, ".tgz") || strings.HasSuffix(rest, ".tar.gz") {
				sub, err := loadArchiveBounded(data, depth+1, remaining)
				if err != nil {
					return nil, fmt.Errorf("subchart %s: %w", rest, err)
				}
				chart.Dependencies = append(chart.Dependencies, sub)
			}
		default:
			chart.Files = append(chart.Files, &File{Name: name, Data: data})
		}
	}
	dirs := make([]string, 0, len(subcharts))
	for dir := range subcharts {
		dirs = append(dirs, dir)
	}
	sort.Strings(dirs)
	for _, dir := range dirs {
		sub, err := loadFilesBounded(subcharts[dir], depth+1, remaining)
		if err != nil {
			return nil, fmt.Errorf("subchart %s: %w", dir, err)
		}
		chart.Dependencies = append(chart.Dependencies, sub)
	}
	return chart, nil
}

// decodeYAML reads YAML into a JSON-tagged struct.
func decodeYAML(data []byte, out any) error {
	var parsed any
	if err := yaml.Unmarshal(data, &parsed); err != nil {
		return err
	}
	encoded, err := json.Marshal(normalize(parsed))
	if err != nil {
		return err
	}
	return json.Unmarshal(encoded, out)
}

// normalize turns YAML maps into map[string]any all the way down.
func normalize(value any) any {
	switch typed := value.(type) {
	case map[string]any:
		for key, item := range typed {
			typed[key] = normalize(item)
		}
		return typed
	case map[any]any:
		out := make(map[string]any, len(typed))
		for key, item := range typed {
			out[fmt.Sprint(key)] = normalize(item)
		}
		return out
	case []any:
		for index, item := range typed {
			typed[index] = normalize(item)
		}
		return typed
	// Helm reads values through JSON, so every number is a float64; charts
	// are written for that (int conversions, "eq" on floats).
	case uint64:
		return float64(typed)
	case int64:
		return float64(typed)
	case int:
		return float64(typed)
	case uint32:
		return float64(typed)
	case int32:
		return float64(typed)
	case float32:
		return float64(typed)
	default:
		return value
	}
}

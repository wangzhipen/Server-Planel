package helmlite

import (
	"bytes"
	"compress/gzip"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"io"
	"strconv"
	"time"
)

// Time is Helm's release time: a zero time is written as "".
type Time struct{ time.Time }

func (t Time) MarshalJSON() ([]byte, error) {
	if t.IsZero() {
		return []byte(`""`), nil
	}
	return json.Marshal(t.Time)
}

func (t *Time) UnmarshalJSON(data []byte) error {
	if string(data) == `""` || string(data) == "null" {
		t.Time = time.Time{}
		return nil
	}
	return json.Unmarshal(data, &t.Time)
}

// Release statuses (Helm's names).
const (
	StatusDeployed     = "deployed"
	StatusSuperseded   = "superseded"
	StatusFailed       = "failed"
	StatusUninstalling = "uninstalling"
)

type Info struct {
	FirstDeployed Time   `json:"first_deployed"`
	LastDeployed  Time   `json:"last_deployed"`
	Deleted       Time   `json:"deleted"`
	Description   string `json:"description"`
	Status        string `json:"status"`
	Notes         string `json:"notes,omitempty"`
}

type HookRun struct {
	StartedAt   Time   `json:"started_at,omitempty"`
	CompletedAt Time   `json:"completed_at,omitempty"`
	Phase       string `json:"phase"`
}

type Hook struct {
	Name           string   `json:"name,omitempty"`
	Kind           string   `json:"kind,omitempty"`
	Path           string   `json:"path,omitempty"`
	Manifest       string   `json:"manifest,omitempty"`
	Events         []string `json:"events,omitempty"`
	LastRun        HookRun  `json:"last_run"`
	Weight         int      `json:"weight,omitempty"`
	DeletePolicies []string `json:"delete_policies,omitempty"`
}

// Release is Helm v3's release record.
type Release struct {
	Name      string         `json:"name,omitempty"`
	Info      *Info          `json:"info,omitempty"`
	Chart     *Chart         `json:"chart,omitempty"`
	Config    map[string]any `json:"config,omitempty"`
	Manifest  string         `json:"manifest,omitempty"`
	Hooks     []*Hook        `json:"hooks,omitempty"`
	Version   int            `json:"version,omitempty"`
	Namespace string         `json:"namespace,omitempty"`
}

// Encode is the storage form: gzipped JSON in base64 (Helm's driver
// format; the Secret's data then base64-encodes it once more).
func Encode(release *Release) (string, error) {
	data, err := json.Marshal(release)
	if err != nil {
		return "", err
	}
	var buffer bytes.Buffer
	writer, _ := gzip.NewWriterLevel(&buffer, gzip.BestCompression)
	if _, err := writer.Write(data); err != nil {
		return "", err
	}
	if err := writer.Close(); err != nil {
		return "", err
	}
	return base64.StdEncoding.EncodeToString(buffer.Bytes()), nil
}

// Decode reads the storage form.
func Decode(text string) (*Release, error) {
	data, err := base64.StdEncoding.DecodeString(text)
	if err != nil {
		return nil, err
	}
	if len(data) > 2 && data[0] == 0x1f && data[1] == 0x8b {
		reader, err := gzip.NewReader(bytes.NewReader(data))
		if err != nil {
			return nil, err
		}
		data, err = io.ReadAll(io.LimitReader(reader, 64<<20))
		if err != nil {
			return nil, err
		}
	}
	release := &Release{}
	if err := json.Unmarshal(data, release); err != nil {
		return nil, err
	}
	return release, nil
}

// SecretName is the Secret that stores one revision.
func SecretName(name string, version int) string {
	return "sh.helm.release.v1." + name + ".v" + strconv.Itoa(version)
}

// Secret is the storage Secret of a release revision.
func Secret(release *Release) (map[string]any, error) {
	encoded, err := Encode(release)
	if err != nil {
		return nil, err
	}
	if len(encoded) > 1000*1024 {
		return nil, fmt.Errorf("%w: the release record is larger than a Secret can hold", ErrInvalid)
	}
	status := ""
	if release.Info != nil {
		status = release.Info.Status
	}
	return map[string]any{
		"apiVersion": "v1", "kind": "Secret", "type": "helm.sh/release.v1",
		"metadata": map[string]any{
			"name": SecretName(release.Name, release.Version), "namespace": release.Namespace,
			"labels": map[string]any{"name": release.Name, "owner": "helm", "status": status, "version": strconv.Itoa(release.Version)},
		},
		"data": map[string]any{"release": base64.StdEncoding.EncodeToString([]byte(encoded))},
	}, nil
}

func base64Std(data []byte) string { return base64.StdEncoding.EncodeToString(data) }

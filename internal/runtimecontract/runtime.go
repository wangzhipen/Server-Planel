// Package runtimecontract describes the immutable build/runtime identity of a
// Panel release.  Values are build variables so the release pipeline can
// inject the commit and build time without maintaining another source of
// truth in JavaScript or deployment scripts.
package runtimecontract

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"sync"

	v8contracts "github.com/dapenginfo/server-panel-v4/contracts"
	"github.com/dapenginfo/server-panel-v4/internal/contract"
	"github.com/dapenginfo/server-panel-v4/internal/feature"
	"github.com/dapenginfo/server-panel-v4/internal/mcp"
)

var (
	// Release builds inject the target version through deploy/build-release.sh;
	// the source default remains on the current V8.9 contract so embedded
	// manifests and local candidate runs have the same identity.
	BuildVersion = "v8.9.0"
	BuildCommit  = "dev"
	BuildTime    = "unknown"
)

const (
	APIVersion           = "v4/v6/v7/v8"
	APIContractVersion   = contract.Version
	AgentProtocolVersion = "v4"
	MinAgentVersion      = "7.0.1"
	// Keep the runtime readiness contract aligned with the latest forward
	// migration. A mismatch makes a freshly opened database permanently
	// report /ready=503 even though migration has completed successfully.
	CurrentSchemaVersion  = 14
	RuntimeEventKeepalive = "runtime.ready"
	// Canonical V7.3 event names. The legacy dotted names remain accepted by
	// the broker so V7.2 browsers can reconnect during a rolling upgrade.
	RuntimeEventVersionChanged        = "version_changed"
	RuntimeEventContractChanged       = "contract_changed"
	RuntimeEventFeatureChanged        = "feature_changed"
	RuntimeEventPermissionChanged     = "permission_changed"
	RuntimeEventAgentChanged          = "agent_changed"
	RuntimeEventHostAdded             = "host.added"
	RuntimeEventHostUpdated           = "host.updated"
	RuntimeEventHostRemoved           = "host.removed"
	RuntimeEventHostOnline            = "host.online"
	RuntimeEventHostOffline           = "host.offline"
	RuntimeEventHostMetricsChanged    = "host.metrics_changed"
	RuntimeEventHostPermissionChanged = "host.permission_changed"
)

type Metadata struct {
	ServerVersion          string `json:"serverVersion"`
	BuildCommit            string `json:"buildCommit"`
	BuildTime              string `json:"buildTime"`
	APIVersion             string `json:"apiVersion"`
	APIContractVersion     string `json:"apiContractVersion"`
	APIContractHash        string `json:"apiContractHash"`
	FrontendVersion        string `json:"frontendVersion"`
	FrontendHash           string `json:"frontendHash"`
	FeatureManifestHash    string `json:"featureManifestHash"`
	MCPContractHash        string `json:"mcpContractHash"`
	ProviderCapabilityHash string `json:"providerCapabilityHash"`
	APIVersionHash         string `json:"apiVersionHash"`
	SchemaHash             string `json:"schemaHash"`
	PluginHash             string `json:"pluginHash"`
	V8ContractHash         string `json:"v8ContractHash"`
	DatabaseSchemaVersion  int    `json:"databaseSchemaVersion"`
	AgentProtocolVersion   string `json:"agentProtocolVersion"`
	MinAgentVersion        string `json:"minAgentVersion"`
	DeployedAt             string `json:"deployedAt"`
}

// Manifest returns the stable, intentionally small runtime identity consumed
// by bootstrap code. Keeping this separate from Metadata lets the HTTP layer
// expose a backwards-compatible nested object while new clients use the flat
// V7.3 manifest fields.
func (m Metadata) Manifest() map[string]any {
	features := feature.Manifest()
	return map[string]any{
		"version":                m.ServerVersion,
		"commit":                 m.BuildCommit,
		"buildTime":              m.BuildTime,
		"apiContractHash":        m.APIContractHash,
		"featureManifestHash":    m.FeatureManifestHash,
		"mcpContractHash":        m.MCPContractHash,
		"providerCapabilityHash": m.ProviderCapabilityHash,
		"apiVersionHash":         m.APIVersionHash,
		"schemaHash":             m.SchemaHash,
		"pluginHash":             m.PluginHash,
		"v8ContractHash":         m.V8ContractHash,
		"frontendHash":           m.FrontendHash,
		"schemaVersion":          m.DatabaseSchemaVersion,
		"agentProtocolVersion":   m.AgentProtocolVersion,
		"featureManifest":        features,
		"frontendVersion":        m.FrontendVersion,
	}
}

func NewMetadata(frontendHash, featureHash string, schemaVersion int) Metadata {
	if schemaVersion <= 0 {
		schemaVersion = CurrentSchemaVersion
	}
	return Metadata{
		ServerVersion:         BuildVersion,
		BuildCommit:           BuildCommit,
		BuildTime:             BuildTime,
		APIVersion:            APIVersion,
		APIContractVersion:    APIContractVersion,
		APIContractHash:       contract.Hash(),
		FrontendVersion:       BuildVersion,
		FrontendHash:          frontendHash,
		FeatureManifestHash:   featureHash,
		MCPContractHash:       mcp.ContractHash(),
		DatabaseSchemaVersion: schemaVersion,
		AgentProtocolVersion:  AgentProtocolVersion,
		MinAgentVersion:       MinAgentVersion,
		DeployedAt:            BuildTime,
		APIVersionHash:        APIVersionHash(),
		SchemaHash:            SchemaHash(),
		PluginHash:            feature.Hash(),
		V8ContractHash:        v8contracts.Hash(),
	}
}

func APIVersionHash() string { return hashString("api-version:" + APIVersion) }

func SchemaHash() string { return hashString("schema-version:" + fmt.Sprint(CurrentSchemaVersion)) }

func hashString(value string) string {
	digest := sha256.Sum256([]byte(value))
	return hex.EncodeToString(digest[:])
}

func HashFS(root fs.FS) (string, error) {
	return HashFSExcluding(root)
}

func HashFSExcluding(root fs.FS, excluded ...string) (string, error) {
	excludedSet := map[string]struct{}{}
	for _, name := range excluded {
		excludedSet[filepath.ToSlash(strings.TrimPrefix(name, "./"))] = struct{}{}
	}
	type entry struct {
		name string
		data []byte
	}
	entries := make([]entry, 0)
	err := fs.WalkDir(root, ".", func(path string, d fs.DirEntry, walkErr error) error {
		if walkErr != nil {
			return walkErr
		}
		if d.IsDir() {
			return nil
		}
		if _, skip := excludedSet[filepath.ToSlash(path)]; skip {
			return nil
		}
		data, err := fs.ReadFile(root, path)
		if err != nil {
			return err
		}
		entries = append(entries, entry{name: filepath.ToSlash(path), data: data})
		return nil
	})
	if err != nil {
		return "", err
	}
	sort.Slice(entries, func(i, j int) bool { return entries[i].name < entries[j].name })
	h := sha256.New()
	for _, item := range entries {
		_, _ = h.Write([]byte(item.name))
		_, _ = h.Write([]byte{0})
		_, _ = h.Write(item.data)
		_, _ = h.Write([]byte{0})
	}
	return hex.EncodeToString(h.Sum(nil)), nil
}

func HashDirectory(path string) string {
	return HashDirectoryExcluding(path)
}

func HashDirectoryExcluding(path string, excluded ...string) string {
	if strings.TrimSpace(path) == "" {
		return ""
	}
	fsys := osDirFS(path)
	hash, err := HashFSExcluding(fsys, excluded...)
	if err != nil {
		return ""
	}
	return hash
}

// osDirFS is kept behind this helper so tests can use HashFS with fstest.MapFS
// without coupling the package to an operating-system path.
func osDirFS(path string) fs.FS {
	return os.DirFS(path)
}

type Event struct {
	Type      string   `json:"type"`
	HostID    string   `json:"hostId,omitempty"`
	Timestamp string   `json:"timestamp,omitempty"`
	Meta      Metadata `json:"meta,omitempty"`
}

type Broker struct {
	mu          sync.RWMutex
	subscribers map[chan Event]struct{}
}

func NewBroker() *Broker { return &Broker{subscribers: map[chan Event]struct{}{}} }

func (b *Broker) Subscribe() (<-chan Event, func()) {
	channel := make(chan Event, 8)
	b.mu.Lock()
	b.subscribers[channel] = struct{}{}
	b.mu.Unlock()
	return channel, func() {
		b.mu.Lock()
		if _, ok := b.subscribers[channel]; ok {
			delete(b.subscribers, channel)
			close(channel)
		}
		b.mu.Unlock()
	}
}

func (b *Broker) Publish(event Event) {
	b.mu.RLock()
	defer b.mu.RUnlock()
	for channel := range b.subscribers {
		select {
		case channel <- event:
		default:
		}
	}
}

func EncodeEvent(event Event) []byte {
	data, _ := json.Marshal(event)
	return data
}

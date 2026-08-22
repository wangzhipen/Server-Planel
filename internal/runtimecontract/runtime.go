// Package runtimecontract describes the immutable build/runtime identity of a
// Panel release.  Values are build variables so the release pipeline can
// inject the commit and build time without maintaining another source of
// truth in JavaScript or deployment scripts.
package runtimecontract

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"io/fs"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"sync"

	"github.com/dapenginfo/server-panel-v4/internal/contract"
)

var (
	BuildVersion = "v7.1.0"
	BuildCommit  = "dev"
	BuildTime    = "unknown"
)

const (
	APIVersion            = "v4/v6/v7"
	APIContractVersion    = contract.Version
	AgentProtocolVersion  = "v4"
	MinAgentVersion       = "7.0.1"
	CurrentSchemaVersion  = 7
	RuntimeEventKeepalive = "runtime.ready"
)

type Metadata struct {
	ServerVersion         string `json:"serverVersion"`
	BuildCommit           string `json:"buildCommit"`
	BuildTime             string `json:"buildTime"`
	APIVersion            string `json:"apiVersion"`
	APIContractVersion    string `json:"apiContractVersion"`
	APIContractHash       string `json:"apiContractHash"`
	FrontendVersion       string `json:"frontendVersion"`
	FrontendHash          string `json:"frontendHash"`
	FeatureManifestHash   string `json:"featureManifestHash"`
	DatabaseSchemaVersion int    `json:"databaseSchemaVersion"`
	AgentProtocolVersion  string `json:"agentProtocolVersion"`
	MinAgentVersion       string `json:"minAgentVersion"`
	DeployedAt            string `json:"deployedAt"`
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
		DatabaseSchemaVersion: schemaVersion,
		AgentProtocolVersion:  AgentProtocolVersion,
		MinAgentVersion:       MinAgentVersion,
		DeployedAt:            BuildTime,
	}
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
	Type string   `json:"type"`
	Meta Metadata `json:"meta,omitempty"`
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

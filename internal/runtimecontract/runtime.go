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
	"regexp"
	"sort"
	"strings"
	"sync"

	v8contracts "github.com/dapenginfo/server-panel-v4/contracts"
	"github.com/dapenginfo/server-panel-v4/internal/contract"
	"github.com/dapenginfo/server-panel-v4/internal/feature"
	"github.com/dapenginfo/server-panel-v4/internal/mcp"
)

var (
	// Release builds inject an explicit candidate/release version through the
	// release pipeline. Development and test binaries must never advertise a
	// historical formal release as their identity.
	BuildVersion = "development"
	BuildCommit  = "dev"
	BuildTime    = "unknown"
	// ProductVersion is the public semantic version from the VERSION file
	// ("1.0.0-rc.1"); BuildVersion stays the internal build identity, whose
	// "rN" is the build number.
	ProductVersion = ""
	// AgentFingerprint hashes the Go source the Agent and Docker broker are
	// built from (cmd/agentfp), so an Agent counts as outdated only when its
	// code changed, not with every panel release.
	AgentFingerprint = ""
)

// DisplayVersion is the version people see: "1.0.0-rc.1 (r368)" for a
// release build, BuildVersion otherwise.
func DisplayVersion() string {
	return displayVersion(ProductVersion, BuildVersion)
}

func displayVersion(product, build string) string {
	if product == "" {
		return build
	}
	if number := buildNumber.FindString(build); number != "" {
		return product + " (" + number[1:] + ")"
	}
	return product
}

var buildNumber = regexp.MustCompile(`-r[0-9]+`)

// AgentVersion is the version an Agent from this build reports: the release
// version, then "+" and the start of the source fingerprint.
func AgentVersion() string {
	if AgentFingerprint == "" {
		return BuildVersion
	}
	fingerprint := AgentFingerprint
	if len(fingerprint) > 10 {
		fingerprint = fingerprint[:10]
	}
	return BuildVersion + "+" + fingerprint
}

const (
	APIVersion            = "v8"
	APIContractVersion    = contract.Version
	AgentProtocolVersion  = "v8"
	MinAgentVersion       = "7.0.1"
	CurrentSchemaVersion  = 28
	RuntimeEventKeepalive = "runtime.ready"
	// Canonical V8 event names. The broker keeps aliases only at the event
	// translation boundary while all public API and client contracts stay V8.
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
	RuntimeEventTaskCreated           = "task.created"
	RuntimeEventTaskProgress          = "task.progress"
	RuntimeEventTaskCompleted         = "task.completed"
	RuntimeEventTaskFailed            = "task.failed"
	RuntimeEventTaskCancelled         = "task.cancelled"
	RuntimeEventSoftwareChanged       = "software.changed"
	RuntimeEventApplicationChanged    = "application.changed"
	RuntimeEventDeploymentChanged     = "deployment.changed"
	RuntimeEventBackupChanged         = "backup.changed"
	RuntimeEventRestoreChanged        = "restore.changed"
	RuntimeEventNotificationCreated   = "notification.created"
	RuntimeEventAIAccepted            = "ai.accepted"
	RuntimeEventAIContext             = "ai.context"
	RuntimeEventAIProvider            = "ai.provider"
	RuntimeEventAITool                = "ai.tool"
	RuntimeEventAIVerification        = "ai.verification"
	RuntimeEventAICompleted           = "ai.completed"
	RuntimeEventAIFailed              = "ai.failed"
)

type Metadata struct {
	ServerVersion          string `json:"serverVersion"`
	ProductVersion         string `json:"productVersion"`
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
	// Network describes the active V8 panel transport. Provider URLs are
	// intentionally absent: the browser never connects to an AI provider.
	PanelScheme     string `json:"panelScheme"`
	PanelBaseURL    string `json:"panelBaseURL"`
	APIBasePath     string `json:"apiBasePath"`
	WebsocketScheme string `json:"websocketScheme"`
	AgentEndpoint   string `json:"agentEndpoint"`
}

// Manifest returns the stable, intentionally small runtime identity consumed
// by bootstrap code. Keeping this separate from Metadata lets the HTTP layer
// expose the nested runtime object while new clients use the flat V8 fields.
func (m Metadata) Manifest() map[string]any {
	features := feature.Manifest()
	return map[string]any{
		"version":                m.ServerVersion,
		"productVersion":         m.ProductVersion,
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
		"panelScheme":            m.PanelScheme,
		"panelBaseURL":           m.PanelBaseURL,
		"apiBasePath":            m.APIBasePath,
		"websocketScheme":        m.WebsocketScheme,
		"agentEndpoint":          m.AgentEndpoint,
	}
}

func NewMetadata(frontendHash, featureHash string, schemaVersion int) Metadata {
	if schemaVersion <= 0 {
		schemaVersion = CurrentSchemaVersion
	}
	return Metadata{
		ServerVersion:         BuildVersion,
		ProductVersion:        ProductVersion,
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
	UserID         string         `json:"-"`
	Type           string         `json:"type"`
	Resource       string         `json:"resource,omitempty"`
	HostID         string         `json:"hostId,omitempty"`
	TaskID         string         `json:"taskId,omitempty"`
	ConversationID string         `json:"conversationId,omitempty"`
	RequestID      string         `json:"requestId,omitempty"`
	Timestamp      string         `json:"timestamp,omitempty"`
	Data           map[string]any `json:"data,omitempty"`
	Meta           Metadata       `json:"meta,omitempty"`
}

type Broker struct {
	mu          sync.RWMutex
	subscribers map[chan Event]subscription
	buffer      int
}

type subscription struct {
	channel chan Event
	userID  string
}

func NewBroker() *Broker { return NewBrokerWithBuffer(64) }

func NewBrokerWithBuffer(buffer int) *Broker {
	if buffer < 8 {
		buffer = 8
	}
	return &Broker{subscribers: map[chan Event]subscription{}, buffer: buffer}
}

func (b *Broker) Subscribe() (<-chan Event, func()) {
	return b.SubscribeFor("")
}

// SubscribeFor scopes user-owned events to one account. Events without a
// UserID remain broadcast (for example host liveness changes visible to every
// user who is separately authorized by the API).
func (b *Broker) SubscribeFor(userID string) (<-chan Event, func()) {
	buffer := 64
	if b != nil && b.buffer > 0 {
		buffer = b.buffer
	}
	channel := make(chan Event, buffer)
	b.mu.Lock()
	b.subscribers[channel] = subscription{channel: channel, userID: userID}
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
	for channel, subscriber := range b.subscribers {
		if event.UserID != "" && subscriber.userID != "" && event.UserID != subscriber.userID {
			continue
		}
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

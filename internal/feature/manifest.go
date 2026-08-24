// Package feature exposes the server-owned feature manifest consumed by the
// browser.  A feature is enabled only when the backend says so; the browser
// never infers support by probing random URLs.
package feature

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"sort"
)

type Item struct {
	Enabled    bool     `json:"enabled"`
	Version    string   `json:"version"`
	Permission string   `json:"permission,omitempty"`
	Capability string   `json:"capability,omitempty"`
	AccessMode []string `json:"accessMode,omitempty"`
}

var definitions = map[string]Item{
	"monitoring":         {Enabled: true, Version: "7.1", Permission: "host-access", Capability: "monitoring", AccessMode: []string{"agent", "direct"}},
	"terminal":           {Enabled: true, Version: "7.1", Permission: "host-access", Capability: "terminal", AccessMode: []string{"agent", "direct"}},
	"files":              {Enabled: true, Version: "7.1", Permission: "host-access", Capability: "files", AccessMode: []string{"agent", "direct"}},
	"transfer":           {Enabled: true, Version: "7.1", Permission: "authenticated", AccessMode: []string{"agent", "direct"}},
	"software":           {Enabled: true, Version: "7.1", Permission: "host-access", Capability: "software", AccessMode: []string{"agent", "direct"}},
	"services":           {Enabled: true, Version: "7.1", Permission: "host-access", Capability: "services", AccessMode: []string{"agent", "direct"}},
	"processes":          {Enabled: true, Version: "7.1", Permission: "host-access", Capability: "processes", AccessMode: []string{"agent", "direct"}},
	"cron":               {Enabled: true, Version: "7.1", Permission: "host-access", Capability: "cron", AccessMode: []string{"agent", "direct"}},
	"network":            {Enabled: true, Version: "7.1", Permission: "host-access", Capability: "network", AccessMode: []string{"agent", "direct"}},
	"docker":             {Enabled: true, Version: "7.1", Permission: "host-access", Capability: "docker", AccessMode: []string{"agent", "direct"}},
	"compose":            {Enabled: true, Version: "7.1", Permission: "host-access", Capability: "docker", AccessMode: []string{"agent", "direct"}},
	"apps":               {Enabled: true, Version: "7.1", Permission: "authenticated"},
	"website":            {Enabled: true, Version: "7.1", Permission: "host-access", Capability: "website", AccessMode: []string{"agent", "direct"}},
	"database":           {Enabled: true, Version: "7.1", Permission: "host-access", Capability: "database", AccessMode: []string{"agent", "direct"}},
	"backup":             {Enabled: true, Version: "7.1", Permission: "authenticated"},
	"plugins":            {Enabled: true, Version: "7.1", Permission: "authenticated"},
	"automation":         {Enabled: true, Version: "7.1", Permission: "authenticated"},
	"ai":                 {Enabled: true, Version: "7.1", Permission: "authenticated"},
	"users":              {Enabled: true, Version: "7.1", Permission: "admin"},
	"settings":           {Enabled: true, Version: "7.1", Permission: "admin"},
	"diagnostics":        {Enabled: true, Version: "7.2", Permission: "admin"},
	"updates":            {Enabled: true, Version: "7.2", Permission: "admin"},
	"runtimeConsistency": {Enabled: true, Version: "7.3", Permission: "authenticated"},
	"aiHealthInspector":  {Enabled: true, Version: "7.3", Permission: "host-access", Capability: "monitoring", AccessMode: []string{"agent", "direct"}},
	"aiIncidentAnalysis": {Enabled: true, Version: "7.3", Permission: "host-access", Capability: "monitoring", AccessMode: []string{"agent", "direct"}},
	"aiKnowledge":        {Enabled: true, Version: "7.3", Permission: "authenticated"},
	"backupPolicies":     {Enabled: true, Version: "7.3", Permission: "admin"},
	"pluginFramework":    {Enabled: true, Version: "7.3", Permission: "authenticated"},
	"multiHost":          {Enabled: true, Version: "7.4", Permission: "authenticated"},
	"hostGroups":         {Enabled: true, Version: "7.4", Permission: "authenticated"},
	"batchOperations":    {Enabled: true, Version: "7.4", Permission: "host-access"},
	"appMarketplace":     {Enabled: true, Version: "7.4", Permission: "authenticated"},
	"appLifecycle":       {Enabled: true, Version: "7.4", Permission: "host-access", Capability: "docker"},
	"pluginMarketplace":  {Enabled: true, Version: "7.4", Permission: "admin"},
	"pluginContract":     {Enabled: true, Version: "7.4", Permission: "authenticated"},
	"notifications":      {Enabled: true, Version: "7.4", Permission: "authenticated"},
	"globalSearch":       {Enabled: true, Version: "7.4", Permission: "authenticated"},
	"quickActions":       {Enabled: true, Version: "7.4", Permission: "authenticated"},
	"aiMultiHost":        {Enabled: true, Version: "7.4", Permission: "host-access"},
	"aiAppAssistant":     {Enabled: true, Version: "7.4", Permission: "host-access"},
	"hostSSE":            {Enabled: true, Version: "7.4", Permission: "authenticated"},
	"mcpConnectors":      {Enabled: true, Version: "7.5", Permission: "authenticated", Capability: "mcp.tools"},
}

func Manifest() map[string]Item {
	result := make(map[string]Item, len(definitions))
	for key, item := range definitions {
		item.AccessMode = append([]string(nil), item.AccessMode...)
		result[key] = item
	}
	return result
}

func Hash() string {
	keys := make([]string, 0, len(definitions))
	for key := range definitions {
		keys = append(keys, key)
	}
	sort.Strings(keys)
	ordered := make([]struct {
		Name string `json:"name"`
		Item Item   `json:"item"`
	}, 0, len(keys))
	for _, key := range keys {
		ordered = append(ordered, struct {
			Name string `json:"name"`
			Item Item   `json:"item"`
		}{Name: key, Item: definitions[key]})
	}
	data, _ := json.Marshal(ordered)
	hash := sha256.Sum256(data)
	return hex.EncodeToString(hash[:])
}

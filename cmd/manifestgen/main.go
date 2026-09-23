package main

import (
	"bytes"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"

	v8contracts "github.com/dapenginfo/server-panel-v4/contracts"
	"github.com/dapenginfo/server-panel-v4/internal/contract"
	"github.com/dapenginfo/server-panel-v4/internal/feature"
	"github.com/dapenginfo/server-panel-v4/internal/mcp"
	runtimecontract "github.com/dapenginfo/server-panel-v4/internal/runtimecontract"
)

type manifest struct {
	FrontendVersion     string `json:"frontendVersion"`
	BuildCommit         string `json:"buildCommit"`
	APIContractHash     string `json:"apiContractHash"`
	AssetHash           string `json:"assetHash"`
	FeatureManifestHash string `json:"featureManifestHash"`
	MCPContractHash     string `json:"mcpContractHash"`
	APIVersionHash      string `json:"apiVersionHash"`
	SchemaHash          string `json:"schemaHash"`
	PluginHash          string `json:"pluginHash"`
	V8ContractHash      string `json:"v8ContractHash"`
}

type reactManifest struct {
	FrontendHash    string `json:"frontendHash"`
	FrontendVersion string `json:"frontendVersion"`
	BuildCommit     string `json:"buildCommit"`
	APIContractHash string `json:"apiContractHash"`
	V8ContractHash  string `json:"v8ContractHash"`
}

func main() {
	root := strings.TrimSpace(os.Getenv("SERVER_PANEL_STATIC_ROOT"))
	if root == "" {
		root = filepath.Join("web", "static")
	}
	root = filepath.Clean(root)
	frontendVersion := env("SERVER_PANEL_VERSION", runtimecontract.BuildVersion)
	buildCommit := env("SERVER_PANEL_COMMIT", runtimecontract.BuildCommit)
	assetHash := runtimecontract.HashFrontendDirectory(root)
	item := manifest{FrontendVersion: frontendVersion, BuildCommit: buildCommit, APIContractHash: contract.Hash(), AssetHash: assetHash, FeatureManifestHash: feature.Hash(), MCPContractHash: mcp.ContractHash(), APIVersionHash: runtimecontract.APIVersionHash(), SchemaHash: runtimecontract.SchemaHash(), PluginHash: feature.Hash(), V8ContractHash: v8contracts.Hash()}
	data, err := json.MarshalIndent(item, "", "  ")
	if err != nil {
		panic(err)
	}
	data = append(data, '\n')
	if err := writeIfChanged(filepath.Join(root, "frontend-manifest.json"), data); err != nil {
		panic(err)
	}
	if info, statErr := os.Stat(filepath.Join(root, "react", "index.html")); statErr == nil && !info.IsDir() {
		reactData, marshalErr := json.MarshalIndent(reactManifest{FrontendHash: assetHash, FrontendVersion: frontendVersion, BuildCommit: buildCommit, APIContractHash: contract.Hash(), V8ContractHash: v8contracts.Hash()}, "", "  ")
		if marshalErr != nil {
			panic(marshalErr)
		}
		reactData = append(reactData, '\n')
		if writeErr := writeIfChanged(filepath.Join(root, "react", "frontend-manifest.json"), reactData); writeErr != nil {
			panic(writeErr)
		}
	}
}

func writeIfChanged(path string, data []byte) error {
	if existing, err := os.ReadFile(path); err == nil && bytes.Equal(existing, data) {
		return nil
	}
	return os.WriteFile(path, data, 0o644)
}

func env(key, fallback string) string {
	if value := os.Getenv(key); value != "" {
		return value
	}
	return fallback
}

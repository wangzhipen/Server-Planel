package main

import (
	"encoding/json"
	"os"
	"path/filepath"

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
	root := filepath.Join("web", "static")
	frontendVersion := env("SERVER_PANEL_VERSION", runtimecontract.BuildVersion)
	buildCommit := env("SERVER_PANEL_COMMIT", runtimecontract.BuildCommit)
	assetHash := runtimecontract.HashFrontendDirectory(root)
	item := manifest{FrontendVersion: frontendVersion, BuildCommit: buildCommit, APIContractHash: contract.Hash(), AssetHash: assetHash, FeatureManifestHash: feature.Hash(), MCPContractHash: mcp.ContractHash(), APIVersionHash: runtimecontract.APIVersionHash(), SchemaHash: runtimecontract.SchemaHash(), PluginHash: feature.Hash(), V8ContractHash: v8contracts.Hash()}
	data, err := json.MarshalIndent(item, "", "  ")
	if err != nil {
		panic(err)
	}
	data = append(data, '\n')
	if err := os.WriteFile(filepath.Join(root, "frontend-manifest.json"), data, 0o644); err != nil {
		panic(err)
	}
	if info, statErr := os.Stat(filepath.Join(root, "react", "index.html")); statErr == nil && !info.IsDir() {
		reactData, marshalErr := json.MarshalIndent(reactManifest{FrontendHash: assetHash, FrontendVersion: frontendVersion, BuildCommit: buildCommit, APIContractHash: contract.Hash(), V8ContractHash: v8contracts.Hash()}, "", "  ")
		if marshalErr != nil {
			panic(marshalErr)
		}
		reactData = append(reactData, '\n')
		if writeErr := os.WriteFile(filepath.Join(root, "react", "frontend-manifest.json"), reactData, 0o644); writeErr != nil {
			panic(writeErr)
		}
	}
}

func env(key, fallback string) string {
	if value := os.Getenv(key); value != "" {
		return value
	}
	return fallback
}

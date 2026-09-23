package main

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"os"
	"path/filepath"
	"testing"

	"github.com/dapenginfo/server-panel-v4/internal/contract"
	"github.com/dapenginfo/server-panel-v4/internal/feature"
	runtimecontract "github.com/dapenginfo/server-panel-v4/internal/runtimecontract"
)

func TestVerifyRejectsStaleArtifactHash(t *testing.T) {
	root := t.TempDir()
	static := filepath.Join(root, "web", "static")
	if err := os.MkdirAll(filepath.Join(static, "generated"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(static, "index.js"), []byte("current"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(static, "generated", "api-contract.js"), []byte("contract"), 0o644); err != nil {
		t.Fatal(err)
	}
	panel := []byte("panel")
	if err := os.WriteFile(filepath.Join(root, "server-panel"), panel, 0o755); err != nil {
		t.Fatal(err)
	}
	assetHash := runtimecontract.HashFrontendDirectory(static)
	binaryHash := sha256.Sum256(panel)
	frontend := frontendManifest{FrontendVersion: "v8-test", BuildCommit: "abc123", APIContractHash: contract.Hash(), AssetHash: assetHash, FeatureManifestHash: feature.Hash()}
	writeJSON(t, filepath.Join(static, "frontend-manifest.json"), frontend)
	release := releaseManifest{Version: "v8-test", Commit: "abc123", BinaryHash: hex.EncodeToString(binaryHash[:]), FrontendHash: "stale", ContractHash: contract.Hash(), FeatureManifestHash: feature.Hash(), AgentProtocol: "v8", SchemaVersion: runtimecontract.CurrentSchemaVersion}
	writeJSON(t, filepath.Join(root, "release-manifest.json"), release)
	if err := verify(root); err == nil {
		t.Fatal("verify accepted a stale frontend hash")
	}
}

func TestVerifyAcceptsConsistentArtifactAndRejectsSchemaMismatch(t *testing.T) {
	root := t.TempDir()
	static := filepath.Join(root, "web", "static")
	if err := os.MkdirAll(filepath.Join(static, "generated"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(static, "index.js"), []byte("current"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(static, "generated", "api-contract.js"), []byte("contract"), 0o644); err != nil {
		t.Fatal(err)
	}
	panel := []byte("panel")
	panelPath := filepath.Join(root, "server-panel")
	if err := os.WriteFile(panelPath, panel, 0o755); err != nil {
		t.Fatal(err)
	}
	assetHash := runtimecontract.HashFrontendDirectory(static)
	binaryHash := sha256.Sum256(panel)
	frontend := frontendManifest{FrontendVersion: "v8-test", BuildCommit: "abc123", APIContractHash: contract.Hash(), AssetHash: assetHash, FeatureManifestHash: feature.Hash()}
	writeJSON(t, filepath.Join(static, "frontend-manifest.json"), frontend)
	release := releaseManifest{Version: "v8-test", Commit: "abc123", BinaryHash: hex.EncodeToString(binaryHash[:]), FrontendHash: assetHash, ContractHash: contract.Hash(), FeatureManifestHash: feature.Hash(), AgentProtocol: "v8", SchemaVersion: runtimecontract.CurrentSchemaVersion}
	writeJSON(t, filepath.Join(root, "release-manifest.json"), release)
	if err := verify(root); err != nil {
		t.Fatalf("verify rejected consistent artifact: %v", err)
	}

	release.SchemaVersion--
	writeJSON(t, filepath.Join(root, "release-manifest.json"), release)
	if err := verify(root); err == nil {
		t.Fatal("verify accepted a release manifest with a stale database schema version")
	}
}

func TestVerifyRejectsDevelopmentIdentity(t *testing.T) {
	root := t.TempDir()
	static := filepath.Join(root, "web", "static")
	if err := os.MkdirAll(filepath.Join(static, "generated"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(static, "generated", "api-contract.js"), []byte("contract"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(root, "server-panel"), []byte("panel"), 0o755); err != nil {
		t.Fatal(err)
	}
	writeJSON(t, filepath.Join(static, "frontend-manifest.json"), frontendManifest{FrontendVersion: "development", BuildCommit: "abc123", APIContractHash: contract.Hash(), AssetHash: runtimecontract.HashFrontendDirectory(static), FeatureManifestHash: feature.Hash()})
	writeJSON(t, filepath.Join(root, "release-manifest.json"), releaseManifest{Version: "development", Commit: "abc123", BinaryHash: "abc", FrontendHash: "abc", ContractHash: contract.Hash(), FeatureManifestHash: feature.Hash(), AgentProtocol: "v8", SchemaVersion: runtimecontract.CurrentSchemaVersion})
	if err := verify(root); err == nil {
		t.Fatal("verify accepted a development identity")
	}
}

func writeJSON(t *testing.T, path string, value any) {
	t.Helper()
	data, err := json.Marshal(value)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, data, 0o644); err != nil {
		t.Fatal(err)
	}
}

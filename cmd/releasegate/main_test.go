package main

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"testing/fstest"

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
	writeInstallerFixture(t, root)
	if err := os.WriteFile(filepath.Join(static, "index.js"), []byte("current"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(static, "generated", "api-contract.js"), []byte("contract"), 0o644); err != nil {
		t.Fatal(err)
	}
	schemaPath := writeSchemaFixture(t, root)
	panel := []byte("panel")
	if err := os.WriteFile(filepath.Join(root, "server-panel"), panel, 0o755); err != nil {
		t.Fatal(err)
	}
	agentHash, brokerHash, vmExecutorHash := writeRuntimeBinaryFixtures(t, root)
	assetHash := runtimecontract.HashFrontendDirectory(static)
	binaryHash := sha256.Sum256(panel)
	frontend := frontendManifest{FrontendVersion: "v8-test", BuildCommit: "abc123", APIContractHash: contract.Hash(), AssetHash: assetHash, FeatureManifestHash: feature.Hash()}
	writeJSON(t, filepath.Join(static, "frontend-manifest.json"), frontend)
	release := releaseManifest{Version: "v8-test", Commit: "abc123", BinaryHash: hex.EncodeToString(binaryHash[:]), AgentBinaryHash: agentHash, DockerBrokerHash: brokerHash, VMExecutorHash: vmExecutorHash, FrontendHash: "stale", ContractHash: contract.Hash(), FeatureManifestHash: feature.Hash(), AgentProtocol: "v8", SchemaVersion: runtimecontract.CurrentSchemaVersion, PostgresSchemaHash: hashFixture(t, schemaPath)}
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
	writeInstallerFixture(t, root)
	if err := os.WriteFile(filepath.Join(static, "index.js"), []byte("current"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(static, "generated", "api-contract.js"), []byte("contract"), 0o644); err != nil {
		t.Fatal(err)
	}
	schemaPath := writeSchemaFixture(t, root)
	panel := []byte("panel")
	panelPath := filepath.Join(root, "server-panel")
	if err := os.WriteFile(panelPath, panel, 0o755); err != nil {
		t.Fatal(err)
	}
	agentHash, brokerHash, vmExecutorHash := writeRuntimeBinaryFixtures(t, root)
	assetHash := runtimecontract.HashFrontendDirectory(static)
	binaryHash := sha256.Sum256(panel)
	frontend := frontendManifest{FrontendVersion: "v8-test", BuildCommit: "abc123", APIContractHash: contract.Hash(), AssetHash: assetHash, FeatureManifestHash: feature.Hash()}
	writeJSON(t, filepath.Join(static, "frontend-manifest.json"), frontend)
	release := releaseManifest{Version: "v8-test", Commit: "abc123", BinaryHash: hex.EncodeToString(binaryHash[:]), AgentBinaryHash: agentHash, DockerBrokerHash: brokerHash, VMExecutorHash: vmExecutorHash, FrontendHash: assetHash, ContractHash: contract.Hash(), FeatureManifestHash: feature.Hash(), AgentProtocol: "v8", SchemaVersion: runtimecontract.CurrentSchemaVersion, PostgresSchemaHash: hashFixture(t, schemaPath)}
	writeJSON(t, filepath.Join(root, "release-manifest.json"), release)
	if err := verify(root); err != nil {
		t.Fatalf("verify rejected consistent artifact: %v", err)
	}
	release.VMExecutorHash = "stale"
	writeJSON(t, filepath.Join(root, "release-manifest.json"), release)
	if err := verify(root); err == nil || !strings.Contains(err.Error(), "VM executor binary hash mismatch") {
		t.Fatalf("verify accepted a mismatched VM executor: %v", err)
	}
	release.VMExecutorHash = vmExecutorHash
	writeJSON(t, filepath.Join(root, "release-manifest.json"), release)
	if err := os.WriteFile(filepath.Join(root, "deploy", "agent", "install-docker-broker.sh"), []byte("#!/bin/sh\r\nset -eu\r\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := verify(root); err == nil || !strings.Contains(err.Error(), "Unix LF") {
		t.Fatalf("verify accepted a CRLF deployment script: %v", err)
	}
	writeInstallerFixture(t, root)

	release.SchemaVersion--
	writeJSON(t, filepath.Join(root, "release-manifest.json"), release)
	if err := verify(root); err == nil {
		t.Fatal("verify accepted a release manifest with a stale database schema version")
	}
	release.SchemaVersion = runtimecontract.CurrentSchemaVersion
	if err := os.WriteFile(schemaPath, []byte("changed schema"), 0o644); err != nil {
		t.Fatal(err)
	}
	writeJSON(t, filepath.Join(root, "release-manifest.json"), release)
	if err := verify(root); err == nil {
		t.Fatal("verify accepted a PostgreSQL schema that differs from the release hash")
	}
}

func TestVerifyRejectsDevelopmentIdentity(t *testing.T) {
	root := t.TempDir()
	static := filepath.Join(root, "web", "static")
	if err := os.MkdirAll(filepath.Join(static, "generated"), 0o755); err != nil {
		t.Fatal(err)
	}
	writeInstallerFixture(t, root)
	if err := os.WriteFile(filepath.Join(static, "generated", "api-contract.js"), []byte("contract"), 0o644); err != nil {
		t.Fatal(err)
	}
	schemaPath := writeSchemaFixture(t, root)
	if err := os.WriteFile(filepath.Join(root, "server-panel"), []byte("panel"), 0o755); err != nil {
		t.Fatal(err)
	}
	agentHash, brokerHash, vmExecutorHash := writeRuntimeBinaryFixtures(t, root)
	writeJSON(t, filepath.Join(static, "frontend-manifest.json"), frontendManifest{FrontendVersion: "development", BuildCommit: "abc123", APIContractHash: contract.Hash(), AssetHash: runtimecontract.HashFrontendDirectory(static), FeatureManifestHash: feature.Hash()})
	writeJSON(t, filepath.Join(root, "release-manifest.json"), releaseManifest{Version: "development", Commit: "abc123", BinaryHash: "abc", AgentBinaryHash: agentHash, DockerBrokerHash: brokerHash, VMExecutorHash: vmExecutorHash, FrontendHash: "abc", ContractHash: contract.Hash(), FeatureManifestHash: feature.Hash(), AgentProtocol: "v8", SchemaVersion: runtimecontract.CurrentSchemaVersion, PostgresSchemaHash: hashFixture(t, schemaPath)})
	if err := verify(root); err == nil || !strings.Contains(err.Error(), "explicit candidate") {
		t.Fatal("verify accepted a development identity")
	}
}

func TestVerifyEmbeddedFrontendHash(t *testing.T) {
	assets := fstest.MapFS{"index.js": &fstest.MapFile{Data: []byte("staged bundle")}}
	hash, err := runtimecontract.HashFrontendFS(assets)
	if err != nil {
		t.Fatal(err)
	}
	if err := verifyEmbeddedFrontendHash(hash, assets); err != nil {
		t.Fatalf("verify accepted embedded hash mismatch: %v", err)
	}
	if err := verifyEmbeddedFrontendHash("stale", assets); err == nil {
		t.Fatal("verify accepted an embedded frontend that differs from the release manifest")
	}
}

func TestVerifySHA256Sums(t *testing.T) {
	root := t.TempDir()
	// Absent SHA256SUMS keeps compatibility with older fixtures.
	if err := verifySHA256Sums(root); err != nil {
		t.Fatalf("unexpected error when SHA256SUMS is absent: %v", err)
	}
	extra := []byte("windows-agent")
	if err := os.WriteFile(filepath.Join(root, "server-panel-agent.exe"), extra, 0o755); err != nil {
		t.Fatal(err)
	}
	sums := hashBytes(extra) + "  server-panel-agent.exe\n"
	if err := os.WriteFile(filepath.Join(root, "SHA256SUMS"), []byte(sums), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := verifySHA256Sums(root); err != nil {
		t.Fatalf("valid SHA256SUMS rejected: %v", err)
	}
	if err := os.WriteFile(filepath.Join(root, "SHA256SUMS"), []byte(strings.Repeat("0", 64)+"  server-panel-agent.exe\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := verifySHA256Sums(root); err == nil || !strings.Contains(err.Error(), "mismatch") {
		t.Fatalf("expected SHA256SUMS mismatch error, got: %v", err)
	}
	if err := os.WriteFile(filepath.Join(root, "SHA256SUMS"), []byte(strings.Repeat("0", 64)+"  ../escape\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := verifySHA256Sums(root); err == nil || !strings.Contains(err.Error(), "unsafe") {
		t.Fatalf("expected unsafe path error, got: %v", err)
	}
}

func writeRuntimeBinaryFixtures(t *testing.T, root string) (string, string, string) {
	t.Helper()
	agent := []byte("agent")
	broker := []byte("restricted-docker-broker")
	vmExecutor := []byte("restricted-vm-executor")
	if err := os.WriteFile(filepath.Join(root, "server-panel-agent"), agent, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(root, "server-panel-docker-broker"), broker, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(root, "server-panel-vm-executor"), vmExecutor, 0o755); err != nil {
		t.Fatal(err)
	}
	return hashBytes(agent), hashBytes(broker), hashBytes(vmExecutor)
}

func hashBytes(data []byte) string {
	digest := sha256.Sum256(data)
	return hex.EncodeToString(digest[:])
}

func writeSchemaFixture(t *testing.T, root string) string {
	t.Helper()
	path := filepath.Join(root, "internal", "migration", "postgres_schema.sql")
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte("CREATE TABLE schema_version(version integer); INSERT INTO schema_version VALUES (18);"), 0o644); err != nil {
		t.Fatal(err)
	}
	return path
}

func writeInstallerFixture(t *testing.T, root string) {
	t.Helper()
	path := filepath.Join(root, "deploy", "agent", "install-docker-broker.sh")
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte("#!/bin/sh\nset -eu\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	vmInstaller := filepath.Join(root, "deploy", "agent", "install-vm-executor.sh")
	if err := os.WriteFile(vmInstaller, []byte("#!/bin/sh\nset -eu\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	vmUnit := filepath.Join(root, "deploy", "systemd", "server-panel-vm-executor.service")
	if err := os.MkdirAll(filepath.Dir(vmUnit), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(vmUnit, []byte("[Unit]\nDescription=VM executor\n"), 0o644); err != nil {
		t.Fatal(err)
	}
}

func hashFixture(t *testing.T, path string) string {
	t.Helper()
	hash, err := sha256File(path)
	if err != nil {
		t.Fatal(err)
	}
	return hash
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

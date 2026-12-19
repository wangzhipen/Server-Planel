// Command releasegate validates a staged V8 release directory before it is
// archived or switched into production. It deliberately hashes the copied
// artifact tree, rather than the source tree, so a stale or incomplete
// package fails before deployment.
package main

import (
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"flag"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"strings"

	"github.com/dapenginfo/server-panel-v4/internal/contract"
	"github.com/dapenginfo/server-panel-v4/internal/feature"
	runtimecontract "github.com/dapenginfo/server-panel-v4/internal/runtimecontract"
	webassets "github.com/dapenginfo/server-panel-v4/web"
)

type frontendManifest struct {
	FrontendVersion     string `json:"frontendVersion"`
	BuildCommit         string `json:"buildCommit"`
	APIContractHash     string `json:"apiContractHash"`
	AssetHash           string `json:"assetHash"`
	FeatureManifestHash string `json:"featureManifestHash"`
}

type releaseManifest struct {
	Version             string `json:"version"`
	Commit              string `json:"commit"`
	BinaryHash          string `json:"binaryHash"`
	AgentBinaryHash     string `json:"agentBinaryHash"`
	DockerBrokerHash    string `json:"dockerBrokerHash"`
	VMExecutorHash      string `json:"vmExecutorHash"`
	FrontendHash        string `json:"frontendHash"`
	ContractHash        string `json:"contractHash"`
	FeatureManifestHash string `json:"featureManifestHash"`
	AgentProtocol       string `json:"agentProtocol"`
	SchemaVersion       int    `json:"schemaVersion"`
	PostgresSchemaHash  string `json:"postgresSchemaHash"`
}

func main() {
	root := flag.String("root", ".", "staged release directory")
	printSchemaVersion := flag.Bool("print-schema-version", false, "print the runtime schema version and exit")
	flag.Parse()
	if *printSchemaVersion {
		fmt.Println(runtimecontract.CurrentSchemaVersion)
		return
	}
	if err := verify(filepath.Clean(*root)); err != nil {
		fmt.Fprintln(os.Stderr, "release gate: FAIL:", err)
		os.Exit(1)
	}
	if err := verifyEmbeddedFrontend(filepath.Clean(*root)); err != nil {
		fmt.Fprintln(os.Stderr, "release gate: FAIL:", err)
		os.Exit(1)
	}
	fmt.Println("release gate: PASS")
}

func verify(root string) error {
	staticRoot := filepath.Join(root, "web", "static")
	panelPath := filepath.Join(root, "server-panel")
	agentPath := filepath.Join(root, "server-panel-agent")
	dockerBrokerPath := filepath.Join(root, "server-panel-docker-broker")
	vmExecutorPath := filepath.Join(root, "server-panel-vm-executor")
	frontendPath := filepath.Join(staticRoot, "frontend-manifest.json")
	releasePath := filepath.Join(root, "release-manifest.json")
	schemaPath := filepath.Join(root, "internal", "migration", "postgres_schema.sql")
	installerPath := filepath.Join(root, "deploy", "agent", "install-docker-broker.sh")
	vmInstallerPath := filepath.Join(root, "deploy", "agent", "install-vm-executor.sh")
	vmUnitPath := filepath.Join(root, "deploy", "systemd", "server-panel-vm-executor.service")
	for _, path := range []string{panelPath, agentPath, dockerBrokerPath, vmExecutorPath, frontendPath, releasePath, schemaPath, installerPath, vmInstallerPath, vmUnitPath, filepath.Join(staticRoot, "generated", "api-contract.js")} {
		if info, err := os.Stat(path); err != nil || info.IsDir() {
			return fmt.Errorf("required release file missing: %s", path)
		}
	}
	installer, err := os.ReadFile(installerPath)
	if err != nil {
		return fmt.Errorf("read Docker broker installer: %w", err)
	}
	if bytes.Contains(installer, []byte{'\r'}) {
		return fmt.Errorf("Docker broker installer must use Unix LF line endings")
	}
	vmInstaller, err := os.ReadFile(vmInstallerPath)
	if err != nil {
		return fmt.Errorf("read VM executor installer: %w", err)
	}
	if bytes.Contains(vmInstaller, []byte{'\r'}) {
		return fmt.Errorf("VM executor installer must use Unix LF line endings")
	}
	var frontend frontendManifest
	if err := readJSON(frontendPath, &frontend); err != nil {
		return fmt.Errorf("parse frontend manifest: %w", err)
	}
	var release releaseManifest
	if err := readJSON(releasePath, &release); err != nil {
		return fmt.Errorf("parse release manifest: %w", err)
	}
	if release.Version == "" || release.Commit == "" || release.BinaryHash == "" || release.AgentBinaryHash == "" || release.DockerBrokerHash == "" || release.VMExecutorHash == "" || release.FrontendHash == "" || release.ContractHash == "" || release.FeatureManifestHash == "" || release.AgentProtocol != "v8" || release.PostgresSchemaHash == "" {
		return fmt.Errorf("release manifest is incomplete or not V8")
	}
	if release.Version == "development" || release.Version == "dev" || release.Commit == "development" || release.Commit == "dev" || release.Commit == "unknown" {
		return fmt.Errorf("release identity must be an explicit candidate or release")
	}
	if release.SchemaVersion != runtimecontract.CurrentSchemaVersion {
		return fmt.Errorf("release schema version mismatch: release=%d runtime=%d", release.SchemaVersion, runtimecontract.CurrentSchemaVersion)
	}
	actualSchemaHash, err := sha256File(schemaPath)
	if err != nil {
		return fmt.Errorf("hash bundled PostgreSQL schema: %w", err)
	}
	if release.PostgresSchemaHash != actualSchemaHash {
		return fmt.Errorf("bundled PostgreSQL schema hash mismatch: release=%s computed=%s", release.PostgresSchemaHash, actualSchemaHash)
	}
	if frontend.FrontendVersion != release.Version || frontend.BuildCommit != release.Commit {
		return fmt.Errorf("release identity %s/%s does not match frontend %s/%s", release.Version, release.Commit, frontend.FrontendVersion, frontend.BuildCommit)
	}
	assetHash := runtimecontract.HashFrontendDirectory(staticRoot)
	if assetHash == "" || assetHash != frontend.AssetHash || assetHash != release.FrontendHash {
		return fmt.Errorf("frontend asset hash mismatch: release=%s frontend=%s computed=%s", release.FrontendHash, frontend.AssetHash, assetHash)
	}
	if frontend.APIContractHash != contract.Hash() || release.ContractHash != frontend.APIContractHash {
		return fmt.Errorf("API contract hash mismatch")
	}
	if frontend.FeatureManifestHash != feature.Hash() || release.FeatureManifestHash != frontend.FeatureManifestHash {
		return fmt.Errorf("feature manifest hash mismatch")
	}
	actualBinary, err := sha256File(panelPath)
	if err != nil {
		return fmt.Errorf("hash panel binary: %w", err)
	}
	if actualBinary != release.BinaryHash {
		return fmt.Errorf("panel binary hash mismatch: release=%s computed=%s", release.BinaryHash, actualBinary)
	}
	actualAgentHash, err := sha256File(agentPath)
	if err != nil || actualAgentHash != release.AgentBinaryHash {
		return fmt.Errorf("Agent binary hash mismatch")
	}
	actualBrokerHash, err := sha256File(dockerBrokerPath)
	if err != nil || actualBrokerHash != release.DockerBrokerHash {
		return fmt.Errorf("Docker broker binary hash mismatch")
	}
	actualVMExecutorHash, err := sha256File(vmExecutorPath)
	if err != nil || actualVMExecutorHash != release.VMExecutorHash {
		return fmt.Errorf("VM executor binary hash mismatch")
	}
	if err := verifySHA256Sums(root); err != nil {
		return err
	}
	return nil
}

// verifySHA256Sums checks every binary listed in SHA256SUMS when present,
// covering shipped artifacts beyond the four core fields in release-manifest.json
// (such as server-panel-agent.exe, ARM64 builds, migrate, admin, and panelctl).
func verifySHA256Sums(root string) error {
	sumsPath := filepath.Join(root, "SHA256SUMS")
	data, err := os.ReadFile(sumsPath)
	if os.IsNotExist(err) {
		return nil
	}
	if err != nil {
		return fmt.Errorf("read SHA256SUMS: %w", err)
	}
	checked := 0
	for lineNo, raw := range strings.Split(string(data), "\n") {
		line := strings.TrimSpace(raw)
		if line == "" {
			continue
		}
		parts := strings.Fields(line)
		if len(parts) < 2 {
			return fmt.Errorf("invalid SHA256SUMS entry at line %d", lineNo+1)
		}
		expected := strings.ToLower(parts[0])
		name := strings.TrimPrefix(parts[1], "*")
		clean := filepath.Clean(name)
		if filepath.IsAbs(clean) || clean == "." || strings.HasPrefix(clean, "..") || strings.Contains(name, "/") || strings.Contains(name, "\\") {
			return fmt.Errorf("unsafe SHA256SUMS path at line %d: %s", lineNo+1, name)
		}
		actual, err := sha256File(filepath.Join(root, clean))
		if err != nil {
			return fmt.Errorf("hash SHA256SUMS entry %s: %w", clean, err)
		}
		if actual != expected {
			return fmt.Errorf("SHA256SUMS mismatch for %s: expected=%s computed=%s", clean, expected, actual)
		}
		checked++
	}
	if checked == 0 {
		return fmt.Errorf("SHA256SUMS is empty")
	}
	return nil
}

func verifyEmbeddedFrontend(root string) error {
	data, err := os.ReadFile(filepath.Join(root, "release-manifest.json"))
	if err != nil {
		return fmt.Errorf("read release manifest for embedded frontend check: %w", err)
	}
	var release releaseManifest
	if err := json.Unmarshal(data, &release); err != nil {
		return fmt.Errorf("parse release manifest for embedded frontend check: %w", err)
	}
	assets, err := fs.Sub(webassets.StaticFS, "static")
	if err != nil {
		return fmt.Errorf("open embedded static assets: %w", err)
	}
	return verifyEmbeddedFrontendHash(release.FrontendHash, assets)
}

func verifyEmbeddedFrontendHash(expected string, assets fs.FS) error {
	actual, err := runtimecontract.HashFrontendFS(assets)
	if err != nil {
		return fmt.Errorf("hash embedded frontend: %w", err)
	}
	if expected == "" || actual != expected {
		return fmt.Errorf("embedded frontend hash mismatch: release=%s embedded=%s", expected, actual)
	}
	return nil
}

func readJSON(path string, target any) error {
	data, err := os.ReadFile(path)
	if err != nil {
		return err
	}
	return json.Unmarshal(data, target)
}

func sha256File(path string) (string, error) {
	data, err := os.ReadFile(path)
	if err != nil {
		return "", err
	}
	digest := sha256.Sum256(data)
	return hex.EncodeToString(digest[:]), nil
}

// Command releasegate validates a staged V8 release directory before it is
// archived or switched into production. It deliberately hashes the copied
// artifact tree, rather than the source tree, so a stale or incomplete
// package fails before deployment.
package main

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"flag"
	"fmt"
	"os"
	"path/filepath"

	"github.com/dapenginfo/server-panel-v4/internal/contract"
	"github.com/dapenginfo/server-panel-v4/internal/feature"
	runtimecontract "github.com/dapenginfo/server-panel-v4/internal/runtimecontract"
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
	FrontendHash        string `json:"frontendHash"`
	ContractHash        string `json:"contractHash"`
	FeatureManifestHash string `json:"featureManifestHash"`
	AgentProtocol       string `json:"agentProtocol"`
	SchemaVersion       int    `json:"schemaVersion"`
}

func main() {
	root := flag.String("root", ".", "staged release directory")
	flag.Parse()
	if err := verify(filepath.Clean(*root)); err != nil {
		fmt.Fprintln(os.Stderr, "release gate: FAIL:", err)
		os.Exit(1)
	}
	fmt.Println("release gate: PASS")
}

func verify(root string) error {
	staticRoot := filepath.Join(root, "web", "static")
	panelPath := filepath.Join(root, "server-panel")
	frontendPath := filepath.Join(staticRoot, "frontend-manifest.json")
	releasePath := filepath.Join(root, "release-manifest.json")
	for _, path := range []string{panelPath, frontendPath, releasePath, filepath.Join(staticRoot, "generated", "api-contract.js")} {
		if info, err := os.Stat(path); err != nil || info.IsDir() {
			return fmt.Errorf("required release file missing: %s", path)
		}
	}
	var frontend frontendManifest
	if err := readJSON(frontendPath, &frontend); err != nil {
		return fmt.Errorf("parse frontend manifest: %w", err)
	}
	var release releaseManifest
	if err := readJSON(releasePath, &release); err != nil {
		return fmt.Errorf("parse release manifest: %w", err)
	}
	if release.Version == "" || release.Commit == "" || release.BinaryHash == "" || release.FrontendHash == "" || release.ContractHash == "" || release.FeatureManifestHash == "" || release.AgentProtocol != "v8" {
		return fmt.Errorf("release manifest is incomplete or not V8")
	}
	if release.Version == "development" || release.Version == "dev" || release.Commit == "development" || release.Commit == "dev" || release.Commit == "unknown" {
		return fmt.Errorf("release identity must be an explicit candidate or release")
	}
	if release.SchemaVersion != runtimecontract.CurrentSchemaVersion {
		return fmt.Errorf("release schema version mismatch: release=%d runtime=%d", release.SchemaVersion, runtimecontract.CurrentSchemaVersion)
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

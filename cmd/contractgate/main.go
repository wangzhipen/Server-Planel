// Command contractgate verifies that generated browser contract artifacts are
// committed together with the Go route registry. It never rewrites files.
package main

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strings"

	v8contracts "github.com/dapenginfo/server-panel-v4/contracts"
	"github.com/dapenginfo/server-panel-v4/internal/contract"
	"github.com/dapenginfo/server-panel-v4/internal/feature"
	runtimecontract "github.com/dapenginfo/server-panel-v4/internal/runtimecontract"
)

func main() {
	root := "."
	verifyCurrentFrontendBoundary(root)
	generatedPath := filepath.Join(root, "web", "static", "generated", "api-contract.js")
	generated, err := os.ReadFile(generatedPath)
	if err != nil {
		fail("read generated contract", err)
	}
	if strings.TrimSpace(string(generated)) != strings.TrimSpace(contract.JavaScript()) {
		fail("generated api contract is stale; run go run ./cmd/contractgen", nil)
	}
	manifestPath := filepath.Join(root, "web", "static", "frontend-manifest.json")
	manifestBytes, err := os.ReadFile(manifestPath)
	if err != nil {
		fail("read frontend manifest", err)
	}
	var manifest struct {
		APIContractHash string `json:"apiContractHash"`
		AssetHash       string `json:"assetHash"`
		APIVersionHash  string `json:"apiVersionHash"`
		SchemaHash      string `json:"schemaHash"`
		PluginHash      string `json:"pluginHash"`
		V8ContractHash  string `json:"v8ContractHash"`
	}
	if err := json.Unmarshal(manifestBytes, &manifest); err != nil {
		fail("parse frontend manifest", err)
	}
	if manifest.APIContractHash != contract.Hash() {
		fail(fmt.Sprintf("frontend manifest contract hash %s != %s", manifest.APIContractHash, contract.Hash()), nil)
	}
	if manifest.APIVersionHash != runtimecontract.APIVersionHash() || manifest.SchemaHash != runtimecontract.SchemaHash() || manifest.PluginHash != feature.Hash() || manifest.V8ContractHash != v8contracts.Hash() {
		fail("frontend manifest V8 runtime contract hashes are stale", nil)
	}
	for _, generatedPath := range []string{
		filepath.Join(root, "frontend", "api", "generated", "hosts.d.ts"),
		filepath.Join(root, "frontend", "api", "generated", "v8.d.ts"),
		filepath.Join(root, "internal", "api", "generated", "host.go"),
		filepath.Join(root, "internal", "api", "generated", "routes.go"),
		filepath.Join(root, "web", "static", "generated", "v8-hosts-api.js"),
		filepath.Join(root, "web", "static", "generated", "v8-api.js"),
	} {
		data, readErr := os.ReadFile(generatedPath)
		if readErr != nil || !strings.Contains(string(data), v8contracts.Hash()) {
			fail("generated V8 artifacts are stale: "+generatedPath, readErr)
		}
	}
	assetHash := runtimecontract.HashFrontendDirectory(filepath.Join(root, "web", "static"))
	if manifest.AssetHash != assetHash {
		fail(fmt.Sprintf("frontend manifest asset hash %s != %s", manifest.AssetHash, assetHash), nil)
	}
	fmt.Println("contract gate: PASS", contract.Hash())
}

func verifyCurrentFrontendBoundary(root string) {
	for _, directory := range []string{filepath.Join(root, "frontend", "src"), filepath.Join(root, "frontend", "api", "generated")} {
		err := filepath.WalkDir(directory, func(path string, entry os.DirEntry, walkErr error) error {
			if walkErr != nil {
				return walkErr
			}
			if entry.IsDir() || !isFrontendSource(path) {
				return nil
			}
			data, err := os.ReadFile(path)
			if err != nil {
				return err
			}
			lower := strings.ToLower(string(data))
			for _, forbidden := range []string{"/api/v4", "/api/v7", "/ws/v4", "legacybridge"} {
				if strings.Contains(lower, forbidden) {
					fail("current React frontend contains legacy dependency: "+path+" -> "+forbidden, nil)
				}
			}
			return nil
		})
		if err != nil {
			fail("scan current React frontend boundary: "+directory, err)
		}
	}
}

func isFrontendSource(path string) bool {
	ext := strings.ToLower(filepath.Ext(path))
	switch ext {
	case ".ts", ".tsx", ".js", ".jsx", ".mjs", ".cjs":
		return true
	default:
		return false
	}
}

func fail(message string, err error) {
	if err != nil {
		fmt.Fprintf(os.Stderr, "contract gate: FAIL: %s: %v\n", message, err)
	} else {
		fmt.Fprintln(os.Stderr, "contract gate: FAIL:", message)
	}
	os.Exit(1)
}

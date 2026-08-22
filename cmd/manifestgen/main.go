package main

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"io/fs"
	"os"
	"path/filepath"
	"sort"

	"github.com/dapenginfo/server-panel-v4/internal/contract"
	"github.com/dapenginfo/server-panel-v4/internal/feature"
	runtimecontract "github.com/dapenginfo/server-panel-v4/internal/runtimecontract"
)

type manifest struct {
	FrontendVersion     string `json:"frontendVersion"`
	BuildCommit         string `json:"buildCommit"`
	APIContractHash     string `json:"apiContractHash"`
	AssetHash           string `json:"assetHash"`
	FeatureManifestHash string `json:"featureManifestHash"`
}

func main() {
	root := filepath.Join("web", "static")
	assetHash := hashAssets(root)
	item := manifest{FrontendVersion: env("SERVER_PANEL_VERSION", runtimecontract.BuildVersion), BuildCommit: env("SERVER_PANEL_COMMIT", runtimecontract.BuildCommit), APIContractHash: contract.Hash(), AssetHash: assetHash, FeatureManifestHash: feature.Hash()}
	data, err := json.MarshalIndent(item, "", "  ")
	if err != nil {
		panic(err)
	}
	data = append(data, '\n')
	if err := os.WriteFile(filepath.Join(root, "frontend-manifest.json"), data, 0o644); err != nil {
		panic(err)
	}
}

func env(key, fallback string) string {
	if value := os.Getenv(key); value != "" {
		return value
	}
	return fallback
}

func hashAssets(root string) string {
	type entry struct {
		name string
		data []byte
	}
	entries := []entry{}
	_ = filepath.WalkDir(root, func(path string, item fs.DirEntry, err error) error {
		if err != nil || item.IsDir() || filepath.Base(path) == "frontend-manifest.json" {
			return err
		}
		data, readErr := os.ReadFile(path)
		if readErr != nil {
			return readErr
		}
		entries = append(entries, entry{name: filepath.ToSlash(path), data: data})
		return nil
	})
	sort.Slice(entries, func(i, j int) bool { return entries[i].name < entries[j].name })
	hash := sha256.New()
	for _, item := range entries {
		_, _ = hash.Write([]byte(item.name))
		_, _ = hash.Write([]byte{0})
		_, _ = hash.Write(item.data)
		_, _ = hash.Write([]byte{0})
	}
	return hex.EncodeToString(hash.Sum(nil))
}

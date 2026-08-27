package runtimecontract

import (
	"io/fs"
	"strings"
)

const (
	// FrontendManifestPath is excluded because it records the hash of the
	// artifact it describes. The React manifest is excluded for the same
	// reason; both manifests are metadata, not hash input.
	FrontendManifestPath      = "frontend-manifest.json"
	ReactFrontendManifestPath = "react/frontend-manifest.json"
)

func HashFrontendFS(root fs.FS) (string, error) {
	return HashFSExcluding(root, FrontendManifestPath, ReactFrontendManifestPath)
}

func HashFrontendDirectory(path string) string {
	if strings.TrimSpace(path) == "" {
		return ""
	}
	hash, err := HashFrontendFS(osDirFS(path))
	if err != nil {
		return ""
	}
	return hash
}

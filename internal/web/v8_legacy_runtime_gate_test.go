package web

import (
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"testing"
)

func TestV8ReactRuntimeHasNoLegacyTransportDependencies(t *testing.T) {
	legacy := []string{"/api/v4", "/api/v6", "/api/v7", "/ws/v4", "/ws/v7", "/api/v8/core"}
	frontendRoot := filepath.Join("..", "..", "frontend", "src")
	err := filepath.WalkDir(frontendRoot, func(path string, entry os.DirEntry, walkErr error) error {
		if walkErr != nil {
			return walkErr
		}
		if entry.IsDir() || strings.HasSuffix(entry.Name(), ".test.ts") || strings.HasSuffix(entry.Name(), ".test.tsx") {
			return nil
		}
		ext := strings.ToLower(filepath.Ext(entry.Name()))
		if ext != ".ts" && ext != ".tsx" && ext != ".js" && ext != ".jsx" {
			return nil
		}
		data, readErr := os.ReadFile(path)
		if readErr != nil {
			return readErr
		}
		for _, marker := range legacy {
			if strings.Contains(string(data), marker) {
				t.Errorf("V8 source %s contains legacy transport marker %q", path, marker)
			}
		}
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}

	indexPath := filepath.Join("..", "..", "web", "static", "react", "index.html")
	index, err := os.ReadFile(indexPath)
	if err != nil {
		t.Fatal(err)
	}
	assetPattern := regexp.MustCompile(`(?:src|href)="([^"]+)"`)
	for _, match := range assetPattern.FindAllStringSubmatch(string(index), -1) {
		asset := strings.TrimPrefix(match[1], "/static/react/")
		assetPath := filepath.Join(filepath.Dir(indexPath), asset)
		data, readErr := os.ReadFile(assetPath)
		if readErr != nil {
			t.Fatalf("current V8 asset %s is missing: %v", asset, readErr)
		}
		for _, marker := range legacy {
			if strings.Contains(string(data), marker) {
				t.Errorf("current V8 entry asset %s contains legacy marker %q", asset, marker)
			}
		}
	}
}

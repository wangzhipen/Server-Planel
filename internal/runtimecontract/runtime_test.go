package runtimecontract

import (
	"testing"
	testingfs "testing/fstest"
)

func TestHashFSExcludingUsesStableRelativePathsAndExcludesManifest(t *testing.T) {
	first := testingfs.MapFS{
		"api-contract.js":        &testingfs.MapFile{Data: []byte("contract")},
		"frontend-manifest.json": &testingfs.MapFile{Data: []byte("manifest-v1")},
		"react/app.js":           &testingfs.MapFile{Data: []byte("app")},
	}
	second := testingfs.MapFS{
		"api-contract.js":        &testingfs.MapFile{Data: []byte("contract")},
		"frontend-manifest.json": &testingfs.MapFile{Data: []byte("manifest-v2")},
		"react/app.js":           &testingfs.MapFile{Data: []byte("app")},
	}
	firstHash, err := HashFSExcluding(first, "frontend-manifest.json")
	if err != nil {
		t.Fatal(err)
	}
	secondHash, err := HashFSExcluding(second, "frontend-manifest.json")
	if err != nil {
		t.Fatal(err)
	}
	if firstHash == "" || firstHash != secondHash {
		t.Fatalf("manifest changed the asset hash: first=%q second=%q", firstHash, secondHash)
	}
	withManifest, err := HashFS(first)
	if err != nil {
		t.Fatal(err)
	}
	if withManifest == firstHash {
		t.Fatal("HashFS should retain the historical include-all behavior")
	}
}

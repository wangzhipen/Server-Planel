package runtimecontract

import (
	"testing"
	"testing/fstest"
)

func TestFrontendHashReleaseBuildTest(t *testing.T) {
	first := fstest.MapFS{
		"assets/app.js":                &fstest.MapFile{Data: []byte("release")},
		"frontend-manifest.json":       &fstest.MapFile{Data: []byte(`{"assetHash":"old"}`)},
		"react/frontend-manifest.json": &fstest.MapFile{Data: []byte(`{"frontendHash":"old"}`)},
	}
	hash, err := HashFrontendFS(first)
	if err != nil || len(hash) != 64 {
		t.Fatalf("release hash=%q err=%v", hash, err)
	}
	second := fstest.MapFS{
		"assets/app.js":                &fstest.MapFile{Data: []byte("release")},
		"frontend-manifest.json":       &fstest.MapFile{Data: []byte(`{"assetHash":"new"}`)},
		"react/frontend-manifest.json": &fstest.MapFile{Data: []byte(`{"frontendHash":"new"}`)},
	}
	other, err := HashFrontendFS(second)
	if err != nil || hash != other {
		t.Fatalf("metadata changed release hash: first=%q second=%q err=%v", hash, other, err)
	}
}

func TestFrontendHashDeterministicTest(t *testing.T) {
	artifact := fstest.MapFS{
		"assets/app.js":    &fstest.MapFile{Data: []byte("app")},
		"assets/style.css": &fstest.MapFile{Data: []byte("style")},
	}
	first, err := HashFrontendFS(artifact)
	if err != nil {
		t.Fatal(err)
	}
	second, err := HashFrontendFS(artifact)
	if err != nil {
		t.Fatal(err)
	}
	if first == "" || first != second {
		t.Fatalf("hash is not deterministic: first=%q second=%q", first, second)
	}
}

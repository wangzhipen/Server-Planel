package main

import (
	"os"
	"path/filepath"

	"github.com/dapenginfo/server-panel-v4/internal/contract"
)

func main() {
	path := filepath.Join("web", "static", "generated", "api-contract.js")
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		panic(err)
	}
	if err := os.WriteFile(path, []byte(contract.JavaScript()), 0o644); err != nil {
		panic(err)
	}
}

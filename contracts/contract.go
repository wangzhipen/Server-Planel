package contracts

import (
	"crypto/sha256"
	"embed"
	"encoding/hex"
)

//go:embed host.yaml
var files embed.FS

func HostYAML() []byte {
	data, _ := files.ReadFile("host.yaml")
	return data
}

func Hash() string {
	digest := sha256.Sum256(HostYAML())
	return hex.EncodeToString(digest[:])
}

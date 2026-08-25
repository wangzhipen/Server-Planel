package runtimecontract

import (
	"encoding/json"
	"testing"
)

func TestV8RuntimeManifestContainsVersionSchemaPluginAndContractHashes(t *testing.T) {
	metadata := NewMetadata("frontend", "plugin", CurrentSchemaVersion)
	if metadata.APIVersionHash == "" || metadata.SchemaHash == "" || metadata.PluginHash == "" || metadata.V8ContractHash == "" {
		t.Fatalf("metadata hashes missing: %+v", metadata)
	}
	encoded, err := json.Marshal(metadata.Manifest())
	if err != nil {
		t.Fatal(err)
	}
	for _, marker := range []string{"apiVersionHash", "schemaHash", "pluginHash", "v8ContractHash"} {
		if !containsJSONMarker(encoded, marker) {
			t.Fatalf("manifest missing %s: %s", marker, encoded)
		}
	}
}

func containsJSONMarker(data []byte, marker string) bool {
	for index := 0; index+len(marker) <= len(data); index++ {
		if string(data[index:index+len(marker)]) == marker {
			return true
		}
	}
	return false
}

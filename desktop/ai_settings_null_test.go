//go:build windows

package main

import (
	"encoding/json"
	"testing"
)

// The page takes these as lists: a null one broke the whole client settings
// on computers without an AI working folder.
func TestAIStateListsAreNeverNull(t *testing.T) {
	t.Setenv("LOCALAPPDATA", t.TempDir())
	before := listAIRoots()
	setAIRoots(nil)
	t.Cleanup(func() { setAIRoots(before) })
	raw, err := json.Marshal((&App{config: &Config{}}).aiState("p"))
	if err != nil {
		t.Fatal(err)
	}
	var state map[string]any
	_ = json.Unmarshal(raw, &state)
	for _, key := range []string{"folders", "sites", "terminals"} {
		if _, ok := state[key].([]any); !ok {
			t.Errorf("%s is %v", key, state[key])
		}
	}
}

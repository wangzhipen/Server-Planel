package ai

import (
	"strings"
	"testing"
)

func TestResolveToolNameAcceptsNearMisses(t *testing.T) {
	names := map[string]string{"host_list": "host.list", "service_restart": "service.restart"}
	for input, want := range map[string]string{
		"host_list":           "host.list",
		"host.list":           "host.list",
		"functions.host_list": "host.list",
		"Service_Restart":     "service.restart",
		"service-restart":     "service.restart",
	} {
		got, ok := resolveToolName(names, input)
		if !ok || got != want {
			t.Fatalf("resolveToolName(%q) = %q, %v; want %q", input, got, ok, want)
		}
	}
	if _, ok := resolveToolName(names, "shell_exec"); ok {
		t.Fatal("an unknown tool must not resolve")
	}
}

func TestUnknownToolHintListsRegisteredNames(t *testing.T) {
	hint := unknownToolHint("shell_exec", map[string]string{"b_tool": "b", "a_tool": "a"})
	if !strings.Contains(hint, "shell_exec") || !strings.Contains(hint, "a_tool, b_tool") {
		t.Fatalf("hint = %q", hint)
	}
}

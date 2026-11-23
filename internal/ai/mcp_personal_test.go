package ai

import (
	"context"
	"testing"
)

func TestParseMCPFileValidationAndFingerprint(t *testing.T) {
	raw := `{
		"mcpServers": {
			"ok-http": {"url": "https://mcp.example.com/v1", "headers": {"Authorization": "Bearer secret"}},
			"ok-stdio": {"command": "npx", "args": ["-y", "@modelcontextprotocol/server-github"], "env": {"GITHUB_TOKEN": "tok"}},
			"bad-both": {"command": "npx", "url": "https://example.com"},
			"bad-scheme": {"url": "file:///etc/passwd"},
			"bad name": {"url": "https://example.com"}
		}
	}`
	servers, err := ParseMCPFile(raw)
	if err != nil {
		t.Fatalf("ParseMCPFile: %v", err)
	}
	byName := map[string]PersonalMCP{}
	for _, s := range servers {
		byName[s.Name] = s
	}
	if byName["ok-http"].Problem != "" || byName["ok-http"].Transport != "http" || byName["ok-http"].Fingerprint == "" {
		t.Fatalf("ok-http unexpected: %+v", byName["ok-http"])
	}
	if byName["ok-stdio"].Problem != "" || byName["ok-stdio"].Transport != "stdio" {
		t.Fatalf("ok-stdio unexpected: %+v", byName["ok-stdio"])
	}
	if byName["bad-both"].Problem == "" {
		t.Fatalf("bad-both should report a problem")
	}
	if byName["bad-scheme"].Problem == "" {
		t.Fatalf("bad-scheme should reject file:// URL")
	}
	if byName["bad name"].Problem == "" {
		t.Fatalf("bad name should reject space in name")
	}
}

func TestForgetExtensionFilesForUserOnlyDropsTargetUser(t *testing.T) {
	ForgetExtensionFiles()
	extensionCache.Lock()
	extensionCache.items["u1|dev1|w1"] = extensionEntry{}
	extensionCache.items["u2|dev2|w2"] = extensionEntry{}
	extensionCache.Unlock()

	ForgetExtensionFilesForUser("u1")

	extensionCache.Lock()
	defer extensionCache.Unlock()
	if _, ok := extensionCache.items["u1|dev1|w1"]; ok {
		t.Fatal("u1 cache entry should have been cleared")
	}
	if _, ok := extensionCache.items["u2|dev2|w2"]; !ok {
		t.Fatal("u2 cache entry must not be cleared by u1 refresh")
	}
	_ = context.Background()
}

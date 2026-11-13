package aieval

import (
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"testing"
)

// The AI safety gates, formerly scripts/ai-*-gate.ps1 (plan A8): each names
// the controls a file must keep, so removing one fails CI on any platform.
// The behaviour behind them is tested in internal/ai, internal/aiops and
// internal/api, which run with the rest of `go test ./...`.

func source(t *testing.T, path string) string {
	t.Helper()
	raw, err := os.ReadFile(filepath.Join("..", "..", filepath.FromSlash(path)))
	if err != nil {
		t.Fatalf("%s: %v", path, err)
	}
	return string(raw)
}

func requireAll(t *testing.T, gate, path string, needles ...string) {
	t.Helper()
	text := source(t, path)
	for _, needle := range needles {
		if !strings.Contains(text, needle) {
			t.Errorf("%s: %s no longer has %q", gate, path, needle)
		}
	}
}

func TestContextBudgetGate(t *testing.T) {
	requireAll(t, "context budget", "internal/ai/context_builder.go", "DefaultContextBudget", "boundedRecentMessages", "MemoryChars", "ToolSchemaChars", "EvidenceChars")
	if !regexp.MustCompile(`Limit:\s*12`).MatchString(source(t, "internal/ai/context_builder.go")) {
		t.Error("context budget: relevant memory retrieval is not bounded (Limit: 12)")
	}
}

func TestMemorySecurityGate(t *testing.T) {
	requireAll(t, "memory security", "internal/ai/memory.go", "ErrMemorySensitive", "deleted_at", "expires_at", "Retrieve", "scope_id")
	if regexp.MustCompile(`(?i)SELECT\s+\*\s+FROM\s+ai_memory_entries`).MatchString(source(t, "internal/ai/memory.go")) {
		t.Error("memory security: memory retrieval must name its columns")
	}
	requireAll(t, "memory security", "internal/api/ai_handler.go", "ListMemory", "DeleteMemory")
	if service := source(t, "internal/service/ai/service.go"); !strings.Contains(service, "AuthorizeHost") && !strings.Contains(service, "authorizeHost") {
		t.Error("memory security: host authorization is gone from the AI service")
	}
}

func TestStreamingContractGate(t *testing.T) {
	requireAll(t, "streaming contract", "internal/ai/stream.go", "v8-ping", "Flush", "context.Canceled", "RequestID", "provider_first_byte")
	requireAll(t, "streaming contract", "internal/api/ai_handler.go", "text/event-stream")
}

func TestOpsPlanGate(t *testing.T) {
	for _, path := range []string{"internal/aiops/model.go", "internal/aiops/service.go", "internal/aiops/store.go"} {
		source(t, path)
	}
	requireAll(t, "AI Ops plan", "contracts/ai.yaml", "ai.ops.plan", "ai.ops.detail", "ai.ops.execute", "ai.ops.observe", "ai.ops.cancel")
}

func TestOpsConfirmationGate(t *testing.T) {
	requireAll(t, "AI Ops confirmation", "internal/aiops/service.go", "WaitingConfirmation", "ConfirmationToken", "gateway.Plan", "gateway.Confirm", "ErrConfirmation")
}

func TestOpsVerificationGate(t *testing.T) {
	requireAll(t, "AI Ops verification", "internal/aiops/service.go", "VERIFY_FAILED", "Verification", "WaitingTask", "VERIFICATION_REQUIRED", "pendingTask")
}

func TestOpsSafetyGate(t *testing.T) {
	requireAll(t, "AI Ops safety", "internal/aiops/service.go", "ErrTargetRequired", "ToolAvailable", "actor.Role", "s.gateway.Invoke")
	if regexp.MustCompile(`exec\.Command|/bin/sh|powershell\.exe`).MatchString(source(t, "internal/aiops/service.go")) {
		t.Error("AI Ops safety: the orchestration must not run shell commands itself")
	}
}

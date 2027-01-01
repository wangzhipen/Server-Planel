package ai

import (
	"context"
	"io"
	"strings"
	"testing"
	"time"

	core "github.com/dapenginfo/server-panel-v4/internal/ai"
	"github.com/dapenginfo/server-panel-v4/internal/hosts"
)

type fakeEngine struct{}

func (fakeEngine) Providers() []core.Provider { return []core.Provider{{ID: "p1"}} }
func (fakeEngine) CreateConversation(context.Context, string, string, string) (core.Conversation, error) {
	return core.Conversation{ID: "c1"}, nil
}
func (fakeEngine) ListConversations(context.Context, string, int, int) ([]core.Conversation, int, error) {
	return []core.Conversation{}, 0, nil
}
func (fakeEngine) GetConversation(context.Context, string, string) (core.Conversation, error) {
	return core.Conversation{ID: "c1"}, nil
}
func (fakeEngine) UpdateConversation(context.Context, string, string, string, string) (core.Conversation, error) {
	return core.Conversation{ID: "c1"}, nil
}
func (fakeEngine) DeleteConversation(context.Context, string, string) error { return nil }
func (fakeEngine) Messages(context.Context, string, string, int, int) ([]core.Message, error) {
	return nil, nil
}
func (fakeEngine) UsageSummary(context.Context, string, time.Time) (core.UsageSummary, error) {
	return core.UsageSummary{}, nil
}
func (fakeEngine) Stream(context.Context, string, core.ChatRequest, io.Writer) error { return nil }
func (fakeEngine) ProviderCapability(context.Context, string, string) (core.CapabilityReport, bool) {
	return core.CapabilityReport{Tools: false, Fallback: true}, true
}
func (fakeEngine) TestProviderCapabilities(context.Context, string, string) (core.CapabilityReport, error) {
	return core.CapabilityReport{}, nil
}
func (fakeEngine) ProviderCapabilityOverride(context.Context, string, string) (core.ProviderCapabilityOverride, bool) {
	return core.ProviderCapabilityOverride{}, false
}
func (fakeEngine) CreateProviderCapabilityOverride(context.Context, string, string, bool, string, string, time.Duration) (core.ProviderCapabilityOverride, error) {
	return core.ProviderCapabilityOverride{}, nil
}
func (fakeEngine) DeleteProviderCapabilityOverride(context.Context, string, string) error { return nil }

type fakeProviders struct{}

func (fakeProviders) List(context.Context) []core.ProviderPublic {
	return []core.ProviderPublic{{ID: "p1"}}
}
func (fakeProviders) Get(context.Context, string) (core.ProviderPublic, bool) {
	return core.ProviderPublic{}, false
}
func (fakeProviders) Save(context.Context, string, core.ProviderInput) (core.ProviderPublic, error) {
	return core.ProviderPublic{ID: "p1"}, nil
}
func (fakeProviders) Delete(context.Context, string) error { return nil }
func (fakeProviders) Test(context.Context, string) error   { return nil }

type fakeHostAccess struct{}

func (fakeHostAccess) AuthorizeHost(hosts.User, string) (hosts.Host, error) {
	return hosts.Host{ID: "host-1"}, nil
}

type diagnosticEngine struct {
	request core.ChatRequest
}

func (e *diagnosticEngine) Providers() []core.Provider { return nil }
func (e *diagnosticEngine) CreateConversation(context.Context, string, string, string) (core.Conversation, error) {
	return core.Conversation{}, nil
}
func (e *diagnosticEngine) ListConversations(context.Context, string, int, int) ([]core.Conversation, int, error) {
	return nil, 0, nil
}
func (e *diagnosticEngine) GetConversation(context.Context, string, string) (core.Conversation, error) {
	return core.Conversation{}, nil
}
func (e *diagnosticEngine) UpdateConversation(context.Context, string, string, string, string) (core.Conversation, error) {
	return core.Conversation{}, nil
}
func (e *diagnosticEngine) DeleteConversation(context.Context, string, string) error { return nil }
func (e *diagnosticEngine) Messages(context.Context, string, string, int, int) ([]core.Message, error) {
	return nil, nil
}
func (e *diagnosticEngine) UsageSummary(context.Context, string, time.Time) (core.UsageSummary, error) {
	return core.UsageSummary{}, nil
}
func (e *diagnosticEngine) Stream(_ context.Context, _ string, request core.ChatRequest, output io.Writer) error {
	e.request = request
	_, err := io.WriteString(output, `data: {"type":"delta","content":"diagnostic report"}`+"\n\n"+`data: {"type":"done"}`+"\n\n")
	return err
}
func (e *diagnosticEngine) ProviderCapability(context.Context, string, string) (core.CapabilityReport, bool) {
	return core.CapabilityReport{}, true
}
func (e *diagnosticEngine) TestProviderCapabilities(context.Context, string, string) (core.CapabilityReport, error) {
	return core.CapabilityReport{}, nil
}
func (e *diagnosticEngine) ProviderCapabilityOverride(context.Context, string, string) (core.ProviderCapabilityOverride, bool) {
	return core.ProviderCapabilityOverride{}, false
}
func (e *diagnosticEngine) CreateProviderCapabilityOverride(context.Context, string, string, bool, string, string, time.Duration) (core.ProviderCapabilityOverride, error) {
	return core.ProviderCapabilityOverride{}, nil
}
func (e *diagnosticEngine) DeleteProviderCapabilityOverride(context.Context, string, string) error {
	return nil
}

type denyingHostAccess struct{}

func (denyingHostAccess) AuthorizeHost(_ hosts.User, hostID string) (hosts.Host, error) {
	if hostID == "denied" {
		return hosts.Host{}, hosts.ErrDenied
	}
	return hosts.Host{ID: hostID}, nil
}

func TestDiagnosticUsesReadOnlyWorkflowAndHostPermission(t *testing.T) {
	engine := &diagnosticEngine{}
	service := NewService(engine, nil, denyingHostAccess{})
	result, err := service.Diagnose(context.Background(), hosts.User{ID: "member-1", Role: "member"}, DiagnosticRequest{Kind: "host", HostID: "host-1"})
	if err != nil {
		t.Fatal(err)
	}
	if !engine.request.Headless || engine.request.Autonomy != core.HeadlessReadOnly || engine.request.Memory == nil || *engine.request.Memory {
		t.Fatal("diagnostic must use read-only execution with memory disabled")
	}
	if !result.ReadOnly || result.Report != "diagnostic report" || engine.request.ContextType != "ai-diagnostic.host" || len(engine.request.Messages) != 1 {
		t.Fatalf("diagnostic result/request = %#v %#v", result, engine.request)
	}
	if !strings.Contains(engine.request.Messages[0].Content, "CPU") || !strings.Contains(engine.request.Messages[0].Content, "只读") {
		t.Fatalf("diagnostic prompt did not preserve read-only host scope: %q", engine.request.Messages[0].Content)
	}
	if _, err := service.Diagnose(context.Background(), hosts.User{ID: "member-1", Role: "member"}, DiagnosticRequest{Kind: "host", HostID: "denied"}); err != hosts.ErrDenied {
		t.Fatalf("denied diagnostic error = %v", err)
	}
}

func TestDiagnosticReportStripsProviderReasoningBlocks(t *testing.T) {
	raw := `data: {"type":"delta","content":"<think>internal reasoning that must not be shown</think>## 当前状态\n主机正常"}` + "\n\n"
	result := diagnosticReport(raw)
	if strings.Contains(result, "<think>") || strings.Contains(result, "internal reasoning") || !strings.Contains(result, "主机正常") {
		t.Fatalf("diagnostic report leaked provider reasoning: %q", result)
	}
}

func TestServiceKeepsProviderAndToolLoopEngineBehindV8Seam(t *testing.T) {
	service := NewService(fakeEngine{}, fakeProviders{}, fakeHostAccess{})
	providers, managed, err := service.Providers(context.Background())
	if err != nil || len(providers) != 1 || len(managed) != 1 {
		t.Fatalf("unexpected provider result: %#v %#v %v", providers, managed, err)
	}
	var output strings.Builder
	if err := service.Chat(context.Background(), hosts.User{ID: "u1", Role: "member"}, core.ChatRequest{HostID: "host-1"}, &output); err != nil {
		t.Fatal(err)
	}
	report, known, err := service.Capability(context.Background(), "provider-1", "model-1")
	if err != nil || !known || !report.Fallback || report.Tools {
		t.Fatalf("fallback capability was not preserved: %#v known=%t err=%v", report, known, err)
	}
}
func TestConversationScopePatchRejectsUnauthorizedHost(t *testing.T) {
	service := NewService(fakeEngine{}, nil, denyingHostAccess{})
	host := "denied"
	if _, err := service.PatchConversation(context.Background(), hosts.User{ID: "member-1", Role: "member"}, "c1", "", &host); err != hosts.ErrDenied {
		t.Fatalf("unauthorized scope: %v", err)
	}
}

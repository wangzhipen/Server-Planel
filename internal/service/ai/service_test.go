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
func (fakeProviders) Save(context.Context, string, core.ProviderInput) (core.ProviderPublic, error) {
	return core.ProviderPublic{ID: "p1"}, nil
}
func (fakeProviders) Delete(context.Context, string) error { return nil }
func (fakeProviders) Test(context.Context, string) error   { return nil }

type fakeHostAccess struct{}

func (fakeHostAccess) AuthorizeHost(hosts.User, string) (hosts.Host, error) {
	return hosts.Host{ID: "host-1"}, nil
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

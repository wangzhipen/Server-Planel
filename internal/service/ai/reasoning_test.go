package ai

import (
	"context"
	core "github.com/dapenginfo/server-panel-v4/internal/ai"
	"github.com/dapenginfo/server-panel-v4/internal/hosts"
	"testing"
)

type reasoningTestEngine struct {
	fakeEngine
	calls int
	user  string
}

func (e *reasoningTestEngine) ReasoningCapability(context.Context, string, string) (core.ReasoningCapability, error) {
	return core.ReasoningCapability{}, nil
}
func (e *reasoningTestEngine) TestReasoningCapabilities(ctx context.Context, p, m, u string) (core.ReasoningCapability, error) {
	e.calls++
	e.user = u
	return core.ReasoningCapability{}, nil
}
func TestReasoningProbeRequiresAdministrator(t *testing.T) {
	e := &reasoningTestEngine{}
	s := NewService(e, nil, nil)
	if _, err := s.TestReasoningCapabilities(context.Background(), hosts.User{ID: "member", Role: "member"}, "p", "m"); err == nil || e.calls != 0 {
		t.Fatal("member could start paid probe")
	}
	if _, err := s.TestReasoningCapabilities(context.Background(), hosts.User{ID: "admin", Role: "admin"}, "p", "m"); err != nil || e.calls != 1 || e.user != "admin" {
		t.Fatal("admin identity not attributed")
	}
}

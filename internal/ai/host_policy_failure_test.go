package ai

import (
	"context"
	"testing"
	"time"
)

func TestUnreadableHostPolicyNeverExpandsAccess(t *testing.T) {
	ctx := context.Background()
	s := NewService(streamTestDB(t), Config{})
	if _, err := s.SetHostPolicies(ctx, map[string]string{"h": "off", "r": "readonly"}); err != nil {
		t.Fatal(err)
	}
	for _, raw := range []string{"{", "null", `{"h":"broken"}`} {
		if _, err := s.db.ExecContext(ctx, "UPDATE ai_settings SET value=? WHERE key=?", raw, hostPolicyKey); err != nil {
			t.Fatal(err)
		}
		s.hostPolicy.mu.Lock()
		s.hostPolicy.loaded = time.Time{}
		s.hostPolicy.mu.Unlock()
		for _, host := range []string{"h", "r", "previously-full"} {
			if err := s.CheckHostAccess(ctx, []string{host}, true); err == nil {
				t.Fatalf("%q permits %s", raw, host)
			}
		}
	}
	if _, err := s.SetHostPolicies(ctx, map[string]string{"r": "readonly"}); err != nil {
		t.Fatal(err)
	}
	if err := s.CheckHostAccess(ctx, []string{"r"}, false); err != nil {
		t.Fatal(err)
	}
	if err := s.CheckHostAccess(ctx, []string{"r"}, true); err == nil {
		t.Fatal("readonly writes")
	}
	if err := s.CheckHostAccess(ctx, []string{"other"}, true); err != nil {
		t.Fatal(err)
	}
}

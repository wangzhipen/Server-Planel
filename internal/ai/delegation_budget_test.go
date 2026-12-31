package ai

import (
	"context"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"
	"time"
)

func TestDelegatedBudgetAcrossBatches(t *testing.T) {
	s := NewService(streamTestDB(t), Config{})
	ctx, parent := withUsageMeter(context.Background())
	parent.setCap(1100)
	parent.request(320) // 100 estimated tokens
	if got := parent.splitLocked(4, agentDefaultBudget).tokens; got != 250 {
		t.Errorf("estimated parent usage ignored: %d", got)
	}
	started, release := make(chan struct{}), make(chan struct{})
	done := make(chan error, 1)
	go func() {
		_, err := s.runAgentTasks(ctx, LocalCall{UserID: "u", Arguments: map[string]any{"task": "read"}}, func(sub context.Context, _ string, _ ChatRequest, _ func(streamEvent)) (string, []string, error) {
			close(started)
			select {
			case <-release:
			case <-time.After(5 * time.Second):
				return "", nil, context.DeadlineExceeded
			}
			meterFrom(sub).observe(map[string]any{"prompt_tokens": float64(300)})
			return "read", nil, nil
		})
		done <- err
	}()
	select {
	case <-started:
	case <-time.After(5 * time.Second):
		t.Fatal("agent did not start")
	}
	host := LocalCall{UserID: "u", Arguments: map[string]any{"task": "read", "hostIds": []any{"h1", "h2"}}}
	var calls atomic.Int32
	run := func(sub context.Context, request TaskRequest) (TaskResult, error) {
		calls.Add(1)
		return TaskResult{Content: "ok", Tokens: 350}, nil
	}
	res, err := s.runFanout(ctx, host, run)
	close(release)
	if runErr := <-done; runErr != nil {
		t.Fatal(runErr)
	}
	if err != nil || calls.Load() != 0 || res.(map[string]any)["statusCounts"].(map[string]int)["over_budget"] != 2 {
		t.Errorf("same budget allocated concurrently: %+v, %v", res, err)
	}
	res, err = s.runFanout(ctx, host, run)
	if err != nil || res.(map[string]any)["tokenBudgetEach"] != int64(350) || !parent.overCap() {
		t.Errorf("expected 700 remaining and then an exhausted parent: %+v, %v", res, err)
	}
	res, err = s.runAgentTasks(ctx, LocalCall{UserID: "u", Arguments: map[string]any{"task": "read"}}, func(context.Context, string, ChatRequest, func(streamEvent)) (string, []string, error) {
		t.Error("agent started on an empty budget")
		return "bad", nil, nil
	})
	if err != nil || res.(map[string]any)["statusCounts"].(map[string]int)["over_budget"] != 1 {
		t.Errorf("empty parent budget: %+v %v", res, err)
	}
	if _, _, total, _ := parent.Totals(); total != 100 {
		t.Fatalf("child tokens counted twice in parent usage: %d", total)
	}
}

func TestDelegatedBudgetReleasesSkippedAndCancelled(t *testing.T) {
	s := NewService(streamTestDB(t), Config{})
	ctx, m := withUsageMeter(context.Background())
	m.setCap(40000)
	if _, err := s.SetHostPolicies(ctx, map[string]string{"off": HostAIOff}); err != nil {
		t.Fatal(err)
	}
	host := LocalCall{UserID: "u", Arguments: map[string]any{"task": "read", "hostIds": []any{"off", "h2"}}}
	_, err := s.runFanout(ctx, host, func(sub context.Context, req TaskRequest) (TaskResult, error) {
		return TaskResult{Tokens: 2000}, context.Canceled
	})
	if err != nil {
		t.Fatal(err)
	}
	cancelled, cancel := context.WithCancel(ctx)
	cancel()
	_, err = s.runAgentTasks(cancelled, LocalCall{UserID: "u", Arguments: map[string]any{"task": "cancel"}}, func(context.Context, string, ChatRequest, func(streamEvent)) (string, []string, error) {
		t.Error("cancelled task started")
		return "", nil, nil
	})
	if err != nil {
		t.Fatal(err)
	}
	if got := agentBudget(m, 1).tokens; got != 38000 {
		t.Fatalf("expected actual usage after cancelled and skipped tasks: %d", got)
	}
}

func TestDelegatedUsageAttribution(t *testing.T) {
	var fail atomic.Bool
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if fail.Load() {
			w.WriteHeader(http.StatusUnauthorized)
			return
		}
		w.Header().Set("Content-Type", "application/json")
		_, _ = io.WriteString(w, "{\"choices\":[{\"message\":{\"role\":\"assistant\",\"content\":\"ok\"}}],\"usage\":{\"prompt_tokens\":55,\"completion_tokens\":5}}")
	}))
	defer server.Close()
	s := NewService(streamTestDB(t), Config{ProviderID: "p", Model: "m", BaseURL: server.URL, APIKey: "key", AllowHTTP: true, AllowPrivate: true})
	ctx := context.Background()
	c, err := s.CreateConversation(ctx, "u", "usage", "")
	if err != nil {
		t.Fatal(err)
	}
	ctx = withRunConversation(ctx, c.ID)
	for _, bad := range []bool{false, true} {
		fail.Store(bad)
		for _, kind := range []string{"ai-fanout", agentContextType, "ai-diagnostic"} {
			req := ChatRequest{ProviderID: "p", Model: "m", Headless: true, ContextType: kind, Messages: []ChatMessage{{Role: "user", Content: "inspect"}}}
			if kind == agentContextType {
				req.SubAgent = &SubAgentRun{Agent: "explore", ConversationID: c.ID}
			}
			err := s.Stream(ctx, "u", req, io.Discard)
			if (err != nil) != bad {
				t.Fatalf("%s failed=%v err=%v", kind, bad, err)
			}
		}
	}
	items, err := s.ConversationUsage(ctx, "u", c.ID)
	if err != nil {
		t.Fatal(err)
	}
	var count int
	var tokens int64
	for _, item := range items {
		count += item.Requests
		tokens += item.Tokens
	}
	if count != 4 || tokens != 120 {
		t.Fatalf("only agent and fanout success/failure belong to this chat: %+v", items)
	}
	history, err := chatMessages(ctx, s.db, "u", c.ID)
	if err != nil || len(history) != 0 {
		t.Fatalf("child transcript leaked: %+v %v", history, err)
	}
}

func TestConversationBudgetAllProtocols(t *testing.T) {
	for _, mode := range []string{"native", "fallback", "plain"} {
		t.Run(mode, func(t *testing.T) {
			var calls, listed atomic.Int32
			server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
				calls.Add(1)
				w.Header().Set("Content-Type", "application/json")
				_, _ = io.WriteString(w, "{\"choices\":[{\"message\":{\"role\":\"assistant\",\"content\":\"should not run\"}}]}")
			}))
			defer server.Close()
			s := NewService(streamTestDB(t), Config{ProviderID: "p", Model: "m", BaseURL: server.URL, APIKey: "key", AllowHTTP: true, AllowPrivate: true})
			ctx := context.Background()
			c, err := s.CreateConversation(ctx, "u", "cap", "")
			if err != nil {
				t.Fatal(err)
			}
			if _, err := s.SetConversationBudget(ctx, "u", c.ID, TaskBudget{MaxTokens: 100}); err != nil {
				t.Fatal(err)
			}
			if err := s.RecordUsage(ctx, usageRecord{UserID: "u", ConversationID: c.ID, Model: "m", ProviderID: "p", TotalTokens: sqlInt64(100), Success: true, CreatedAt: time.Now()}); err != nil {
				t.Fatal(err)
			}
			if mode != "plain" {
				s.SetMCPBridge(MCPBridge{Tools: func(context.Context) []MCPTool {
					listed.Add(1)
					return []MCPTool{{Name: "host_info", ReadOnly: true, Parameters: map[string]any{"type": "object"}}}
				}})
			}
			if mode == "fallback" {
				if err := s.SaveProviderCapability(ctx, CapabilityReport{Provider: "p", Model: "m", Chat: true, Tools: false}); err != nil {
					t.Fatal(err)
				}
			}
			var out strings.Builder
			err = s.Stream(ctx, "u", ChatRequest{ProviderID: "p", Model: "m", HostID: "h", ConversationID: c.ID, Messages: []ChatMessage{{Role: "user", Content: "check"}}}, &out)
			if listed.Load() != 0 {
				t.Errorf("exhausted turn still loaded tools %d times", listed.Load())
			}
			if err != nil || calls.Load() != 0 || !strings.Contains(out.String(), "task_budget") || !strings.Contains(out.String(), "设定的预算上限") {
				t.Fatalf("provider calls=%d, err=%v, budget event=%v", calls.Load(), err, strings.Contains(out.String(), "task_budget"))
			}
		})
	}
}

func TestConversationBudgetUnavailable(t *testing.T) {
	for _, table := range []string{"ai_conversation_budgets", "ai_usage_records"} {
		t.Run(table, func(t *testing.T) {
			var calls atomic.Int32
			server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
				calls.Add(1)
				w.Header().Set("Content-Type", "application/json")
				_, _ = io.WriteString(w, `{"choices":[{"message":{"role":"assistant","content":"ok"}}]}`)
			}))
			defer server.Close()
			s := NewService(streamTestDB(t), Config{ProviderID: "p", Model: "m", BaseURL: server.URL, APIKey: "key", AllowHTTP: true, AllowPrivate: true})
			ctx := context.Background()
			c, err := s.CreateConversation(ctx, "u", "test", "")
			if err != nil {
				t.Fatal(err)
			}
			if _, err := s.SetConversationBudget(ctx, "u", c.ID, TaskBudget{MaxTokens: 150}); err != nil {
				t.Fatal(err)
			}
			if _, err := s.db.Exec("DROP TABLE " + table); err != nil {
				t.Fatal(err)
			}
			err = s.Stream(ctx, "u", ChatRequest{ConversationID: c.ID, Messages: []ChatMessage{{Role: "user", Content: "check"}}}, io.Discard)
			if err == nil || calls.Load() != 0 {
				t.Fatalf("missing %s: calls=%d, err=%v", table, calls.Load(), err)
			}
		})
	}
}

func TestConversationBudgetRejectedRequest(t *testing.T) {
	ctx, meter := withUsageMeter(context.Background())
	var calls atomic.Int32
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		if calls.Add(1) == 1 {
			w.WriteHeader(http.StatusBadRequest)
			return
		}
		_, _ = io.WriteString(w, `{"choices":[{"message":{"role":"assistant","content":"ok"}}],"usage":{"prompt_tokens":5,"completion_tokens":1}}`)
	}))
	defer server.Close()
	for i := 0; i < 2; i++ {
		_, err := requestProviderContent(ctx, server.Client(), server.URL, "key", map[string]any{"model": "m", "messages": strings.Repeat("text", 100)}, nil)
		if (err != nil) != (i == 0) {
			t.Fatal(err)
		}
	}
	if p, c, total, reported := meter.Totals(); p != 5 || c != 1 || total != 6 || !reported {
		t.Fatalf("rejected prompt counted: %d + %d = %d, reported=%v", p, c, total, reported)
	}
}

func TestDelegatedBudgetModelPrices(t *testing.T) {
	prices := []ModelPrice{{Model: "parent", Input: 1000, Output: 1000}, {Model: "child", Input: 2000, Output: 4000}}
	parent := &usageMeter{tokenCap: 100000, guard: &budgetGuard{prices: prices, spend: TaskSpend{TaskBudget: TaskBudget{MaxCost: 10, MaxTokens: 5000}, Tokens: 3000, Cost: 7}}}
	parent.useBudgetModel("p", "parent")
	parent.observe(map[string]any{"total_tokens": float64(1000)})
	share := agentBudget(parent, 2)
	if share.cost != 1 || share.tokens != 500 {
		t.Fatalf("expected conversation limits: %+v", share)
	}
	first := share.newMeter()
	first.useBudgetModel("p", "child")
	first.observe(map[string]any{"prompt_tokens": float64(100), "completion_tokens": float64(200)})
	if _, stop, spend := first.guard.check(first); !stop || spend.Cost != 1 {
		t.Fatalf("child price wrong: %+v", spend)
	}
	parent.settle(share, first, 300)
	second := share.newMeter()
	second.useBudgetModel("p", "child")
	parent.settle(share, second, 500)
	if _, stop, spend := parent.guard.check(parent); !stop || spend.Cost != 10 || spend.Tokens != 4800 || parent.reserved.Tokens != 0 {
		t.Fatalf("actual cost or total-only settlement lost: %+v reserved=%+v", spend, parent.reserved)
	}
	if got := fanoutBudget(parent, 1); got.tokens != 0 {
		t.Fatalf("exhausted cost budget: %+v", got)
	}
}

func TestDelegatedBudgetUnpriced(t *testing.T) {
	parent := &usageMeter{guard: &budgetGuard{spend: TaskSpend{TaskBudget: TaskBudget{MaxCost: 1, MaxTokens: 200}}}}
	share := fanoutBudget(parent, 2)
	child := share.newMeter()
	child.useBudgetModel("p", "unknown")
	child.observe(map[string]any{"total_tokens": float64(230)})
	parent.settle(share, child, 230)
	parent.settle(share, nil, 0)
	if _, stop, spend := parent.guard.check(parent); !stop || spend.Tokens != 230 || spend.Unpriced != 1 || spend.Cost != 0 {
		t.Fatalf("unpriced usage should enforce token limit: %+v", spend)
	}
}

func TestConversationBudgetSwitchedProvider(t *testing.T) {
	ctx, m := withUsageMeter(context.Background())
	s := NewService(streamTestDB(t), Config{})
	prices := []ModelPrice{{Model: "a", Input: 1000, Output: 1000}, {Model: "b", Input: 2000, Output: 4000}}
	if _, err := s.SetBudget(ctx, Budget{Prices: prices}); err != nil {
		t.Fatal(err)
	}
	c, err := s.CreateConversation(ctx, "u", "cost", "")
	if err != nil {
		t.Fatal(err)
	}
	m.guard = &budgetGuard{prices: prices, spend: TaskSpend{TaskBudget: TaskBudget{MaxCost: 3}}}
	m.useBudgetModel("p", "a")
	m.request(123)
	m.observe(map[string]any{"total_tokens": float64(1000)})
	m.useBudgetModel("q", "b")
	m.request(123)
	m.observe(map[string]any{"prompt_tokens": float64(100), "completion_tokens": float64(200)})
	if _, stop, spend := m.guard.check(m); stop || spend.Cost != 2 || spend.Tokens != 1300 {
		t.Errorf("previous usage repriced at fallback rate: %+v", spend)
	}
	if err := s.recordTurnUsage(ctx, usageRecord{UserID: "u", ConversationID: c.ID, ProviderID: "q", Model: "b", Success: true}); err != nil {
		t.Fatal(err)
	}
	spend, err := s.ConversationSpend(ctx, "u", c.ID)
	if err != nil || spend.Tokens != 1300 || spend.Cost != 2 {
		t.Fatalf("price differs on next turn: %+v err=%v", spend, err)
	}
}

func TestConversationBudgetHistoryAndPartialUsage(t *testing.T) {
	ctx, m := withUsageMeter(context.Background())
	s := NewService(streamTestDB(t), Config{})
	c, err := s.CreateConversation(ctx, "u", "history", "")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := s.SetBudget(ctx, Budget{Prices: []ModelPrice{{Model: "m", Input: 1000, Output: 2000}}}); err != nil {
		t.Fatal(err)
	}
	for i := 0; i < 51; i++ {
		if err := s.RecordUsage(ctx, usageRecord{UserID: "u", ConversationID: c.ID, ProviderID: string(rune('A' + i)), Model: "m", TotalTokens: sqlInt64(1000), Success: true}); err != nil {
			t.Fatal(err)
		}
	}
	if err := s.RecordUsage(ctx, usageRecord{UserID: "u", ConversationID: c.ID, ProviderID: "A", Model: "m", TotalTokens: sqlInt64(500), CompletionTokens: sqlInt64(500), Success: true}); err != nil {
		t.Fatal(err)
	}
	display, err := s.ConversationUsage(ctx, "u", c.ID)
	if err != nil || len(display) != 50 {
		t.Fatal(len(display), err)
	}
	spend, err := s.ConversationSpend(ctx, "u", c.ID)
	if err != nil || spend.Tokens != 51500 || spend.Cost != 52 {
		t.Errorf("all groups and total-only usage: %+v err=%v", spend, err)
	}
	m.request(320)
	m.request(48)
	m.observe(map[string]any{"total_tokens": float64(20)})
	m.request(640)
	if _, _, total, reported := m.Totals(); total != 320 || reported {
		t.Errorf("mixed usage: %d reported=%v", total, reported)
	}
}

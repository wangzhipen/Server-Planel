package ai

import (
	"bytes"
	"context"
	"database/sql"
	"encoding/json"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"testing/synctest"
	"time"
)

func TestRepairChineseSecretsNeverEnterMemoryContext(t *testing.T) {
	s, _ := newTestService(t)
	memory := NewMemoryStore(s.db)
	entry, err := ExtractExplicitMemory("u1", "", "记住：数据库密码为 REVIEW_DUMMY_VALUE", time.Now())
	if err != nil {
		t.Log("sensitive memory refused")
		return
	}
	if _, err = memory.Put(context.Background(), entry); err != nil {
		t.Log("sensitive memory refused on write")
		return
	}
	built, err := (&AIContextBuilder{Memory: memory}).Build(context.Background(), AIContextBuildRequest{UserID: "u1", Messages: []ChatMessage{{Role: "user", Content: "hello"}}})
	if err != nil {
		t.Fatal(err)
	}
	for _, m := range built.Messages {
		if strings.Contains(m["content"], "REVIEW_DUMMY_VALUE") {
			t.Error("Chinese-labelled credential was persisted as long-term memory and injected into provider context")
			return
		}
	}
}

func TestRepairSummaryVersionNeverGoesBackwards(t *testing.T) {
	s, _ := newTestService(t)
	store := NewSummaryStore(s.db)
	ctx := context.Background()
	if _, err := store.Upsert(ctx, ConversationSummary{UserID: "u1", ConversationID: "c1", Summary: "new current facts", Version: 24}); err != nil {
		t.Fatal(err)
	}
	if _, err := store.Upsert(ctx, ConversationSummary{UserID: "u1", ConversationID: "c1", Summary: "older delayed facts", Version: 12}); err != nil {
		t.Fatal(err)
	}
	current, _, err := store.Get(ctx, "u1", "c1")
	if err != nil {
		t.Fatal(err)
	}
	if current.Version < 24 {
		t.Errorf("delayed older summary overwrote version24 with version%d", current.Version)
	}
}

func TestRepairUnreadableBudgetDoesNotBecomeUnlimited(t *testing.T) {
	s, _ := newTestService(t)
	ctx := context.Background()
	if _, err := s.SetBudget(ctx, Budget{MonthlyTokens: 1}); err != nil {
		t.Fatal(err)
	}
	if err := recordUsage(ctx, s.db, usageRecord{UserID: "u1", TotalTokens: sql.NullInt64{Int64: 2, Valid: true}, CreatedAt: time.Now()}); err != nil {
		t.Fatal(err)
	}
	if err := s.checkBudget(ctx); err != ErrBudgetExceeded {
		t.Fatalf("fixture did not exhaust budget: %v", err)
	}
	if _, err := s.db.ExecContext(ctx, `UPDATE ai_settings SET value='{' WHERE key='budget'`); err != nil {
		t.Fatal(err)
	}
	if err := s.checkBudget(ctx); err == nil {
		t.Error("corrupt budget silently became unlimited after exhaustion")
	}
}

func TestRepairExhaustedBudgetBlocksSummaryProviderCall(t *testing.T) {
	called := make(chan struct{}, 2)
	remote := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		called <- struct{}{}
		w.Header().Set("Content-Type", "application/json")
		_, _ = io.WriteString(w, `{"choices":[{"message":{"content":"fixture summary"}}]}`)
	}))
	defer remote.Close()
	s, _ := newTestService(t)
	s.cfg.BaseURL = remote.URL
	s.cfg.HTTPClient = remote.Client()
	ctx := context.Background()
	if _, err := s.SetBudget(ctx, Budget{MonthlyTokens: 1}); err != nil {
		t.Fatal(err)
	}
	if err := recordUsage(ctx, s.db, usageRecord{UserID: "u1", TotalTokens: sql.NullInt64{Int64: 2, Valid: true}, CreatedAt: time.Now()}); err != nil {
		t.Fatal(err)
	}
	if err := s.checkBudget(ctx); err != ErrBudgetExceeded {
		t.Fatal("fixture not exhausted")
	}
	_, _ = s.summarizeTranscript(ctx, "test", "m", "fixture conversation")
	if len(called) > 0 {
		t.Error("summary provider request still sent after monthly budget exhausted")
	}
}

func TestRepairRevokedMCPTokenCannotExecutePendingApproval(t *testing.T) {
	s, _ := newTestService(t)
	s.cfg.ResolveUser = func(context.Context, string) (string, error) { return "admin", nil }
	ctx := context.Background()
	ran := make(chan struct{}, 1)
	s.local = func(context.Context, string, string, string, string) []LocalTool {
		return []LocalTool{{Name: "fixture_change", Run: func(context.Context, LocalCall) (any, error) { ran <- struct{}{}; return "ok", nil }}}
	}
	token, secret, err := s.CreateMCPToken(ctx, "u1", "fixture", "fixture", "operate", time.Hour)
	if err != nil {
		t.Fatal(err)
	}
	approval, err := s.queueMCPApproval(ctx, MCPApproval{UserID: "u1", Role: "admin", Tool: "fixture_change", TokenID: token.ID})
	if err != nil {
		t.Fatal(err)
	}
	if err := s.DeleteMCPToken(ctx, token.ID); err != nil {
		t.Fatal(err)
	}
	if _, err := s.MCPTokenUser(ctx, secret); err == nil {
		t.Fatal("fixture token not revoked")
	}
	_, _ = s.DecideMCPApproval(ctx, approval.ID, true, "approver")
	select {
	case <-ran:
		t.Error("pending MCP action executed after its access token was revoked")
	case <-time.After(time.Second):
	}
}

func TestRepairTokenLastUseDoesNotUndoPolicyRestriction(t *testing.T) {
	s, _ := newTestService(t)
	ctx := context.Background()
	token, secret, err := s.CreateMCPToken(ctx, "u1", "fixture", "fixture", "operate", time.Hour)
	if err != nil {
		t.Fatal(err)
	}
	read := make(chan struct{})
	release := make(chan struct{})
	s.cfg.Now = func() time.Time { close(read); <-release; return time.Now() }
	done := make(chan error, 1)
	go func() { _, err := s.MCPTokenUser(ctx, secret); done <- err }()
	<-read
	if _, err := s.UpdateMCPTokenPolicy(ctx, token.ID, MCPTokenPolicy{Hosts: []string{"allowed-only"}}); err != nil {
		close(release)
		t.Fatal(err)
	}
	close(release)
	if err := <-done; err != nil {
		t.Fatal(err)
	}
	tokens, err := s.MCPTokens(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if len(tokens) != 1 || len(tokens[0].Hosts) != 1 {
		t.Error("last-used metadata write reverted administrator's new host restriction")
	}
}

func TestRepairActionConsumedOnceWarmAndRestored(t *testing.T) {
	for _, restored := range []bool{false, true} {
		t.Run(map[bool]string{true: "restored", false: "warm"}[restored], func(t *testing.T) {
			s, _ := newTestService(t)
			var count atomic.Int32
			tool := LocalTool{Name: "fixture_change", Run: func(context.Context, LocalCall) (any, error) { count.Add(1); return "ok", nil }}
			s.SetLocalTools(func(context.Context, string, string, string, string) []LocalTool { return []LocalTool{tool} })
			token := s.storeAction(context.Background(), pendingAction{userID: "u1", role: "admin", tool: tool, expires: time.Now().Add(time.Minute)})
			if restored {
				s.actions = actionStore{}
			}
			var wg sync.WaitGroup
			start := make(chan struct{})
			for i := 0; i < 20; i++ {
				wg.Add(1)
				go func() { defer wg.Done(); <-start; _, _ = s.ConfirmAction(context.Background(), "u1", "admin", token) }()
			}
			close(start)
			wg.Wait()
			if count.Load() != 1 {
				t.Fatalf("executions=%d", count.Load())
			}
		})
	}
}
func TestRepairApprovalConsumedOnceAndAuthorized(t *testing.T) {
	s, _ := newTestService(t)
	ctx := context.Background()
	s.cfg.ResolveUser = func(context.Context, string) (string, error) { return "admin", nil }
	var count atomic.Int32
	ran := make(chan struct{}, 20)
	s.SetLocalTools(func(context.Context, string, string, string, string) []LocalTool {
		return []LocalTool{{Name: "fixture_change", Run: func(context.Context, LocalCall) (any, error) { count.Add(1); ran <- struct{}{}; return "ok", nil }}}
	})
	token, _, err := s.CreateMCPToken(ctx, "u1", "fixture", "fixture", "operate", time.Hour)
	if err != nil {
		t.Fatal(err)
	}
	a, err := s.queueMCPApproval(ctx, MCPApproval{UserID: "u1", Role: "admin", Tool: "fixture_change", TokenID: token.ID})
	if err != nil {
		t.Fatal(err)
	}
	var wg sync.WaitGroup
	start := make(chan struct{})
	var accepted atomic.Int32
	for i := 0; i < 20; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			<-start
			if _, err := s.DecideMCPApproval(ctx, a.ID, true, "approver"); err == nil {
				accepted.Add(1)
			}
		}()
	}
	close(start)
	wg.Wait()
	select {
	case <-ran:
	case <-time.After(time.Second):
		t.Fatal("valid approval did not execute")
	}
	if accepted.Load() != 1 || count.Load() != 1 {
		t.Fatalf("accepted=%d executions=%d", accepted.Load(), count.Load())
	}
}
func TestRepairRunExpiresOnReadAndGlobalAdmissionIsBounded(t *testing.T) {
	s := &Service{}
	old := &Run{id: "old", userID: "u", done: true, finishedAt: time.Now().Add(-2 * runRetention), entries: []runFrame{{seq: 1, data: make([]byte, 1024)}}, bytes: 1024}
	s.runs.items = map[string]*Run{"old": old}
	if _, err := s.FindRun("u", "old"); err != ErrRunNotFound {
		t.Fatal("expired run still readable")
	}
	if old.bytes != 0 {
		t.Fatal("expired payload retained")
	}
	release := make(chan struct{})
	defer close(release)
	for i := 0; i < runRegistryLimit(); i++ {
		_, err := s.StartRun(context.Background(), fmt.Sprint(i), fmt.Sprint(i), "", nil, func(context.Context, io.Writer) error { <-release; return nil })
		if err != nil {
			t.Fatal(err)
		}
	}
	if _, err := s.StartRun(context.Background(), "extra", "extra", "", nil, func(context.Context, io.Writer) error { t.Error("rejected work ran"); return nil }); err != ErrRunBusy {
		t.Fatal("global run limit not enforced")
	}
}

func TestRepairUnicodeProjectQuotaAndRollback(t *testing.T) {
	s, _ := newTestService(t)
	content := strings.Repeat("中", (1<<20)/3)
	var changes []ProjectChange
	for _, name := range []string{"a", "b", "c", "d", "e", "f"} {
		changes = append(changes, ProjectChange{Path: name + ".txt", Content: content})
	}
	if _, err := s.ProjectApply(context.Background(), "u1", "quota", "Quota", changes); err == nil {
		t.Fatal("accepted >5MiB UTF-8 project")
	}
	// A failed batch must not leave a partial project.
	if _, err := s.Project(context.Background(), "u1", "quota", true); err != ErrProjectNotFound {
		t.Fatalf("failed project left partial files: %v", err)
	}
}
func TestRepairScreenshotSurvivesReloadAndFollowup(t *testing.T) {
	s, _ := newTestService(t)
	ctx := context.Background()
	conv, err := s.CreateConversation(ctx, "u1", "fixture", "")
	if err != nil {
		t.Fatal(err)
	}
	image := "data:image/png;base64,iVBORw0KGgo="
	msg, err := s.AddMessage(ctx, "u1", conv.ID, Message{Role: "user", Content: "see screenshot", Images: []string{image}})
	if err != nil {
		t.Fatal(err)
	}
	reloaded := NewService(s.db, Config{})
	rows, err := reloaded.Messages(ctx, "u1", conv.ID, 20, 0)
	if err != nil || len(rows) != 1 || len(rows[0].Images) != 1 || rows[0].Images[0] != image {
		t.Fatal("reloaded transcript lost screenshot", err)
	}
	request := ChatRequest{ConversationID: conv.ID, RequestID: "next", Messages: []ChatMessage{{Role: "user", Content: "see screenshot"}, {Role: "assistant", Content: "received"}, {Role: "user", Content: "look again"}}}
	if err := reloaded.restoreConversationImages(ctx, "u1", &request); err != nil {
		t.Fatal(err)
	}
	built, err := (&AIContextBuilder{}).Build(ctx, AIContextBuildRequest{Messages: request.Messages})
	if err != nil {
		t.Fatal(err)
	}
	wire, _ := json.Marshal(providerMessagesWithImages(built.Messages, request))
	if !strings.Contains(string(wire), image) {
		t.Fatal("followup omitted stored screenshot")
	}
	if err := reloaded.restoreConversationImages(ctx, "other-user", &request); err == nil {
		t.Fatal("cross-user screenshot restored")
	}
	if err := reloaded.DeleteConversation(ctx, "u1", conv.ID); err != nil {
		t.Fatal(err)
	}
	if _, err := getMessageByID(ctx, s.db, "u1", conv.ID, msg.ID); err == nil {
		t.Fatal("deleted conversation images remain readable")
	}
}

func TestRepairLegacySensitiveContextIsScrubbedWithoutRemovingNormalFacts(t *testing.T) {
	s, _ := newTestService(t)
	ctx := context.Background()
	m := NewMemoryStore(s.db)
	entry, err := m.Put(ctx, MemoryEntry{UserID: "u1", Scope: MemoryUser, Key: "fixture", Value: "safe fact"})
	if err != nil {
		t.Fatal(err)
	}
	if _, err = s.db.ExecContext(ctx, `UPDATE ai_memory_entries SET value=? WHERE id=?`, "数据库密码为 FIXTURE_SECRET", entry.ID); err != nil {
		t.Fatal(err)
	}
	summary := NewSummaryStore(s.db)
	item, err := summary.Upsert(ctx, ConversationSummary{UserID: "u1", ConversationID: "c1", Summary: "safe summary", Version: 12})
	if err != nil {
		t.Fatal(err)
	}
	if _, err = s.db.ExecContext(ctx, `UPDATE ai_conversation_summaries SET summary=? WHERE id=?`, "密钥：FIXTURE_SECRET", item.ID); err != nil {
		t.Fatal(err)
	}
	n, err := s.ScrubSensitiveContext(ctx)
	if err != nil || n != 2 {
		t.Fatalf("scrubbed=%d err=%v", n, err)
	}
	var value string
	if err = s.db.QueryRowContext(ctx, `SELECT value FROM ai_memory_entries WHERE id=?`, entry.ID).Scan(&value); err != nil || strings.Contains(value, "FIXTURE_SECRET") {
		t.Fatal("secret remains stored", err)
	}
	if containsSensitiveMemory("root 无密码登录被拒") {
		t.Fatal("normal diagnostic fact classified as a credential")
	}
}

func TestRepairCancellationWaitsForActualWorkerExit(t *testing.T) {
	s := &Service{}
	release := make(chan struct{})
	defer close(release)
	run, err := s.StartRun(context.Background(), "u", "wait", "", nil, func(context.Context, io.Writer) error { <-release; return nil })
	if err != nil {
		t.Fatal(err)
	}
	if err := s.CancelRun("u", "wait"); err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Millisecond)
	defer cancel()
	if err := run.Wait(ctx); err != context.DeadlineExceeded {
		t.Fatal("uncooperative worker falsely reported stopped", err)
	}
	if run.View().Done {
		t.Fatal("cancellation request alone completed the worker")
	}
}

func TestRepairScreenshotIsSentAcrossRealStreamTurns(t *testing.T) {
	var bodies []string
	var mu sync.Mutex
	provider := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		body, _ := io.ReadAll(r.Body)
		mu.Lock()
		bodies = append(bodies, string(body))
		mu.Unlock()
		w.Header().Set("Content-Type", "text/event-stream")
		_, _ = io.WriteString(w, "data: {\"choices\":[{\"delta\":{\"content\":\"fixture reply\"}}]}\n\ndata: [DONE]\n\n")
	}))
	defer provider.Close()
	db := streamTestDB(t)
	cfg := Config{ProviderID: "fixture", BaseURL: provider.URL, APIKey: "fixture", Model: "fixture-model", AllowHTTP: true, AllowPrivate: true, HTTPClient: provider.Client()}
	s := NewService(db, cfg)
	ctx := context.Background()
	conv, err := s.CreateConversation(ctx, "u1", "fixture", "")
	if err != nil {
		t.Fatal(err)
	}
	image := "data:image/png;base64,iVBORw0KGgo="
	first := ChatRequest{RequestID: "image-first", ConversationID: conv.ID, UserRole: "admin", Messages: []ChatMessage{{Role: "user", Content: "look"}}, Images: []string{image}}
	if err := s.Stream(ctx, "u1", first, io.Discard); err != nil {
		t.Fatal(err)
	}
	restored := NewService(db, cfg)
	follow := ChatRequest{RequestID: "image-next", ConversationID: conv.ID, UserRole: "admin", Messages: []ChatMessage{{Role: "user", Content: "look"}, {Role: "assistant", Content: "fixture reply"}, {Role: "user", Content: "again"}}}
	if err := restored.Stream(ctx, "u1", follow, io.Discard); err != nil {
		t.Fatal(err)
	}
	mu.Lock()
	defer mu.Unlock()
	if len(bodies) != 2 {
		t.Fatalf("provider calls=%d", len(bodies))
	}
	for i, body := range bodies {
		if !strings.Contains(body, image) {
			t.Fatalf("turn %d omitted screenshot", i)
		}
	}
}

func TestRepairRepeatedScreenshotTextDuringRegenerate(t *testing.T) {
	s, _ := newTestService(t)
	ctx := context.Background()
	conv, err := s.CreateConversation(ctx, "u1", "fixture", "")
	if err != nil {
		t.Fatal(err)
	}
	a := "data:image/png;base64,YQ=="
	b := "data:image/png;base64,Yg=="
	for i, img := range []string{a, b} {
		if _, err := s.AddMessage(ctx, "u1", conv.ID, Message{Role: "user", Content: "look", Images: []string{img}, CreatedAt: time.Now().Add(time.Duration(i) * time.Second)}); err != nil {
			t.Fatal(err)
		}
	}
	req := ChatRequest{Regenerate: true, RequestID: "new-regenerate", ConversationID: conv.ID, Images: []string{b}, Messages: []ChatMessage{{Role: "user", Content: "look"}, {Role: "assistant", Content: "first answer"}, {Role: "user", Content: "look"}}}
	if err := s.restoreConversationImages(ctx, "u1", &req); err != nil {
		t.Fatal(err)
	}
	if len(req.Messages[0].Images) != 1 || req.Messages[0].Images[0] != a {
		t.Fatal("first screenshot replaced with latest screenshot while regenerating")
	}
}
func TestRepairExtensionFailureCannotBypassBudget(t *testing.T) {
	s, _ := newTestService(t)
	ctx := context.Background()
	_, _ = s.SetBudget(ctx, Budget{MonthlyTokens: 1})
	_ = recordUsage(ctx, s.db, usageRecord{UserID: "u1", TotalTokens: sql.NullInt64{Int64: 2, Valid: true}, CreatedAt: time.Now()})
	if err := s.checkBudget(ctx); err != ErrBudgetExceeded {
		t.Fatal("fixture budget not exhausted")
	}
	s.SetExtensionsReady(false)
	if err := s.checkBudget(ctx); err == nil {
		t.Fatal("extension initialization failure bypassed exhausted budget")
	}
}

type repairSlowWriter struct {
	bytes.Buffer
	once             sync.Once
	entered, release chan struct{}
}

func (w *repairSlowWriter) Write(p []byte) (int, error) {
	w.once.Do(func() { close(w.entered); <-w.release })
	return w.Buffer.Write(p)
}
func TestRepairCompletedRunRetainsTailForSlowViewer(t *testing.T) {
	s := &Service{}
	tail := make(chan struct{})
	workStarted := make(chan struct{})
	run, err := s.StartRun(context.Background(), "viewer", "viewer", "", nil, func(_ context.Context, w io.Writer) error {
		_, _ = io.WriteString(w, "data: first\n\n")
		close(workStarted)
		<-tail
		_, _ = io.WriteString(w, "data: tail\n\n")
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	<-workStarted
	writer := &repairSlowWriter{entered: make(chan struct{}), release: make(chan struct{})}
	finished := make(chan error, 1)
	go func() { finished <- run.Pump(context.Background(), writer, 0) }()
	<-writer.entered
	close(tail)
	ctx, cancel := context.WithTimeout(context.Background(), time.Second)
	defer cancel()
	if err := run.Wait(ctx); err != nil {
		t.Fatal(err)
	}
	hold := make(chan struct{})
	defer close(hold)
	for i := 1; i < runRegistryLimit(); i++ {
		if _, err := s.StartRun(context.Background(), fmt.Sprint(i), fmt.Sprint(i), "", nil, func(context.Context, io.Writer) error { <-hold; return nil }); err != nil {
			t.Fatal(err)
		}
	}
	if _, err := s.StartRun(context.Background(), "extra", "extra", "", nil, func(context.Context, io.Writer) error { return nil }); err != ErrRunBusy {
		t.Error("active viewer was evicted")
	}
	close(writer.release)
	if err := <-finished; err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(writer.String(), "data: tail") {
		t.Fatal("slow viewer lost tail")
	}
	if _, err := s.StartRun(context.Background(), "after", "after", "", nil, func(context.Context, io.Writer) error { return nil }); err != nil {
		t.Fatal("drained completed buffer not reclaimable", err)
	}
}
func TestRepairMemberApprovalUsesCurrentRole(t *testing.T) {
	s, _ := newTestService(t)
	ctx := context.Background()
	s.cfg.ResolveUser = func(context.Context, string) (string, error) { return "member", nil }
	ran := make(chan string, 1)
	s.SetLocalTools(func(context.Context, string, string, string, string) []LocalTool {
		return []LocalTool{{Name: "fixture_change", Run: func(_ context.Context, call LocalCall) (any, error) { ran <- call.Role; return "ok", nil }}}
	})
	token, _, err := s.CreateMCPToken(ctx, "u1", "fixture", "fixture", "operate", time.Minute)
	if err != nil {
		t.Fatal(err)
	}
	a, err := s.queueMCPApproval(ctx, MCPApproval{UserID: "u1", Role: "member", TokenID: token.ID, Tool: "fixture_change"})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := s.DecideMCPApproval(ctx, a.ID, true, "admin"); err != nil {
		t.Fatal(err)
	}
	select {
	case role := <-ran:
		if role != "member" {
			t.Fatal("role escalated")
		}
	case <-time.After(time.Second):
		t.Fatal("legitimate member approval blocked")
	}
	for i := 0; i < 100; i++ {
		state, _ := s.MCPApprovalFor(ctx, token.ID, a.ID)
		if state.Status == "done" {
			return
		}
		time.Sleep(time.Millisecond)
	}
	t.Fatal("member result not persisted")
}

type repairDeadlineWriter struct {
	net.Conn
	headers   http.Header
	deadlines int
}

func (w *repairDeadlineWriter) Header() http.Header { return w.headers }
func (w *repairDeadlineWriter) WriteHeader(int)     {}
func (w *repairDeadlineWriter) SetWriteDeadline(deadline time.Time) error {
	if !deadline.IsZero() {
		w.deadlines++
		deadline = time.Now().Add(20 * time.Millisecond)
	}
	return w.Conn.SetWriteDeadline(deadline)
}
func TestRepairSlowNetworkReleasesViewer(t *testing.T) {
	server, client := net.Pipe()
	defer server.Close()
	defer client.Close()
	run := &Run{id: "network", changed: make(chan struct{}), done: true, finishedAt: time.Now()}
	_, _ = run.Write([]byte("data: fixture\n\n"))
	writer := &repairDeadlineWriter{Conn: server, headers: http.Header{}}
	if err := run.Pump(context.Background(), writer, 0); err == nil {
		t.Fatal("nonreading network viewer did not time out")
	}
	if writer.deadlines == 0 || run.viewers != 0 {
		t.Fatal("viewer slot not released after write timeout")
	}
}
func TestRepairExpiredRetryCannotAttachThroughStartRun(t *testing.T) {
	old := &Run{id: "old", userID: "u", done: true, finishedAt: time.Now().Add(-2 * runRetention), viewers: 1}
	s := &Service{}
	s.runs.items = map[string]*Run{"old": old}
	if _, err := s.StartRun(context.Background(), "u", "old", "", nil, func(context.Context, io.Writer) error { t.Error("expired retry restarted work"); return nil }); err != ErrRunNotFound {
		t.Fatal("expired retry attached", err)
	}
}

func TestRepairHeadlessRevalidatesActorBeforeProvider(t *testing.T) {
	s, _ := newTestService(t)
	s.cfg.ResolveUser = func(context.Context, string) (string, error) { return "", ErrActionDenied }
	err := s.Stream(context.Background(), "disabled", ChatRequest{Headless: true, UserRole: "admin", Messages: []ChatMessage{{Role: "user", Content: "fixture"}}}, io.Discard)
	if err != ErrActionDenied {
		t.Fatal("disabled automation actor was not rejected", err)
	}
}
func TestRepairApprovalRechecksChangedRestrictions(t *testing.T) {
	for _, kind := range []string{"hosts", "tools", "clusters", "projects", "expired", "demoted", "disabled"} {
		t.Run(kind, func(t *testing.T) {
			s, _ := newTestService(t)
			ctx := context.Background()
			s.cfg.ResolveUser = func(context.Context, string) (string, error) { return "admin", nil }
			var calls atomic.Int32
			s.SetLocalTools(func(context.Context, string, string, string, string) []LocalTool {
				return []LocalTool{{Name: "fixture_change", Run: func(context.Context, LocalCall) (any, error) { calls.Add(1); return "ok", nil }}}
			})
			token, _, err := s.CreateMCPToken(ctx, "u1", "fixture", "fixture", "operate", time.Second)
			if err != nil {
				t.Fatal(err)
			}
			a, err := s.queueMCPApproval(ctx, MCPApproval{UserID: "u1", Role: "admin", TokenID: token.ID, Tool: "fixture_change", HostIDs: []string{"h1"}, Arguments: map[string]any{"hostId": "h1", "clusterId": "c1", "namespace": "n1"}})
			if err != nil {
				t.Fatal(err)
			}
			policy := MCPTokenPolicy{}
			switch kind {
			case "hosts":
				policy.Hosts = []string{"h2"}
			case "tools":
				policy.Tools = []string{"other"}
			case "clusters":
				policy.Clusters = []string{"c2"}
			case "projects":
				policy.Projects = []string{"n2"}
			case "expired":
				s.cfg.Now = func() time.Time { return time.Now().Add(2 * time.Second) }
			case "demoted":
				s.cfg.ResolveUser = func(context.Context, string) (string, error) { return "member", nil }
			case "disabled":
				s.cfg.ResolveUser = func(context.Context, string) (string, error) { return "", ErrActionDenied }
			}
			if _, err := s.UpdateMCPTokenPolicy(ctx, token.ID, policy); err != nil {
				t.Fatal(err)
			}
			if _, err := s.DecideMCPApproval(ctx, a.ID, true, "approver"); err != nil {
				t.Fatal(err)
			}
			for i := 0; i < 100; i++ {
				state, err := s.MCPApprovalFor(ctx, token.ID, a.ID)
				if err != nil {
					t.Fatal(err)
				}
				if state.Status == "failed" {
					if calls.Load() != 0 {
						t.Fatal("restricted approval executed")
					}
					return
				}
				time.Sleep(time.Millisecond)
			}
			t.Fatal("restricted approval did not fail")
		})
	}
}

func TestRepairRunTimerExpiresWithoutAnotherRequest(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		s := &Service{}
		run, err := s.StartRun(context.Background(), "fixture", "timer", "", nil, func(_ context.Context, w io.Writer) error {
			_, err := io.WriteString(w, "data: fixture\n\n")
			return err
		})
		if err != nil {
			t.Fatal(err)
		}
		synctest.Wait()
		time.Sleep(runRetention + time.Second)
		synctest.Wait()
		// Use the original public run handle; FindRun would itself lazily prune
		// and therefore could hide a broken independent timer.
		var output bytes.Buffer
		if err := run.Pump(context.Background(), &output, 0); err != ErrRunNotFound {
			t.Fatal("payload survived independent retention timer", err)
		}
	})
}

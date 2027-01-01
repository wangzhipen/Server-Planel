package ai

import (
	"context"
	"github.com/dapenginfo/server-panel-v4/internal/postgres"
	"github.com/google/uuid"
	"github.com/jackc/pgx/v5/pgxpool"
	"os"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"
)

// This integration test never uses the panel schema for writes. A random
// isolated schema clones only table definitions and is dropped on exit.
func TestRepairPostgres(t *testing.T) {
	dsn := os.Getenv("PANEL_REPAIR_TEST_DATABASE_URL")
	if dsn == "" {
		t.Skip("isolated PostgreSQL acceptance DSN not supplied")
	}
	ctx, cancel := context.WithTimeout(context.Background(), 90*time.Second)
	defer cancel()
	adminCfg, err := pgxpool.ParseConfig(dsn)
	if err != nil {
		t.Fatal("invalid test DSN")
	}
	adminCfg.MaxConns = 1
	admin, err := pgxpool.NewWithConfig(ctx, adminCfg)
	if err != nil {
		t.Fatal("connect PostgreSQL failed")
	}
	defer admin.Close()
	schema := "ai_repair_" + strings.ReplaceAll(uuid.NewString(), "-", "")
	if _, err = admin.Exec(ctx, "CREATE SCHEMA "+schema); err != nil {
		t.Fatal(err)
	}
	defer func() {
		dropCtx, c := context.WithTimeout(context.Background(), 10*time.Second)
		defer c()
		if _, err := admin.Exec(dropCtx, "DROP SCHEMA "+schema+" CASCADE"); err != nil {
			t.Error("isolated test schema cleanup failed", err)
		}
	}()
	cfg, err := pgxpool.ParseConfig(dsn)
	if err != nil {
		t.Fatal("invalid DSN")
	}
	cfg.MaxConns = 4
	cfg.ConnConfig.RuntimeParams["search_path"] = schema
	pool, err := pgxpool.NewWithConfig(ctx, cfg)
	if err != nil {
		t.Fatal(err)
	}
	defer pool.Close()
	for _, table := range []string{"ai_conversations", "ai_messages", "ai_usage_records", "ai_memory_entries", "ai_conversation_summaries"} {
		if _, err := pool.Exec(ctx, "CREATE TABLE "+table+" (LIKE public."+table+" INCLUDING ALL)"); err != nil {
			t.Fatal(err)
		}
	}
	if _, err := pool.Exec(ctx, `ALTER TABLE ai_messages ADD COLUMN IF NOT EXISTS images_json text NOT NULL DEFAULT '[]'`); err != nil {
		t.Fatal(err)
	}
	db := postgres.OpenSQLDB(pool)
	defer db.Close()
	if err := EnsureExtensionSchema(ctx, db); err != nil {
		t.Fatal(err)
	}
	makeService := func() *Service {
		s := NewPostgresService(db, Config{ResolveUser: func(context.Context, string) (string, error) { return "admin", nil }})
		s.SetExtensionsReady(true)
		s.SetMemoryStore(NewPostgresMemoryStore(db))
		return s
	}
	s := makeService()
	t.Run("cache usage migration and billing", func(t *testing.T) {
		if err := EnsureExtensionSchema(ctx, db); err != nil {
			t.Fatal(err)
		}
		checkCacheAccounting(t, makeService())
	})
	t.Run("durable claim across service instances", func(t *testing.T) {
		var count atomic.Int32
		tool := LocalTool{Name: "fixture_change", Run: func(context.Context, LocalCall) (any, error) { count.Add(1); return "ok", nil }}
		restored := makeService()
		for _, svc := range []*Service{s, restored} {
			svc.SetLocalTools(func(context.Context, string, string, string, string) []LocalTool { return []LocalTool{tool} })
		}
		token := s.storeAction(ctx, pendingAction{userID: "fixture", role: "admin", tool: tool, expires: time.Now().Add(time.Minute)})
		var wg sync.WaitGroup
		start := make(chan struct{})
		for i := 0; i < 20; i++ {
			svc := s
			if i%2 == 0 {
				svc = restored
			}
			wg.Add(1)
			go func() { defer wg.Done(); <-start; _, _ = svc.ConfirmAction(ctx, "fixture", "admin", token) }()
		}
		close(start)
		wg.Wait()
		if count.Load() != 1 {
			t.Fatalf("executions=%d", count.Load())
		}
	})
	t.Run("approval CAS", func(t *testing.T) {
		var count atomic.Int32
		ran := make(chan struct{}, 20)
		s.SetLocalTools(func(context.Context, string, string, string, string) []LocalTool {
			return []LocalTool{{Name: "fixture_change", Run: func(context.Context, LocalCall) (any, error) { count.Add(1); ran <- struct{}{}; return "ok", nil }}}
		})
		token, _, err := s.CreateMCPToken(ctx, "fixture", "fixture", "fixture", "operate", time.Minute)
		if err != nil {
			t.Fatal(err)
		}
		a, err := s.queueMCPApproval(ctx, MCPApproval{UserID: "fixture", Role: "admin", Tool: "fixture_change", TokenID: token.ID})
		if err != nil {
			t.Fatal(err)
		}
		var wg sync.WaitGroup
		var accepted atomic.Int32
		start := make(chan struct{})
		for i := 0; i < 20; i++ {
			wg.Add(1)
			go func() {
				defer wg.Done()
				<-start
				if _, err := s.DecideMCPApproval(ctx, a.ID, true, "fixture"); err == nil {
					accepted.Add(1)
				}
			}()
		}
		close(start)
		wg.Wait()
		select {
		case <-ran:
		case <-time.After(2 * time.Second):
			t.Fatal("valid approval failed")
		}
		if accepted.Load() != 1 || count.Load() != 1 {
			t.Fatalf("accepted=%d executed=%d", accepted.Load(), count.Load())
		}
		// Wait for the async result to be durable before cleaning the isolated DB.
		for i := 0; i < 100; i++ {
			state, _ := s.MCPApprovalFor(ctx, token.ID, a.ID)
			if state.Status == "done" {
				return
			}
			time.Sleep(10 * time.Millisecond)
		}
		t.Fatal("approval result not persisted")
	})
	t.Run("policy telemetry CAS and revocation", func(t *testing.T) {
		token, secret, err := s.CreateMCPToken(ctx, "fixture", "fixture", "policy", "operate", time.Minute)
		if err != nil {
			t.Fatal(err)
		}
		read, release := make(chan struct{}), make(chan struct{})
		s.cfg.Now = func() time.Time { close(read); <-release; return time.Now() }
		done := make(chan error, 1)
		go func() { _, e := s.MCPTokenUser(ctx, secret); done <- e }()
		<-read
		if _, err := s.UpdateMCPTokenPolicy(ctx, token.ID, MCPTokenPolicy{Hosts: []string{"allowed"}}); err != nil {
			close(release)
			t.Fatal(err)
		}
		close(release)
		if err := <-done; err != nil {
			t.Fatal(err)
		}
		s.cfg.Now = time.Now
		tokens, err := s.MCPTokens(ctx)
		if err != nil {
			t.Fatal(err)
		}
		found := false
		for _, item := range tokens {
			if item.ID == token.ID {
				found = len(item.Hosts) == 1 && item.Hosts[0] == "allowed"
			}
		}
		if !found {
			t.Fatal("last-used overwrote policy")
		}
		var calls atomic.Int32
		s.SetLocalTools(func(context.Context, string, string, string, string) []LocalTool {
			return []LocalTool{{Name: "fixture_change", Run: func(context.Context, LocalCall) (any, error) { calls.Add(1); return "ok", nil }}}
		})
		a, err := s.queueMCPApproval(ctx, MCPApproval{UserID: "fixture", Role: "admin", Tool: "fixture_change", HostIDs: []string{"allowed"}, TokenID: token.ID})
		if err != nil {
			t.Fatal(err)
		}
		if err := s.DeleteMCPToken(ctx, token.ID); err != nil {
			t.Fatal(err)
		}
		if _, err := s.DecideMCPApproval(ctx, a.ID, true, "fixture"); err != nil {
			t.Fatal(err)
		}
		for i := 0; i < 100; i++ {
			state, _ := s.MCPApprovalFor(ctx, token.ID, a.ID)
			if state.Status == "failed" {
				if calls.Load() != 0 {
					t.Fatal("revoked token executed")
				}
				return
			}
			time.Sleep(10 * time.Millisecond)
		}
		t.Fatal("revoked approval not refused")
	})

	t.Run("monotonic summary and Unicode quota", func(t *testing.T) {
		store := NewPostgresSummaryStore(db)
		for _, version := range []int{24, 12} {
			if _, err := store.Upsert(ctx, ConversationSummary{UserID: "fixture", ConversationID: "c", Summary: "safe facts", Version: version}); err != nil {
				t.Fatal(err)
			}
		}
		summary, _, err := store.Get(ctx, "fixture", "c")
		if err != nil || summary.Version != 24 {
			t.Fatal("summary regression", err)
		}
		content := strings.Repeat("中", (1<<20)/3)
		var changes []ProjectChange
		for _, name := range []string{"a", "b", "c", "d", "e", "f"} {
			changes = append(changes, ProjectChange{Path: name + ".txt", Content: content})
		}
		if _, err := s.ProjectApply(ctx, "fixture", "quota", "quota", changes); err == nil {
			t.Fatal("oversize project accepted")
		}
	})
	t.Run("owned screenshot persistence and cleanup", func(t *testing.T) {
		c, err := s.CreateConversation(ctx, "fixture", "fixture", "")
		if err != nil {
			t.Fatal(err)
		}
		image := "data:image/png;base64,iVBORw0KGgo="
		if _, err := s.AddMessage(ctx, "fixture", c.ID, Message{Role: "user", Content: "look", Images: []string{image}}); err != nil {
			t.Fatal(err)
		}
		restored := makeService()
		rows, err := restored.Messages(ctx, "fixture", c.ID, 10, 0)
		if err != nil || len(rows) != 1 || len(rows[0].Images) != 1 {
			t.Fatal("image persistence failed", err)
		}
		input := ChatRequest{ConversationID: c.ID, Messages: []ChatMessage{{Role: "user", Content: "look"}, {Role: "user", Content: "again"}}}
		if err := restored.restoreConversationImages(ctx, "fixture", &input); err != nil {
			t.Fatal(err)
		}
		built, err := (&AIContextBuilder{}).Build(ctx, AIContextBuildRequest{Messages: input.Messages})
		if err != nil {
			t.Fatal(err)
		}
		messages := providerMessagesWithImages(built.Messages, input)
		found := false
		for _, m := range messages {
			if _, ok := m["content"].([]any); ok {
				found = true
			}
		}
		if !found {
			t.Fatal("followup lost image")
		}
		if _, err := restored.Messages(ctx, "other", c.ID, 10, 0); err == nil {
			t.Fatal("cross-user read admitted")
		}
		if err := s.DeleteConversation(ctx, "fixture", c.ID); err != nil {
			t.Fatal(err)
		}
	})
	t.Run("secret rejection and legacy scrub", func(t *testing.T) {
		memory := NewPostgresMemoryStore(db)
		entry, err := memory.Put(ctx, MemoryEntry{UserID: "fixture", Scope: MemoryUser, Key: "safe", Value: "safe fact"})
		if err != nil {
			t.Fatal(err)
		}
		if _, err = memory.Put(ctx, MemoryEntry{UserID: "fixture", Scope: MemoryUser, Key: "secret", Value: "密码为 FIXTURE_SECRET"}); err == nil {
			t.Fatal("secret accepted")
		}
		if _, err = db.ExecContext(ctx, `UPDATE ai_memory_entries SET value=? WHERE id=?`, "密码为 FIXTURE_SECRET", entry.ID); err != nil {
			t.Fatal(err)
		}
		if n, err := s.ScrubSensitiveContext(ctx); err != nil || n != 1 {
			t.Fatalf("scrubbed=%d err=%v", n, err)
		}
	})
}
func TestRepairProductionContextReadOnly(t *testing.T) {
	dsn := os.Getenv("PANEL_REPAIR_TEST_DATABASE_URL")
	if dsn == "" || os.Getenv("PANEL_REPAIR_PUBLIC_CONTEXT_CHECK") != "1" {
		t.Skip("explicit read-only production context check not requested")
	}
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	defer cancel()
	cfg, err := pgxpool.ParseConfig(dsn)
	if err != nil {
		t.Fatal("invalid DSN")
	}
	cfg.MaxConns = 1
	cfg.ConnConfig.RuntimeParams["default_transaction_read_only"] = "on"
	pool, err := pgxpool.NewWithConfig(ctx, cfg)
	if err != nil {
		t.Fatal("connect failed")
	}
	defer pool.Close()
	counts := map[string]int{}
	bad := 0
	for _, kind := range []string{"memory", "summary"} {
		query := `SELECT memory_key,value FROM public.ai_memory_entries`
		if kind == "summary" {
			query = `SELECT '',summary FROM public.ai_conversation_summaries`
		}
		rows, err := pool.Query(ctx, query)
		if err != nil {
			t.Fatal(err)
		}
		for rows.Next() {
			var key, value string
			if err := rows.Scan(&key, &value); err != nil {
				rows.Close()
				t.Fatal(err)
			}
			counts[kind]++
			if containsSensitiveMemory(key + " " + value) {
				bad++
			}
		}
		err = rows.Err()
		rows.Close()
		if err != nil {
			t.Fatal(err)
		}
	}
	var leftovers int
	if err := pool.QueryRow(ctx, `SELECT count(*) FROM pg_namespace WHERE nspname LIKE 'ai_repair_%'`).Scan(&leftovers); err != nil {
		t.Fatal(err)
	}
	t.Logf("memory rows=%d summary rows=%d sensitive remaining=%d isolated schemas remaining=%d", counts["memory"], counts["summary"], bad, leftovers)
	if bad != 0 || leftovers != 0 {
		t.Fatal("production context cleanup or isolated schema cleanup incomplete")
	}
}

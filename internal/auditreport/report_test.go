package auditreport

import (
	"bytes"
	"context"
	"database/sql"
	"strings"
	"testing"
	"time"

	"github.com/dapenginfo/server-panel-v4/internal/auditcase"
	"github.com/dapenginfo/server-panel-v4/internal/auditrules"
	"github.com/dapenginfo/server-panel-v4/internal/docgen"
	"github.com/dapenginfo/server-panel-v4/internal/logaudit"

	_ "modernc.org/sqlite"
)

func testDeps(t *testing.T) (Deps, *logaudit.Service) {
	t.Helper()
	db, err := sql.Open("sqlite", ":memory:")
	if err != nil {
		t.Fatal(err)
	}
	db.SetMaxOpenConns(1)
	t.Cleanup(func() { db.Close() })
	key := []byte("0123456789abcdef0123456789abcdef")
	now := time.Date(2026, 11, 17, 9, 0, 0, 0, time.UTC)
	service := &logaudit.Service{Store: logaudit.NewSQLStore(db, key), Now: func() time.Time { return now }}
	engine := &auditrules.Engine{DB: db, Now: func() time.Time { return now }}
	service.Stored = engine.OnHostEvents
	return Deps{LogAudit: service, Rules: engine, Key: key, Now: func() time.Time { return now }, HostName: func(_ context.Context, id string) string { return "web-" + id }}, service
}

func TestWeeklyAndCompliance(t *testing.T) {
	ctx := context.Background()
	deps, service := testDeps(t)
	at := deps.now().Add(-24 * time.Hour)
	events := []logaudit.Event{
		{Kind: logaudit.KindLoginFailure, Origin: "198.51.100.7", Actor: "root", At: at},
		{Kind: logaudit.KindLoginFailure, Origin: "198.51.100.7", Actor: "root", At: at.Add(time.Second)},
		{Kind: logaudit.KindLoginSuccess, Origin: "203.0.113.2", Actor: "ops", At: at.Add(time.Minute)},
		{Kind: logaudit.KindAccountCreated, Target: "eve", At: at.Add(2 * time.Minute)},
		{Kind: logaudit.KindLogCleared, Target: "/var/log/auth.log", At: at.Add(3 * time.Minute)},
	}
	if _, err := service.RecordPanel(ctx, "h1", events); err != nil {
		t.Fatal(err)
	}
	report, err := BuildWeekly(ctx, deps, 7)
	if err != nil {
		t.Fatal(err)
	}
	if len(report.Hosts) != 1 || report.Hosts[0].LoginFailure != 2 || report.Hosts[0].AccountChanges != 1 || report.Hosts[0].Name != "web-h1" {
		t.Fatalf("hosts: %+v", report.Hosts)
	}
	if len(report.FailedOrigins) != 1 || report.FailedOrigins[0].Count != 2 || len(report.Changes) != 1 {
		t.Fatalf("origins/changes: %+v %+v", report.FailedOrigins, report.Changes)
	}
	if len(report.Rules) != 1 || report.Rules[0].Rule != auditrules.RuleLogCleared {
		t.Fatalf("rules: %+v", report.Rules)
	}
	page := docgen.HTML(WeeklyDocument(report, docgen.English))
	if !strings.Contains(page, "Top failed-login origins") || !strings.Contains(page, "198.51.100.7") || !strings.Contains(page, "Log cleared") {
		t.Fatalf("page: %s", page)
	}
	if text := WeeklyText(report); !strings.Contains(text, "失败 2 次") {
		t.Fatalf("text: %s", text)
	}
	var buffer bytes.Buffer
	if err := WriteCompliance(ctx, &buffer, deps, "admin"); err != nil {
		t.Fatal(err)
	}
	check, err := auditcase.Verify(bytes.NewReader(buffer.Bytes()), int64(buffer.Len()), deps.Key)
	if err != nil || !check.Intact || check.Signature != "valid" || check.Kind != "compliance" {
		t.Fatalf("compliance: %+v %v", check, err)
	}
	item := auditcase.Investigation{ID: "i1", Name: "auth.log cleared", HostIDs: []string{"h1"}, From: at.Add(-time.Hour), To: at.Add(time.Hour)}
	buffer.Reset()
	if err := WriteInvestigation(ctx, &buffer, deps, item, "admin"); err != nil {
		t.Fatal(err)
	}
	check, err = auditcase.Verify(bytes.NewReader(buffer.Bytes()), int64(buffer.Len()), deps.Key)
	if err != nil || !check.Intact || check.Signature != "valid" || check.Title != "auth.log cleared" {
		t.Fatalf("investigation: %+v %v", check, err)
	}
	if !bytes.Contains(buffer.Bytes(), []byte("host-events.jsonl")) {
		t.Fatal("host events missing")
	}
}

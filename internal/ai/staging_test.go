package ai

import (
	"context"
	"errors"
	"strings"
	"testing"
	"time"
)

func reviewTestService(t *testing.T) *Service {
	t.Helper()
	service, db := newTestService(t)
	ctx := context.Background()
	if err := ensureSchema(ctx, db); err != nil {
		t.Fatal(err)
	}
	if err := EnsureExtensionSchema(ctx, db); err != nil {
		t.Fatal(err)
	}
	service.SetExtensionsReady(true)
	return service
}

func TestStageChangeUpdatesDropsAndResolves(t *testing.T) {
	s := reviewTestService(t)
	ctx := context.Background()
	first, dropped, err := s.StageChange(ctx, "u1", StagedChange{WorkspaceID: "w1", ConversationID: "c1", RunID: "r1", Path: "a.txt", Kind: "edit", BaseHash: "h", BaseContent: "one\n", NewContent: "two\n"})
	if err != nil || dropped || first.ID == "" || first.Status != StagedPending {
		t.Fatalf("stage: %+v %v %v", first, dropped, err)
	}
	// A later edit of the same file updates the pending row.
	second, _, err := s.StageChange(ctx, "u1", StagedChange{WorkspaceID: "w1", ConversationID: "c1", RunID: "r2", Path: "a.txt", Kind: "edit", BaseHash: "other", BaseContent: "two\n", NewContent: "three\n"})
	if err != nil || second.ID != first.ID || second.BaseContent != "one\n" || second.NewContent != "three\n" || second.RunID != "r2" {
		t.Fatalf("update: %+v %v", second, err)
	}
	if got, ok := s.PendingStaged(ctx, "u1", "w1", "a.txt"); !ok || got.NewContent != "three\n" {
		t.Fatalf("pending: %+v %v", got, ok)
	}
	if _, ok := s.PendingStaged(ctx, "u2", "w1", "a.txt"); ok {
		t.Fatal("another user sees the staged edit")
	}
	// Back to what is on disk: the row goes.
	if _, dropped, err := s.StageChange(ctx, "u1", StagedChange{WorkspaceID: "w1", RunID: "r3", Path: "a.txt", Kind: "edit", NewContent: "one\n"}); err != nil || !dropped {
		t.Fatalf("drop: %v %v", dropped, err)
	}
	if items, _ := s.StagedChanges(ctx, "u1", "w1", ""); len(items) != 0 {
		t.Fatalf("dropped edit still listed: %+v", items)
	}
	staged, _, _ := s.StageChange(ctx, "u1", StagedChange{WorkspaceID: "w1", ConversationID: "c1", RunID: "r1", Path: "b.txt", Kind: "create", BaseHash: "absent", NewContent: "new\n"})
	if _, err := s.StagedChangeByID(ctx, "u1", "w2", staged.ID); !errors.Is(err, ErrStagedNotFound) {
		t.Fatalf("other workspace: %v", err)
	}
	if err := s.ResolveStaged(ctx, "u1", staged.ID, StagedRejected, "none", "  不要这个文件  "); err != nil {
		t.Fatal(err)
	}
	if err := s.ResolveStaged(ctx, "u1", staged.ID, StagedAccepted, "all", ""); !errors.Is(err, ErrStagedResolved) {
		t.Fatalf("second decision: %v", err)
	}
	got, _ := s.StagedChangeByID(ctx, "u1", "w1", staged.ID)
	if got.Status != StagedRejected || got.Reason != "不要这个文件" {
		t.Fatalf("resolved: %+v", got)
	}
}

func TestStageChangeLimit(t *testing.T) {
	s := reviewTestService(t)
	ctx := context.Background()
	for index := 0; index < maxPendingStaged; index++ {
		if _, _, err := s.StageChange(ctx, "u1", StagedChange{WorkspaceID: "w1", Path: "f" + string(rune('a'+index%26)) + strings.Repeat("x", index/26), Kind: "edit", NewContent: "x"}); err != nil {
			t.Fatal(index, err)
		}
	}
	if _, _, err := s.StageChange(ctx, "u1", StagedChange{WorkspaceID: "w1", Path: "one-more", Kind: "edit", NewContent: "x"}); !errors.Is(err, ErrStagedLimit) {
		t.Fatalf("limit: %v", err)
	}
	// The limit is per person.
	if _, _, err := s.StageChange(ctx, "u2", StagedChange{WorkspaceID: "w1", Path: "one-more", Kind: "edit", NewContent: "x"}); err != nil {
		t.Fatal(err)
	}
}

func TestReviewSectionTellsDecisionsOnce(t *testing.T) {
	s := reviewTestService(t)
	ctx := context.Background()
	if section := s.reviewSection(ctx, "u1", "c1", true); !strings.Contains(section, "审阅模式") {
		t.Fatalf("review mode not described: %q", section)
	}
	if section := s.reviewSection(ctx, "u1", "c1", false); section != "" {
		t.Fatalf("nothing to say: %q", section)
	}
	a, _, _ := s.StageChange(ctx, "u1", StagedChange{WorkspaceID: "w1", ConversationID: "c1", Path: "a.txt", Kind: "edit", NewContent: "x"})
	b, _, _ := s.StageChange(ctx, "u1", StagedChange{WorkspaceID: "w1", ConversationID: "c1", Path: "b.txt", Kind: "edit", NewContent: "x"})
	s.StageChange(ctx, "u1", StagedChange{WorkspaceID: "w1", ConversationID: "c1", Path: "c.txt", Kind: "edit", NewContent: "x"})
	_ = s.ResolveStaged(ctx, "u1", a.ID, StagedRejected, "none", "命名不对")
	_ = s.ResolveStaged(ctx, "u1", b.ID, StagedPartial, "1/2", "")
	section := s.reviewSection(ctx, "u1", "c1", false)
	for _, want := range []string{"拒绝了 a.txt，原因：命名不对", "部分接受 b.txt（接受的块：1/2）", "还在等用户审阅的文件\nc.txt"} {
		if !strings.Contains(section, want) {
			t.Fatalf("missing %q in %q", want, section)
		}
	}
	again := s.reviewSection(ctx, "u1", "c1", false)
	if strings.Contains(again, "a.txt") || strings.Contains(again, "b.txt") || !strings.Contains(again, "c.txt") {
		t.Fatalf("decisions told twice: %q", again)
	}
	if other := s.reviewSection(ctx, "u1", "c2", false); other != "" {
		t.Fatalf("other conversation: %q", other)
	}
}

func TestCheckpointChangesAndCut(t *testing.T) {
	s := reviewTestService(t)
	ctx := context.Background()
	conversation, err := s.CreateConversation(ctx, "u1", "t", "h1")
	if err != nil {
		t.Fatal(err)
	}
	conv := conversation.ID
	ws, err := s.SaveWorkspace(ctx, Workspace{UserID: "u1", HostID: "h1", Root: "/srv/app"})
	if err != nil {
		t.Fatal(err)
	}
	step := func() { time.Sleep(3 * time.Millisecond) }
	addRun := func(id string) {
		now := formatTime(time.Now())
		if _, err := s.db.ExecContext(ctx, `INSERT INTO ai_runs (id,user_id,role,conversation_id,host_id,kind,title,status,steps,waiting,todo,tokens,error,request,started_at,updated_at,finished_at) VALUES (?,?,'admin',?,'h1','chat','t','done',1,0,'',0,'','',?,?,'')`, id, "u1", conv, now, now); err != nil {
			t.Fatal(err)
		}
	}
	change := func(run, path string) {
		if _, err := s.RecordWorkspaceChange(ctx, WorkspaceChange{UserID: "u1", WorkspaceID: ws.ID, RunID: run, Path: path, Kind: "edit", Added: 1}); err != nil {
			t.Fatal(err)
		}
	}
	first, _, err := s.addMessageOnce(ctx, "u1", conv, Message{ID: requestMessageID("u1", conv, "r1", "user"), Role: "user", Content: "first"})
	if err != nil {
		t.Fatal(err)
	}
	step()
	addRun("r1")
	change("r1", "a.go")
	step()
	s.addMessageOnce(ctx, "u1", conv, Message{Role: "assistant", Content: "done one"})
	step()
	s.addMessageOnce(ctx, "u1", conv, Message{ID: requestMessageID("u1", conv, "r2", "user"), Role: "user", Content: "second"})
	step()
	addRun("r2")
	change("r2", "b.go")
	step()
	s.addMessageOnce(ctx, "u1", conv, Message{Role: "assistant", Content: "done two"})

	point, err := s.ConversationCheckpoint(ctx, "u1", conv, "", "r2")
	if err != nil || point.Message.Content != "second" {
		t.Fatalf("checkpoint by request: %+v %v", point, err)
	}
	if _, err := s.ConversationCheckpoint(ctx, "u2", conv, first.ID, ""); err == nil {
		t.Fatal("another user's message")
	}
	messages, _ := s.Messages(ctx, "u1", conv, 50, 0)
	var assistantID string
	for _, message := range messages {
		if message.Role == "assistant" {
			assistantID = message.ID
		}
	}
	if _, err := s.ConversationCheckpoint(ctx, "u1", conv, assistantID, ""); !errors.Is(err, ErrNotUserMessage) {
		t.Fatalf("assistant message: %v", err)
	}
	changes, err := s.ChangesSince(ctx, "u1", conv, point)
	if err != nil || len(changes[ws.ID]) != 1 {
		t.Fatalf("since second: %+v %v", changes, err)
	}
	s.StageChange(ctx, "u1", StagedChange{WorkspaceID: ws.ID, ConversationID: conv, Path: "c.go", Kind: "edit", NewContent: "x"})
	if dropped, _ := s.DiscardStagedSince(ctx, "u1", conv, point); dropped != 1 {
		t.Fatalf("staged dropped: %d", dropped)
	}
	removed, err := s.CutConversation(ctx, "u1", conv, point)
	if err != nil || removed != 2 {
		t.Fatalf("cut: %d %v", removed, err)
	}
	if left, _ := s.Messages(ctx, "u1", conv, 50, 0); len(left) != 2 {
		t.Fatalf("left: %+v", left)
	}
	if _, err := s.ConversationCheckpoint(ctx, "u1", conv, "", "r2"); err == nil {
		t.Fatal("cut message still found")
	}
	firstPoint, _ := s.ConversationCheckpoint(ctx, "u1", conv, first.ID, "")
	if changes, _ := s.ChangesSince(ctx, "u1", conv, firstPoint); len(changes[ws.ID]) != 2 {
		t.Fatalf("since first: %+v", changes)
	}
	if s.ConversationBusy("u1", conv) {
		t.Fatal("busy with no run")
	}
}

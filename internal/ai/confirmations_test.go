package ai

import (
	"context"
	"strings"
	"testing"
	"time"
)

type confirmFixture struct {
	service  *Service
	tool     LocalTool
	ran      *int
	notified []string
	records  []string
}

func newConfirmFixture(t *testing.T) *confirmFixture {
	t.Helper()
	db := streamTestDB(t)
	ran := 0
	f := &confirmFixture{ran: &ran}
	f.tool = LocalTool{Name: "service_restart", Risk: "L2", RiskFor: func(arguments map[string]any) string {
		if arguments["action"] == "delete" {
			return "L3"
		}
		return "L2"
	}, NoUndo: "restart", Run: func(context.Context, LocalCall) (any, error) { ran++; return "ok", nil }}
	f.service = NewService(db, Config{})
	if !f.service.extensions() {
		t.Fatal("extension tables are required for this test")
	}
	f.service.SetLocalTools(func(context.Context, string, string, string, string) []LocalTool { return []LocalTool{f.tool} })
	f.service.SetConfirmationHooks(ConfirmationHooks{
		Notify: func(userID, title, text, link string) { f.notified = append(f.notified, userID+" "+link+" "+text) },
		Record: func(_ context.Context, userID, action, hostID, target, message string) {
			f.records = append(f.records, userID+" "+action+" "+target)
		},
	})
	return f
}

func (f *confirmFixture) propose(t *testing.T, userID string, arguments map[string]any) MCPConfirmation {
	t.Helper()
	_, err, plan := f.service.invokeLocal(context.Background(), ChatRequest{UserID: userID, UserRole: "admin", HostID: "h1"}, f.tool, arguments)
	if err != nil || plan.Token == "" {
		t.Fatalf("propose: plan=%+v err=%v", plan, err)
	}
	return plan
}

func TestWaitingChangesListAndConfirmByID(t *testing.T) {
	f := newConfirmFixture(t)
	ctx := context.Background()
	plan := f.propose(t, "u1", map[string]any{"action": "restart"})
	if until := time.Until(plan.ExpiresAt); until < 23*time.Hour || until > 25*time.Hour {
		t.Fatalf("a change waits a day, got %v", until)
	}
	items, err := f.service.Waiting(ctx, "u1")
	if err != nil || len(items) != 1 || items[0].ID == "" || items[0].Tool != "service_restart" || items[0].HostID != "h1" || items[0].Risk != "L2" {
		t.Fatalf("waiting list: %+v %v", items, err)
	}
	if items[0].Undo == nil || items[0].Undo["available"] != false {
		t.Fatalf("the list shows the same undo note as the card: %+v", items[0].Undo)
	}
	// Somebody else's list is empty, and they cannot run or cancel it.
	if other, _ := f.service.Waiting(ctx, "u2"); len(other) != 0 {
		t.Fatalf("u2 sees u1's change: %+v", other)
	}
	if _, err := f.service.ConfirmWaiting(ctx, "u2", "admin", items[0].ID, true); err != ErrActionDenied || *f.ran != 0 {
		t.Fatalf("cross-user confirm: err=%v ran=%d", err, *f.ran)
	}
	if err := f.service.RejectWaiting(ctx, "u2", items[0].ID); err != ErrActionDenied {
		t.Fatalf("cross-user reject: %v", err)
	}
	result, err := f.service.ConfirmWaiting(ctx, "u1", "admin", items[0].ID, false)
	if err != nil || result["status"] != "success" || *f.ran != 1 {
		t.Fatalf("confirm by id: %+v %v ran=%d", result, err, *f.ran)
	}
	// It ran once: neither the card nor the list can run it again.
	if _, err := f.service.ConfirmAction(ctx, "u1", "admin", plan.Token); err != ErrActionNotFound || *f.ran != 1 {
		t.Fatalf("card after the list: err=%v ran=%d", err, *f.ran)
	}
	if _, err := f.service.ConfirmWaiting(ctx, "u1", "admin", items[0].ID, false); err != ErrActionNotFound || *f.ran != 1 {
		t.Fatalf("list twice: err=%v ran=%d", err, *f.ran)
	}
}

func TestWaitingCardConfirmRemovesItFromTheList(t *testing.T) {
	f := newConfirmFixture(t)
	ctx := context.Background()
	plan := f.propose(t, "u1", map[string]any{"action": "restart"})
	items, _ := f.service.Waiting(ctx, "u1")
	if _, err := f.service.ConfirmAction(ctx, "u1", "admin", plan.Token); err != nil || *f.ran != 1 {
		t.Fatalf("card confirm: %v", err)
	}
	if left, _ := f.service.Waiting(ctx, "u1"); len(left) != 0 {
		t.Fatalf("confirmed change still listed: %+v", left)
	}
	if _, err := f.service.ConfirmWaiting(ctx, "u1", "admin", items[0].ID, true); err != ErrActionNotFound || *f.ran != 1 {
		t.Fatalf("list after the card: err=%v ran=%d", err, *f.ran)
	}
}

func TestWaitingL3NeedsTheSecondConfirmation(t *testing.T) {
	f := newConfirmFixture(t)
	ctx := context.Background()
	f.propose(t, "u1", map[string]any{"action": "delete"})
	items, _ := f.service.Waiting(ctx, "u1")
	if len(items) != 1 || items[0].Risk != "L3" {
		t.Fatalf("L3 listed: %+v", items)
	}
	if _, err := f.service.ConfirmWaiting(ctx, "u1", "admin", items[0].ID, false); err != ErrWaitingL3 || *f.ran != 0 {
		t.Fatalf("L3 without the second confirmation: err=%v ran=%d", err, *f.ran)
	}
	// Still waiting after the refusal.
	if left, _ := f.service.Waiting(ctx, "u1"); len(left) != 1 {
		t.Fatalf("refused L3 must stay listed: %+v", left)
	}
	if result, err := f.service.ConfirmWaiting(ctx, "u1", "admin", items[0].ID, true); err != nil || result["status"] != "success" || *f.ran != 1 {
		t.Fatalf("L3 with the second confirmation: %+v %v", result, err)
	}
}

func TestWaitingRejectAndReadOnlyHost(t *testing.T) {
	f := newConfirmFixture(t)
	ctx := context.Background()
	f.propose(t, "u1", map[string]any{"action": "restart"})
	items, _ := f.service.Waiting(ctx, "u1")
	if err := f.service.RejectWaiting(ctx, "u1", items[0].ID); err != nil {
		t.Fatal(err)
	}
	if _, err := f.service.ConfirmWaiting(ctx, "u1", "admin", items[0].ID, true); err != ErrActionNotFound || *f.ran != 0 {
		t.Fatalf("rejected change ran: err=%v ran=%d", err, *f.ran)
	}
	// A host switched to read-only after the change was proposed refuses it.
	f.propose(t, "u1", map[string]any{"action": "restart"})
	items, _ = f.service.Waiting(ctx, "u1")
	if _, err := f.service.SetHostPolicies(ctx, map[string]string{"h1": HostAIReadOnly}); err != nil {
		t.Fatal(err)
	}
	if _, err := f.service.ConfirmWaiting(ctx, "u1", "admin", items[0].ID, true); err == nil || *f.ran != 0 {
		t.Fatalf("read-only host ran a waiting change: err=%v ran=%d", err, *f.ran)
	}
}

func TestWaitingAnnouncedOnceWithoutApproveLink(t *testing.T) {
	f := newConfirmFixture(t)
	ctx := context.Background()
	f.propose(t, "u1", map[string]any{"action": "restart"})
	if _, announced := f.service.SweepWaiting(ctx, time.Now()); announced != 0 {
		t.Fatalf("a fresh change is not announced yet: %d", announced)
	}
	later := time.Now().Add(confirmNotifyAfter + time.Minute)
	if _, announced := f.service.SweepWaiting(ctx, later); announced != 1 || len(f.notified) != 1 {
		t.Fatalf("announce after the delay: %d %v", announced, f.notified)
	}
	message := f.notified[0]
	if !strings.HasPrefix(message, "u1 /ai?waiting=act_") {
		t.Fatalf("the message links to the waiting list: %q", message)
	}
	if strings.Contains(message, "aia_") || strings.Contains(message, "/confirm") {
		t.Fatalf("the message must not carry a token or approve link: %q", message)
	}
	if _, announced := f.service.SweepWaiting(ctx, later.Add(time.Minute)); announced != 0 || len(f.notified) != 1 {
		t.Fatalf("announced twice: %v", f.notified)
	}
}

func TestWaitingExpiresAndIsRecorded(t *testing.T) {
	f := newConfirmFixture(t)
	ctx := context.Background()
	plan := f.propose(t, "u1", map[string]any{"action": "restart"})
	items, _ := f.service.Waiting(ctx, "u1")
	expired, _ := f.service.SweepWaiting(ctx, time.Now().Add(actionTTL+time.Minute))
	if expired != 1 || len(f.records) != 1 || f.records[0] != "u1 ai.action.expired service_restart" {
		t.Fatalf("expiry recorded: %d %v", expired, f.records)
	}
	if _, err := f.service.ConfirmAction(ctx, "u1", "admin", plan.Token); err != ErrActionNotFound || *f.ran != 0 {
		t.Fatalf("expired card ran: err=%v ran=%d", err, *f.ran)
	}
	if _, err := f.service.ConfirmWaiting(ctx, "u1", "admin", items[0].ID, true); err != ErrActionNotFound || *f.ran != 0 {
		t.Fatalf("expired list item ran: err=%v ran=%d", err, *f.ran)
	}
}

func TestWaitingExpiredAtConfirmTimeIsRecorded(t *testing.T) {
	f := newConfirmFixture(t)
	ctx := context.Background()
	token := f.service.storeAction(ctx, pendingAction{userID: "u1", role: "admin", hostID: "h1", tool: f.tool, arguments: map[string]any{"action": "restart"}, risk: "L2", expires: time.Now().Add(-time.Second)})
	if _, err := f.service.ConfirmAction(ctx, "u1", "admin", token); err != ErrActionNotFound || *f.ran != 0 {
		t.Fatalf("expired: err=%v ran=%d", err, *f.ran)
	}
	if len(f.records) != 1 || !strings.Contains(f.records[0], "ai.action.expired") {
		t.Fatalf("an expiry found at confirm time is recorded too: %v", f.records)
	}
}

// Automatic runs (plan A7): read-only by default; "confirm" puts every change
// on the owner's waiting list and runs nothing; "auto" runs L2 but L3 still
// waits for a person.
func TestHeadlessRunsChangeOnlyAsAllowed(t *testing.T) {
	f := newConfirmFixture(t)
	ctx := context.Background()
	restart := map[string]any{"action": "restart"}
	if _, err, plan := f.service.invokeLocal(ctx, ChatRequest{UserID: "u1", UserRole: "admin", HostID: "h1", Headless: true}, f.tool, restart); err != errHeadlessChange || plan.Token != "" || *f.ran != 0 {
		t.Fatalf("read-only run: err=%v plan=%+v ran=%d", err, plan, *f.ran)
	}
	value, err, plan := f.service.invokeLocal(ctx, ChatRequest{UserID: "u1", UserRole: "admin", HostID: "h1", Headless: true, Autonomy: HeadlessConfirm}, f.tool, restart)
	result, _ := value.(map[string]any)
	if err != nil || plan.Token != "" || result["status"] != "waiting_confirmation" || *f.ran != 0 {
		t.Fatalf("confirm run: value=%v err=%v plan=%+v ran=%d", value, err, plan, *f.ran)
	}
	items, _ := f.service.Waiting(ctx, "u1")
	if len(items) != 1 || items[0].ID != result["waitingId"] {
		t.Fatalf("the change waits on the owner's list: %+v %v", items, result)
	}
	if _, err, _ := f.service.invokeLocal(ctx, ChatRequest{UserID: "u1", UserRole: "admin", HostID: "h1", Headless: true, Autonomy: HeadlessAuto}, f.tool, restart); err != nil || *f.ran != 1 {
		t.Fatalf("auto run of an L2 change: err=%v ran=%d", err, *f.ran)
	}
	value, err, _ = f.service.invokeLocal(ctx, ChatRequest{UserID: "u1", UserRole: "admin", HostID: "h1", Headless: true, Autonomy: HeadlessAuto}, f.tool, map[string]any{"action": "delete"})
	result, _ = value.(map[string]any)
	if err != nil || result["status"] != "waiting_confirmation" || result["risk"] != "L3" || *f.ran != 1 {
		t.Fatalf("an L3 change never runs by itself: value=%v err=%v ran=%d", value, err, *f.ran)
	}
	// A read-only account's automatic run changes nothing at all.
	if _, err, _ := f.service.invokeLocal(ctx, ChatRequest{UserID: "u3", UserRole: "readonly", HostID: "h1", Headless: true, Autonomy: HeadlessAuto}, f.tool, restart); err == nil || *f.ran != 1 {
		t.Fatalf("read-only account: err=%v ran=%d", err, *f.ran)
	}
	// A host whose AI access is read-only refuses before anything waits.
	if _, err := f.service.SetHostPolicies(ctx, map[string]string{"h1": HostAIReadOnly}); err != nil {
		t.Fatal(err)
	}
	before, _ := f.service.Waiting(ctx, "u1")
	if err := f.service.CheckHostAccess(ctx, []string{"h1"}, true); err == nil {
		t.Fatal("read-only host accepted a change")
	}
	if after, _ := f.service.Waiting(ctx, "u1"); len(after) != len(before) {
		t.Fatal("waiting list changed")
	}
}

func TestRunTokenCap(t *testing.T) {
	ctx, meter := withUsageMeter(context.Background())
	if meterFrom(ctx).overCap() {
		t.Fatal("no cap set")
	}
	meter.setCap(100)
	meter.mu.Lock()
	meter.total, meter.reported = 150, true
	meter.mu.Unlock()
	if !meterFrom(ctx).overCap() {
		t.Fatal("a run past its cap must stop")
	}
}

func TestWaitingAnswerSettlesTheRunThatEndedOnTheCard(t *testing.T) {
	f := newConfirmFixture(t)
	ctx := context.Background()
	db := f.service.db
	now := formatTime(time.Now())
	for _, run := range []struct{ id, user string }{{"r1", "u1"}, {"r2", "u2"}} {
		if _, err := db.ExecContext(ctx, `INSERT INTO ai_runs (id,user_id,role,conversation_id,host_id,kind,title,status,steps,waiting,todo,tokens,error,request,started_at,updated_at,finished_at) VALUES (?,?,'admin','c1','h1','chat','t',?,2,2,'',0,'','',?,?,'')`, run.id, run.user, RunWaiting, now, now); err != nil {
			t.Fatal(err)
		}
		for seq := 1; seq <= 2; seq++ {
			if _, err := db.ExecContext(ctx, `INSERT INTO ai_run_steps (run_id,seq,tool,status,mutating,verified,risk,summary,started_at,duration_ms) VALUES (?,?,'service_restart','waiting',0,'','L2','',?,0)`, run.id, seq, now); err != nil {
				t.Fatal(err)
			}
		}
	}
	for range 2 {
		if _, err, plan := f.service.invokeLocal(ctx, ChatRequest{UserID: "u1", UserRole: "admin", HostID: "h1", ConversationID: "c1"}, f.tool, map[string]any{"action": "restart"}); err != nil || plan.Token == "" {
			t.Fatalf("propose: %v", err)
		}
	}
	items, _ := f.service.Waiting(ctx, "u1")
	if len(items) != 2 {
		t.Fatalf("waiting: %+v", items)
	}
	state := func(runID string) (string, int, string) {
		var status, steps string
		var waiting int
		_ = db.QueryRowContext(ctx, `SELECT status,waiting FROM ai_runs WHERE id=?`, runID).Scan(&status, &waiting)
		rows, _ := db.QueryContext(ctx, `SELECT status FROM ai_run_steps WHERE run_id=? ORDER BY seq`, runID)
		defer rows.Close()
		for rows.Next() {
			var step string
			_ = rows.Scan(&step)
			steps += step + ","
		}
		return status, waiting, steps
	}
	if _, err := f.service.ConfirmWaiting(ctx, "u1", "admin", items[0].ID, true); err != nil {
		t.Fatal(err)
	}
	if status, waiting, steps := state("r1"); status != RunWaiting || waiting != 1 || steps != "completed,waiting," {
		t.Fatalf("after one confirm: %s %d %s", status, waiting, steps)
	}
	if err := f.service.RejectWaiting(ctx, "u1", items[1].ID); err != nil {
		t.Fatal(err)
	}
	if status, waiting, steps := state("r1"); status != RunDone || waiting != 0 || steps != "completed,cancelled," {
		t.Fatalf("after the last card: %s %d %s", status, waiting, steps)
	}
	// Another user's run in a conversation with the same id is not touched.
	if status, waiting, steps := state("r2"); status != RunWaiting || waiting != 2 || steps != "waiting,waiting," {
		t.Fatalf("u2's run changed: %s %d %s", status, waiting, steps)
	}
}

func TestRejectingTheLastCardEndsTheWaitingRun(t *testing.T) {
	f := newConfirmFixture(t)
	ctx := context.Background()
	db := f.service.db
	now := formatTime(time.Now())
	if _, err := db.ExecContext(ctx, `INSERT INTO ai_runs (id,user_id,role,conversation_id,host_id,kind,title,status,steps,waiting,todo,tokens,error,request,started_at,updated_at,finished_at) VALUES ('r1','u1','admin','c1','h1','chat','t',?,1,1,'',0,'','',?,?,'')`, RunWaiting, now, now); err != nil {
		t.Fatal(err)
	}
	tokens := []string{}
	for range 2 {
		_, err, plan := f.service.invokeLocal(ctx, ChatRequest{UserID: "u1", UserRole: "admin", HostID: "h1", ConversationID: "c1"}, f.tool, map[string]any{"action": "restart"})
		if err != nil || plan.Token == "" {
			t.Fatalf("propose: %v", err)
		}
		tokens = append(tokens, plan.Token)
	}
	status := func() string {
		var value string
		_ = db.QueryRowContext(ctx, `SELECT status FROM ai_runs WHERE id='r1'`).Scan(&value)
		return value
	}
	f.service.RejectAction("u1", tokens[0])
	if got := status(); got != RunWaiting {
		t.Fatalf("one card still open, run %s", got)
	}
	f.service.RejectAction("u1", tokens[1])
	if got := status(); got != RunDone {
		t.Fatalf("all cards rejected, run %s", got)
	}
}

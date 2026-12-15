package ai

import (
	"context"
	"errors"
	"strings"
	"testing"
	"time"
)

// changeFixture is a service with a toggle tool ("svc", undone by running
// itself with the opposite action), a tool that cannot be undone and one
// undone by its own Revert.
type changeFixture struct {
	service  *Service
	ran      []string
	reverted int
	verifyOK bool
	ctx      context.Context
}

func newChangeFixture(t *testing.T) *changeFixture {
	t.Helper()
	f := &changeFixture{verifyOK: true, ctx: context.Background()}
	f.service = NewService(streamTestDB(t), Config{})
	toggle := LocalTool{Name: "svc", Risk: "L2", Summary: func(arguments map[string]any) string { return "svc " + stringArgument(arguments, "action") },
		Run: func(_ context.Context, call LocalCall) (any, error) {
			f.ran = append(f.ran, stringArgument(call.Arguments, "action")+"@"+stringArgument(call.Arguments, "hostId"))
			return map[string]any{"hostId": stringArgument(call.Arguments, "hostId"), "action": stringArgument(call.Arguments, "action")}, nil
		},
		Verify: func(context.Context, LocalCall, any) Verification {
			return Verification{OK: f.verifyOK, Detail: "state checked"}
		},
		Undo: func(call LocalCall, _ any) UndoPlan {
			inverse := map[string]string{"start": "stop", "stop": "start"}[stringArgument(call.Arguments, "action")]
			if inverse == "" {
				return UndoPlan{Reason: "restart has no state to undo"}
			}
			return UndoPlan{Tool: "svc", Arguments: map[string]any{"hostId": stringArgument(call.Arguments, "hostId"), "action": inverse}, Summary: inverse}
		},
	}
	once := LocalTool{Name: "wipe", Risk: "L3", Run: func(context.Context, LocalCall) (any, error) { return map[string]any{"ok": true}, nil }, NoVerify: "nothing to read back", NoUndo: "deleted data cannot come back"}
	reverting := LocalTool{Name: "mapping", Risk: "L2", Run: func(context.Context, LocalCall) (any, error) { return map[string]any{"id": "m1"}, nil },
		Verify: func(context.Context, LocalCall, any) Verification { return Verification{OK: true} },
		Undo: func(LocalCall, any) UndoPlan {
			return UndoPlan{Arguments: map[string]any{"id": "m1"}, Summary: "remove m1"}
		},
		Revert: func(_ context.Context, call LocalCall) (any, error) {
			f.reverted++
			return map[string]any{"removed": call.Arguments["id"]}, nil
		},
	}
	f.service.SetLocalTools(func(_ context.Context, _, role, _, _ string) []LocalTool {
		if role == "operator-without-svc" {
			return []LocalTool{once}
		}
		return []LocalTool{toggle, once, reverting}
	})
	return f
}

func (f *changeFixture) tool(name string) LocalTool {
	for _, tool := range f.service.toolset(f.ctx, "u1", "admin", "", "") {
		if tool.Name == name {
			return tool
		}
	}
	panic(name)
}

// confirm runs a change the way an approved card does.
func (f *changeFixture) confirm(t *testing.T, name string, arguments map[string]any) map[string]any {
	t.Helper()
	token := f.service.storeAction(f.ctx, pendingAction{userID: "u1", role: "admin", hostID: stringArgument(arguments, "hostId"), tool: f.tool(name), arguments: arguments, risk: "L2", expires: time.Now().Add(time.Minute)})
	result, err := f.service.ConfirmAction(f.ctx, "u1", "admin", token)
	if err != nil {
		t.Fatal(err)
	}
	return result
}

func TestConfirmedChangeIsVerifiedRecordedAndUndoneOnce(t *testing.T) {
	f := newChangeFixture(t)
	result := f.confirm(t, "svc", map[string]any{"hostId": "h1", "action": "start"})
	id, _ := result["changeId"].(string)
	undo, _ := result["undo"].(map[string]any)
	if id == "" || result["verified"] != true || undo["available"] != true || undo["summary"] != "stop" {
		t.Fatalf("change facts missing: %+v", result)
	}
	changes, err := f.service.Changes(f.ctx, "u1", "", 0)
	if err != nil || len(changes) != 1 || changes[0].Source != "confirmed" || changes[0].Verified != "ok" || !changes[0].UndoAvailable {
		t.Fatalf("recorded change: %+v %v", changes, err)
	}
	record, _, err := f.service.UndoChangeByID(f.ctx, "u1", "admin", id)
	if err != nil || record.Status != ChangeUndone {
		t.Fatalf("undo: %+v %v", record, err)
	}
	if strings.Join(f.ran, ",") != "start@h1,stop@h1" {
		t.Fatalf("undo ran %v", f.ran)
	}
	if _, _, err := f.service.UndoChangeByID(f.ctx, "u1", "admin", id); !errors.Is(err, ErrChangeUndone) {
		t.Fatalf("second undo: %v", err)
	}
	if len(f.ran) != 2 {
		t.Fatalf("undo ran twice: %v", f.ran)
	}
}

func TestUndoBelongsToItsOwnerAndChecksAccessAgain(t *testing.T) {
	f := newChangeFixture(t)
	id := f.confirm(t, "svc", map[string]any{"hostId": "h1", "action": "start"})["changeId"].(string)

	// Another account cannot see or undo it, even knowing the id.
	if _, _, err := f.service.UndoChangeByID(f.ctx, "u2", "admin", id); !errors.Is(err, ErrChangeNotFound) {
		t.Fatalf("another user undid the change: %v", err)
	}
	if list, _ := f.service.Changes(f.ctx, "u2", "", 0); len(list) != 0 {
		t.Fatalf("another user lists the change: %+v", list)
	}
	// A read-only account changes nothing.
	if _, _, err := f.service.UndoChangeByID(f.ctx, "u1", "readonly", id); err == nil {
		t.Fatal("a read-only account undid a change")
	}
	// The host was switched to read-only, then off, for the AI.
	for _, level := range []string{HostAIReadOnly, HostAIOff} {
		if _, err := f.service.SetHostPolicies(f.ctx, map[string]string{"h1": level}); err != nil {
			t.Fatal(err)
		}
		if _, _, err := f.service.UndoChangeByID(f.ctx, "u1", "admin", id); err == nil {
			t.Fatalf("undo ran on a host whose AI access is %s", level)
		}
	}
	// The role lost the tool that undoes it.
	if _, err := f.service.SetHostPolicies(f.ctx, map[string]string{}); err != nil {
		t.Fatal(err)
	}
	if _, _, err := f.service.UndoChangeByID(f.ctx, "u1", "operator-without-svc", id); !errors.Is(err, errChangeToolMissing) {
		t.Fatalf("undo without the tool: %v", err)
	}
	if len(f.ran) != 1 {
		t.Fatalf("a refused undo ran: %v", f.ran)
	}
	// Still undoable once access is back.
	if record, _, err := f.service.UndoChangeByID(f.ctx, "u1", "admin", id); err != nil || record.Status != ChangeUndone {
		t.Fatalf("undo after access came back: %+v %v", record, err)
	}
}

func TestChangesThatCannotBeUndoneSayWhy(t *testing.T) {
	f := newChangeFixture(t)
	restart := f.confirm(t, "svc", map[string]any{"hostId": "h1", "action": "restart"})
	if undo := restart["undo"].(map[string]any); undo["available"] != false || undo["reason"] != "restart has no state to undo" {
		t.Fatalf("restart undo: %+v", restart)
	}
	wipe := f.confirm(t, "wipe", map[string]any{"hostId": "h1"})
	if wipe["verification"] != "nothing to read back" || wipe["undo"].(map[string]any)["reason"] != "deleted data cannot come back" {
		t.Fatalf("wipe facts: %+v", wipe)
	}
	if _, ok := wipe["verified"]; ok {
		t.Fatalf("a tool that cannot check claims a result: %+v", wipe)
	}
	if _, _, err := f.service.UndoChangeByID(f.ctx, "u1", "admin", wipe["changeId"].(string)); !errors.Is(err, ErrChangeNotUndoable) {
		t.Fatalf("undo of a permanent change: %v", err)
	}
}

func TestFailedCheckTellsTheModelNotToCoverItUp(t *testing.T) {
	f := newChangeFixture(t)
	f.verifyOK = false
	result := f.confirm(t, "svc", map[string]any{"hostId": "h1", "action": "start"})
	hint, _ := result["hint"].(string)
	if result["verified"] != false || !strings.Contains(hint, "撤销") {
		t.Fatalf("failed check: %+v", result)
	}
	changes, _ := f.service.Changes(f.ctx, "u1", "h1", 0)
	if len(changes) != 1 || changes[0].Verified != "failed" || changes[0].VerifyDetail != "state checked" {
		t.Fatalf("recorded check: %+v", changes)
	}
}

func TestRevertUndoesWithoutAnotherTool(t *testing.T) {
	f := newChangeFixture(t)
	id := f.confirm(t, "mapping", map[string]any{})["changeId"].(string)
	record, value, err := f.service.UndoChangeByID(f.ctx, "u1", "admin", id)
	if err != nil || f.reverted != 1 || record.Status != ChangeUndone || value.(map[string]any)["removed"] != "m1" {
		t.Fatalf("revert: %+v %v %v", record, value, err)
	}
}

// Auto mode records the change like a card would, and a change that a tool
// result asked for is still only an ordinary call (A6 with the injection
// rule): nothing in a result can undo or approve anything.
func TestAutoChangesAreRecordedAndResultsCannotUndo(t *testing.T) {
	f := newChangeFixture(t)
	value, err, plan := f.service.invokeLocal(f.ctx, ChatRequest{UserID: "u1", UserRole: "admin", HostID: "h1", Autonomy: "auto"}, f.tool("svc"), map[string]any{"hostId": "h1", "action": "start"})
	result, _ := value.(map[string]any)
	if err != nil || plan.Token != "" || result["autoApproved"] != true || result["changeId"] == nil {
		t.Fatalf("auto change: %+v %v %+v", value, err, plan)
	}
	changes, _ := f.service.Changes(f.ctx, "u1", "", 0)
	if len(changes) != 1 || changes[0].Source != "auto" {
		t.Fatalf("auto change record: %+v", changes)
	}
	// An L3 tool in auto mode still waits for a person and records nothing.
	if _, err, plan := f.service.invokeLocal(f.ctx, ChatRequest{UserID: "u1", UserRole: "admin", HostID: "h1", Autonomy: "auto"}, f.tool("wipe"), map[string]any{"hostId": "h1"}); err != nil || plan.Token == "" {
		t.Fatalf("auto L3: %v %+v", err, plan)
	}
	if changes, _ := f.service.Changes(f.ctx, "u1", "", 0); len(changes) != 1 {
		t.Fatalf("an unconfirmed L3 change was recorded: %+v", changes)
	}
	// A made-up change id does nothing.
	if _, _, err := f.service.UndoChangeByID(f.ctx, "u1", "admin", "forged"); !errors.Is(err, ErrChangeNotFound) {
		t.Fatalf("forged change id: %v", err)
	}
}

func TestPlanStepsAreRecordedOneByOne(t *testing.T) {
	f := newChangeFixture(t)
	value, err, change := f.service.runPlanStep(f.ctx, f.tool("svc"), false, LocalCall{UserID: "u1", Role: "admin", HostID: "h1", Arguments: map[string]any{"hostId": "h1", "action": "stop"}})
	if err != nil || value == nil || change["changeId"] == nil {
		t.Fatalf("plan step: %v %v %+v", value, err, change)
	}
	if _, _, change := f.service.runPlanStep(f.ctx, f.tool("svc"), true, LocalCall{UserID: "u1", Role: "admin", Arguments: map[string]any{"action": "start"}}); change != nil {
		t.Fatalf("a check step was recorded as a change: %+v", change)
	}
	changes, _ := f.service.Changes(f.ctx, "u1", "", 0)
	if len(changes) != 1 || changes[0].Source != "plan" {
		t.Fatalf("plan changes: %+v", changes)
	}
}

// The card says before anything runs whether the change can be undone.
func TestConfirmationCardSaysWhetherItCanBeUndone(t *testing.T) {
	f := newChangeFixture(t)
	card := func(name string, arguments map[string]any) map[string]any {
		_, err, plan := f.service.invokeLocal(f.ctx, ChatRequest{UserID: "u1", UserRole: "admin", HostID: "h1"}, f.tool(name), arguments)
		if err != nil || plan.Token == "" {
			t.Fatalf("%s card: %v %+v", name, err, plan)
		}
		return plan.Undo
	}
	if undo := card("svc", map[string]any{"hostId": "h1", "action": "start"}); undo["available"] != true {
		t.Fatalf("start: %+v", undo)
	}
	if undo := card("svc", map[string]any{"hostId": "h1", "action": "restart"}); undo["available"] != false || undo["reason"] != "restart has no state to undo" {
		t.Fatalf("restart: %+v", undo)
	}
	if undo := card("wipe", map[string]any{"hostId": "h1"}); undo["available"] != false || undo["reason"] != "deleted data cannot come back" {
		t.Fatalf("wipe: %+v", undo)
	}
	if len(f.ran) != 0 {
		t.Fatalf("a card ran its change: %v", f.ran)
	}
}

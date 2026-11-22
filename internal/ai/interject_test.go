package ai

import (
	"context"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"
)

func TestInterjectInbox(t *testing.T) {
	service := NewService(streamTestDB(t), Config{})
	release := make(chan struct{})
	run, err := service.StartRun(context.Background(), "u1", "run-1", "c1", nil, func(ctx context.Context, w io.Writer) error {
		<-release
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	input := ChatRequest{UserID: "u1"}
	ctx := WithRequestID(context.Background(), "run-1")
	if _, err := service.Interject("u2", "run-1", "hi", false, ""); !errors.Is(err, ErrRunNotFound) {
		t.Fatalf("another person's run: %v", err)
	}
	if _, err := service.Interject("u1", "run-1", "  ", false, ""); !errors.Is(err, ErrInterjectionEmpty) {
		t.Fatalf("empty: %v", err)
	}
	if _, err := service.Interject("u1", "run-1", "", false, PermissionPlan); !errors.Is(err, ErrInvalid) {
		t.Fatalf("plan mode switch: %v", err)
	}
	first, _ := service.Interject("u1", "run-1", "first", false, "")
	second, _ := service.Interject("u1", "run-1", "second", false, PermissionAcceptEdits)
	if waiting, urgent := service.interjectionWaiting(ctx, input); !waiting || urgent {
		t.Fatalf("waiting=%v urgent=%v", waiting, urgent)
	}
	if err := service.WithdrawInterjection("u1", "run-1", first.ID); err != nil {
		t.Fatal(err)
	}
	// A sub-agent or an unattended run has no inbox.
	if items, _ := service.takeInterjections(ctx, ChatRequest{Headless: true}); len(items) != 0 {
		t.Fatal("an unattended run read the inbox")
	}
	items, mode := service.takeInterjections(ctx, input)
	if len(items) != 1 || items[0].ID != second.ID || mode != PermissionAcceptEdits {
		t.Fatalf("taken: %+v %q", items, mode)
	}
	if err := service.WithdrawInterjection("u1", "run-1", second.ID); !errors.Is(err, ErrInterjectionRead) {
		t.Fatalf("withdraw after read: %v", err)
	}
	// An urgent one cuts off what the run waits on.
	scoped, done := service.interruptScope(ctx, input)
	if _, err := service.Interject("u1", "run-1", "stop that", true, ""); err != nil {
		t.Fatal(err)
	}
	select {
	case <-scoped.Done():
	case <-time.After(time.Second):
		t.Fatal("urgent interjection did not cut off")
	}
	if !done() {
		t.Fatal("not reported as cut off")
	}
	for index := 0; index < maxPendingInterjection; index++ {
		_, _ = service.Interject("u1", "run-1", "x", false, "")
	}
	if _, err := service.Interject("u1", "run-1", "one more", false, ""); !errors.Is(err, ErrInterjectionLimit) {
		t.Fatalf("limit: %v", err)
	}
	close(release)
	waitDone(t, run)
	if _, err := service.Interject("u1", "run-1", "late", false, ""); !errors.Is(err, ErrRunEnded) {
		t.Fatalf("finished run: %v", err)
	}
}

func TestApplyInterjectionMode(t *testing.T) {
	input := ChatRequest{PermissionMode: PermissionDefault}
	if !applyInterjectionMode(&input, PermissionAuto) || input.Autonomy != "auto" {
		t.Fatalf("to auto: %+v", input)
	}
	if !applyInterjectionMode(&input, PermissionAcceptEdits) || input.Autonomy != "" {
		t.Fatalf("to accept edits: %+v", input)
	}
	SetAutoModeDisabled(true)
	off := ChatRequest{PermissionMode: PermissionDefault}
	if applyInterjectionMode(&off, PermissionAuto) || off.PermissionMode != PermissionDefault {
		SetAutoModeDisabled(false)
		t.Fatal("auto mode turned on mid-run while switched off")
	}
	SetAutoModeDisabled(false)
	plan := ChatRequest{PermissionMode: PermissionPlan}
	if applyInterjectionMode(&plan, PermissionAuto) || plan.PermissionMode != PermissionPlan {
		t.Fatal("plan mode changed mid-run")
	}
}

// interjectRun runs a chat turn as a run and returns what the provider was
// asked each time.
func interjectRun(t *testing.T, respond func(call int, body string, w http.ResponseWriter, r *http.Request, service *Service)) ([]string, string) {
	t.Helper()
	var mu sync.Mutex
	bodies := []string{}
	var service *Service
	upstream := httptest.NewServer(http.HandlerFunc(func(writer http.ResponseWriter, request *http.Request) {
		data, _ := io.ReadAll(request.Body)
		mu.Lock()
		bodies = append(bodies, string(data))
		call := len(bodies)
		mu.Unlock()
		writer.Header().Set("Content-Type", "text/event-stream")
		respond(call, string(data), writer, request, service)
	}))
	defer upstream.Close()
	service = cutOffTestService(t, upstream.URL, func() {})
	var output strings.Builder
	var outputMu sync.Mutex
	run, err := service.StartRun(context.Background(), "user-1", "run-ij", "", nil, func(ctx context.Context, w io.Writer) error {
		return service.Stream(ctx, "user-1", ChatRequest{ProviderID: "test", Model: "test-model", HostID: "host-1", UserRole: "member", Messages: []ChatMessage{{Role: "user", Content: "检查主机"}}}, writerFunc(func(p []byte) (int, error) {
			outputMu.Lock()
			defer outputMu.Unlock()
			output.Write(p)
			return w.Write(p)
		}))
	})
	if err != nil {
		t.Fatal(err)
	}
	waitDone(t, run)
	mu.Lock()
	defer mu.Unlock()
	outputMu.Lock()
	defer outputMu.Unlock()
	return append([]string{}, bodies...), output.String()
}

type writerFunc func([]byte) (int, error)

func (f writerFunc) Write(p []byte) (int, error) { return f(p) }

func TestInterjectionIsReadAtTheNextRound(t *testing.T) {
	bodies, output := interjectRun(t, func(call int, body string, w http.ResponseWriter, r *http.Request, service *Service) {
		if call == 1 {
			if _, err := service.Interject("user-1", "run-ij", "也看看磁盘", false, ""); err != nil {
				t.Error(err)
			}
			_, _ = w.Write([]byte(hostToolStream("tool_calls", `"{\"hostId\":\"host-1\"}"`)))
			return
		}
		_, _ = w.Write([]byte(answerStream("好的")))
	})
	if len(bodies) != 2 || !strings.Contains(bodies[1], "也看看磁盘") || !strings.Contains(bodies[1], "用户在你工作时插话") {
		t.Fatalf("second request: %d %q", len(bodies), bodies[len(bodies)-1])
	}
	if !strings.Contains(output, InterjectionTool) {
		t.Fatal("the transcript was not told the interjection was read")
	}
}

func TestInterjectionKeepsAFinishedAnswerGoing(t *testing.T) {
	bodies, _ := interjectRun(t, func(call int, body string, w http.ResponseWriter, r *http.Request, service *Service) {
		if call == 1 {
			_, _ = service.Interject("user-1", "run-ij", "再检查一下内存", false, "")
			_, _ = w.Write([]byte(answerStream("主机正常")))
			return
		}
		_, _ = w.Write([]byte(answerStream("内存也正常")))
	})
	if len(bodies) != 2 || !strings.Contains(bodies[1], "主机正常") || !strings.Contains(bodies[1], "再检查一下内存") {
		t.Fatalf("not continued: %d", len(bodies))
	}
}

func TestUrgentInterjectionCutsOffTheAnswer(t *testing.T) {
	bodies, _ := interjectRun(t, func(call int, body string, w http.ResponseWriter, r *http.Request, service *Service) {
		if call == 1 {
			_, _ = w.Write([]byte("data: {\"choices\":[{\"index\":0,\"delta\":{\"content\":\"我先查看日志\"}}]}\n\n"))
			if flusher, ok := w.(http.Flusher); ok {
				flusher.Flush()
			}
			time.Sleep(100 * time.Millisecond)
			_, _ = service.Interject("user-1", "run-ij", "别查日志了", true, "")
			select {
			case <-r.Context().Done():
			case <-time.After(5 * time.Second):
				t.Error("the answer was not cut off")
			}
			return
		}
		_, _ = w.Write([]byte(answerStream("好，不查日志")))
	})
	// The cut-off answer was still held back (never shown), so only the
	// interjection follows the question.
	if len(bodies) != 2 || !strings.Contains(bodies[1], "别查日志了") {
		t.Fatalf("after cut off: %d", len(bodies))
	}
}

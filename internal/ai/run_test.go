package ai

import (
	"bytes"
	"context"
	"database/sql"
	"errors"
	"io"
	"strings"
	"testing"
	"time"
)

func startTestRun(t *testing.T, s *Service, id, conversation string, work func(context.Context, io.Writer) error) *Run {
	t.Helper()
	run, err := s.StartRun(context.Background(), "u1", id, conversation, func(err error) []byte { return []byte("data: {\"type\":\"error\"}\n\n") }, work)
	if err != nil {
		t.Fatal(err)
	}
	return run
}

func TestRunOutlivesItsViewerAndResumesFromLastEvent(t *testing.T) {
	s := &Service{}
	release := make(chan struct{})
	run := startTestRun(t, s, "r1", "c1", func(ctx context.Context, w io.Writer) error {
		_ = writeEvent(w, streamEvent{Type: "delta", Content: "one"})
		<-release
		_ = writeEvent(w, streamEvent{Type: "delta", Content: "two"})
		return nil
	})
	viewer, leave := context.WithCancel(context.Background())
	var first bytes.Buffer
	left := make(chan error, 1)
	go func() { left <- run.Pump(viewer, &first, 0) }()
	deadline := time.Now().Add(2 * time.Second)
	for run.View().Events == 0 && time.Now().Before(deadline) {
		time.Sleep(5 * time.Millisecond)
	}
	time.Sleep(20 * time.Millisecond)
	leave()
	if err := <-left; !errors.Is(err, context.Canceled) {
		t.Fatalf("viewer leaving: %v", err)
	}
	if run.View().Done {
		t.Fatal("the run stopped when its viewer left")
	}
	close(release)
	var second bytes.Buffer
	if err := run.Pump(context.Background(), &second, 1); err != nil {
		t.Fatal(err)
	}
	if strings.Contains(second.String(), `"one"`) || !strings.Contains(second.String(), `"two"`) || !strings.Contains(second.String(), "id: 2\n") {
		t.Fatalf("resume should start after event 1: %q", second.String())
	}
}

func TestRunRetrySameIDAttachesAndConversationIsExclusive(t *testing.T) {
	s := &Service{}
	release := make(chan struct{})
	defer close(release)
	calls := 0
	work := func(ctx context.Context, w io.Writer) error { calls++; <-release; return nil }
	first := startTestRun(t, s, "r1", "c1", work)
	again, err := s.StartRun(context.Background(), "u1", "r1", "c1", nil, work)
	if err != nil || again != first {
		t.Fatalf("retry should attach: %v", err)
	}
	if _, err := s.StartRun(context.Background(), "u1", "r2", "c1", nil, work); !errors.Is(err, ErrRunBusy) {
		t.Fatalf("second run on a conversation: %v", err)
	}
	if _, err := s.StartRun(context.Background(), "someone-else", "r1", "c1", nil, work); !errors.Is(err, ErrRunNotFound) {
		t.Fatalf("another user's run: %v", err)
	}
	if _, err := s.FindRun("someone-else", "r1"); !errors.Is(err, ErrRunNotFound) {
		t.Fatalf("find another user's run: %v", err)
	}
	if views := s.ActiveRuns("u1", "c1"); len(views) != 1 || views[0].ID != "r1" {
		t.Fatalf("active runs: %+v", views)
	}
}

func TestRunCancelStopsWorkWithoutReportingFailure(t *testing.T) {
	s := &Service{}
	run := startTestRun(t, s, "r1", "", func(ctx context.Context, w io.Writer) error {
		<-ctx.Done()
		return ctx.Err()
	})
	if err := s.CancelRun("other", "r1"); !errors.Is(err, ErrRunNotFound) {
		t.Fatalf("cancel by another user: %v", err)
	}
	if err := s.CancelRun("u1", "r1"); err != nil {
		t.Fatal(err)
	}
	var out bytes.Buffer
	if err := run.Pump(context.Background(), &out, 0); err != nil {
		t.Fatal(err)
	}
	if strings.Contains(out.String(), `"type":"error"`) || !strings.Contains(out.String(), "[DONE]") {
		t.Fatalf("a stop is not a failure and still ends the stream: %q", out.String())
	}
}

func TestRunStoresEventsWithoutTransportPadding(t *testing.T) {
	run := &Run{changed: make(chan struct{})}
	_ = writeEvent(run, streamEvent{Type: "delta", Content: "x"})
	_, _ = io.WriteString(run, ": v8-ping\n\n")
	if len(run.entries) != 1 || strings.Contains(string(run.entries[0].data), "v8-flush") {
		t.Fatalf("frames: %v", run.entries)
	}
}

func TestPumpEndsAtOnceWhenTheLastEventsAndTheEndArriveTogether(t *testing.T) {
	s := &Service{}
	run := startTestRun(t, s, "r-end", "", func(_ context.Context, output io.Writer) error {
		_, err := output.Write([]byte("data: {\"type\":\"done\"}\n\n"))
		return err
	})
	for !run.View().Done {
		time.Sleep(time.Millisecond)
	}
	var out bytes.Buffer
	finished := make(chan error, 1)
	go func() { finished <- run.Pump(context.Background(), &out, 0) }()
	select {
	case err := <-finished:
		if err != nil {
			t.Fatal(err)
		}
	case <-time.After(2 * time.Second):
		t.Fatal("the viewer waited for the next keepalive to learn the run had ended")
	}
	if !strings.HasSuffix(out.String(), "data: [DONE]\n\n") {
		t.Fatalf("output: %q", out.String())
	}
}

func TestTurnThatOnlyProposedACardIsNotAFailure(t *testing.T) {
	db, err := sql.Open("sqlite", ":memory:")
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	service := NewService(db, Config{ProviderID: "test", BaseURL: "http://127.0.0.1:1", Model: "m", APIKey: "key", AllowHTTP: true, AllowPrivate: true})
	input := ChatRequest{ConversationID: "c1", RequestID: "r1"}
	if err := service.persistAssistant(context.Background(), "u1", input, "m", "test", "  ", time.Now()); err != nil {
		t.Fatal(err)
	}
}

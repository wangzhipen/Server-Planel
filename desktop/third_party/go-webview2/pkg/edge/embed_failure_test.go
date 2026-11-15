//go:build windows

package edge

import (
	"errors"
	"testing"
	"time"
)

// Moving a page into its own window left the client frozen: creating the
// view failed, Embed waited for it forever on the UI thread, and a failed
// controller would have been used while nil (found in acceptance, r390).
func TestEmbedStopsWaitingWhenCreationFailsOrTimesOut(t *testing.T) {
	now := time.Now()
	var inited, failed uintptr
	if !embedWaiting(&inited, &failed, now.Add(time.Second), now) {
		t.Fatal("should wait while the view is being created")
	}
	if embedWaiting(&inited, &failed, now, now.Add(time.Millisecond)) {
		t.Fatal("kept waiting past the deadline")
	}
	failed = 1
	if embedWaiting(&inited, &failed, now.Add(time.Hour), now) {
		t.Fatal("kept waiting after creation failed")
	}
}

func TestFailedCreationIsReportedOnceAndNeverUsesANilView(t *testing.T) {
	var reports []error
	e := &Chromium{}
	e.SetErrorCallback(func(err error) { reports = append(reports, err) })

	// The environment could not be created.
	e.EnvironmentCompleted(0x80070005, nil)
	if e.failed == 0 || len(reports) != 1 {
		t.Fatalf("failed=%d reports=%v", e.failed, reports)
	}
	// A controller answer after that (or after a timeout) is ignored.
	if got := e.CreateCoreWebView2ControllerCompleted(0, nil); got != 0 || e.controller != nil {
		t.Fatalf("late controller used: %v", e.controller)
	}
	// A failed controller is reported, not dereferenced.
	f := &Chromium{}
	f.SetErrorCallback(func(err error) { reports = append(reports, err) })
	f.CreateCoreWebView2ControllerCompleted(0x80004005, nil)
	f.reportFailure(errors.New("timeout"))
	if f.failed == 0 || len(reports) != 2 {
		t.Fatalf("failed=%d reports=%v", f.failed, reports)
	}
}

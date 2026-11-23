//go:build linux

package softwarebroker

import (
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/dapenginfo/server-panel-v4/internal/agent/protocol"
)

type fakeExecutor struct {
	calls   int
	execute func(context.Context) protocol.SoftwareResponse
}

func (f *fakeExecutor) Validate(r protocol.SoftwareRequest) error {
	if r.Software != "supervisor" || r.Version != "system" || r.Operation != "preflight" {
		return errors.New("invalid")
	}
	return nil
}
func (f *fakeExecutor) Execute(ctx context.Context, r protocol.SoftwareRequest) protocol.SoftwareResponse {
	f.calls++
	if f.execute != nil {
		return f.execute(ctx)
	}
	return protocol.SoftwareResponse{Success: true}
}

func TestPrivilegeBoundaryRejectsUnknownPeerAndUnstructuredCommands(t *testing.T) {
	for _, test := range []struct {
		name, body string
		uid        uint32
		status     int
	}{
		{"wrong account", `{"operation":"preflight","softwareId":"supervisor","version":"system"}`, 1002, 403},
		{"root is not the Agent", `{"operation":"preflight","softwareId":"supervisor","version":"system"}`, 0, 403},
		{"shell input", `{"operation":"preflight","softwareId":"supervisor; id","version":"system"}`, 1001, 400},
		{"extra field", `{"operation":"preflight","softwareId":"supervisor","version":"system","command":"id"}`, 1001, 400},
		{"extra document", `{"operation":"preflight","softwareId":"supervisor","version":"system"}{}`, 1001, 400},
	} {
		t.Run(test.name, func(t *testing.T) {
			f := &fakeExecutor{}
			h := &handler{uid: 1001, executor: f, busy: make(chan struct{}, 1)}
			r := httptest.NewRequest(http.MethodPost, "/v1/software", strings.NewReader(test.body))
			r = r.WithContext(context.WithValue(r.Context(), peerKey{}, test.uid))
			w := httptest.NewRecorder()
			h.ServeHTTP(w, r)
			if w.Code != test.status || f.calls != 0 {
				t.Fatalf("status=%d calls=%d", w.Code, f.calls)
			}
		})
	}
}

func TestPreflightUsesExecutorAndPreservesFailure(t *testing.T) {
	f := &fakeExecutor{execute: func(context.Context) protocol.SoftwareResponse {
		return protocol.SoftwareResponse{Error: "package manager unavailable"}
	}}
	h := &handler{uid: 1001, executor: f, busy: make(chan struct{}, 1)}
	r := httptest.NewRequest(http.MethodPost, "/v1/software", strings.NewReader(`{"operation":"preflight","softwareId":"supervisor","version":"system"}`))
	r = r.WithContext(context.WithValue(r.Context(), peerKey{}, uint32(1001)))
	w := httptest.NewRecorder()
	h.ServeHTTP(w, r)
	if f.calls != 1 || !strings.Contains(w.Body.String(), `"success":false`) || !strings.Contains(w.Body.String(), "package manager unavailable") {
		t.Fatalf("calls=%d body=%s", f.calls, w.Body)
	}
}

func TestSoftwareChannelRejectsSameUIDTerminalChild(t *testing.T) {
	for _, pid := range []int32{2001, 2002} {
		f := &fakeExecutor{}
		h := &handler{uid: 1001, executor: f, busy: make(chan struct{}, 1), agentProcess: func(_ context.Context, got int32) bool { return got == 2001 }}
		r := httptest.NewRequest(http.MethodPost, "/v1/software", strings.NewReader(`{"operation":"preflight","softwareId":"supervisor","version":"system"}`))
		r = r.WithContext(context.WithValue(context.WithValue(r.Context(), peerKey{}, uint32(1001)), peerPIDKey{}, pid))
		w := httptest.NewRecorder()
		h.ServeHTTP(w, r)
		if pid == 2001 && (w.Code != 200 || f.calls != 1) {
			t.Fatal("service process could not use helper")
		}
		if pid == 2002 && (w.Code != 403 || f.calls != 0) {
			t.Fatal("terminal child could invoke helper")
		}
	}
}

func TestConcurrentPackageOperationIsRejectedWithoutExecuting(t *testing.T) {
	f := &fakeExecutor{}
	h := &handler{uid: 1001, executor: f, busy: make(chan struct{}, 1)}
	h.busy <- struct{}{}
	r := httptest.NewRequest(http.MethodPost, "/v1/software", strings.NewReader(`{"operation":"preflight","softwareId":"supervisor","version":"system"}`))
	r = r.WithContext(context.WithValue(r.Context(), peerKey{}, uint32(1001)))
	w := httptest.NewRecorder()
	h.ServeHTTP(w, r)
	if f.calls != 0 || !strings.Contains(w.Body.String(), "busy") {
		t.Fatalf("calls=%d body=%s", f.calls, w.Body)
	}
}

func TestCancellationReachesPrivilegedExecutor(t *testing.T) {
	f := &fakeExecutor{execute: func(ctx context.Context) protocol.SoftwareResponse {
		if ctx.Err() != context.Canceled {
			t.Fatalf("cancel was lost: %v", ctx.Err())
		}
		return protocol.SoftwareResponse{Error: "cancelled"}
	}}
	h := &handler{uid: 1001, executor: f, busy: make(chan struct{}, 1)}
	ctx, cancel := context.WithCancel(context.WithValue(context.Background(), peerKey{}, uint32(1001)))
	cancel()
	r := httptest.NewRequest(http.MethodPost, "/v1/software", strings.NewReader(`{"operation":"preflight","softwareId":"supervisor","version":"system"}`)).WithContext(ctx)
	w := httptest.NewRecorder()
	h.ServeHTTP(w, r)
	if !strings.Contains(w.Body.String(), `"success":false`) {
		t.Fatal(w.Body.String())
	}
}

type fakeFileExecutor struct {
	fakeExecutor
	lastRoots []string
}

func (f *fakeFileExecutor) HandleFile(roots []string, frame protocol.TunnelFrame, send func(protocol.TunnelFrame) error) {
	f.lastRoots = append([]string(nil), roots...)
	_ = send(protocol.TunnelFrame{Type: "data", SessionID: frame.SessionID})
}

func TestBrokerEnforcesFileRootAllowlistAndDisableRootExec(t *testing.T) {
	f := &fakeFileExecutor{}
	h := &handler{
		uid:             1001,
		executor:        f,
		busy:            make(chan struct{}, 1),
		execSlots:       make(chan struct{}, 1),
		allowedRoots:    []string{"/opt/server-panel/apps", "/var/www"},
		disableRootExec: true,
	}
	// Disabled /v1/exec must return 403 Forbidden.
	execReq := httptest.NewRequest(http.MethodPost, "/v1/exec", strings.NewReader(`{"area":"exec","action":"root","command":"id","confirm":true}`))
	execReq = execReq.WithContext(context.WithValue(execReq.Context(), peerKey{}, uint32(1001)))
	execW := httptest.NewRecorder()
	h.ServeHTTP(execW, execReq)
	if execW.Code != http.StatusForbidden {
		t.Fatalf("expected 403 when root exec disabled, got %d", execW.Code)
	}

	// /v1/file outside broker allowlist must return 403 Forbidden.
	badFileReq := httptest.NewRequest(http.MethodPost, "/v1/file", strings.NewReader(`{"roots":["/etc"],"frame":{"type":"file","sessionId":"s1"}}`))
	badFileReq = badFileReq.WithContext(context.WithValue(badFileReq.Context(), peerKey{}, uint32(1001)))
	badFileW := httptest.NewRecorder()
	h.ServeHTTP(badFileW, badFileReq)
	if badFileW.Code != http.StatusForbidden || len(f.lastRoots) != 0 {
		t.Fatalf("expected 403 for root outside allowlist, got status=%d roots=%v", badFileW.Code, f.lastRoots)
	}

	// /v1/file with traversal segment must return 400 Bad Request.
	travReq := httptest.NewRequest(http.MethodPost, "/v1/file", strings.NewReader(`{"roots":["/var/www/../../etc"],"frame":{"type":"file","sessionId":"s1"}}`))
	travReq = travReq.WithContext(context.WithValue(travReq.Context(), peerKey{}, uint32(1001)))
	travW := httptest.NewRecorder()
	h.ServeHTTP(travW, travReq)
	if travW.Code != http.StatusBadRequest {
		t.Fatalf("expected 400 for traversal root, got %d", travW.Code)
	}

	// /v1/file within broker allowlist must succeed.
	okFileReq := httptest.NewRequest(http.MethodPost, "/v1/file", strings.NewReader(`{"roots":["/var/www/site1"],"frame":{"type":"file","sessionId":"s1"}}`))
	okFileReq = okFileReq.WithContext(context.WithValue(okFileReq.Context(), peerKey{}, uint32(1001)))
	okFileW := httptest.NewRecorder()
	h.ServeHTTP(okFileW, okFileReq)
	if okFileW.Code != http.StatusOK || len(f.lastRoots) != 1 || f.lastRoots[0] != "/var/www/site1" {
		t.Fatalf("expected 200 for allowed root, got status=%d roots=%v", okFileW.Code, f.lastRoots)
	}
}

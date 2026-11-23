//go:build linux

package softwarebroker

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"log"
	"net"
	"net/http"
	"os"
	"syscall"
	"time"

	"github.com/dapenginfo/server-panel-v4/internal/agent/protocol"
	"github.com/dapenginfo/server-panel-v4/internal/agentpeer"
)

// DefaultMaxConcurrentExec caps simultaneous /v1/exec root child processes so a
// compromised Agent cannot fork-flood the host.
const DefaultMaxConcurrentExec = 8

// Config controls broker-side privilege boundaries enforced independently of
// what the Agent requests.
type Config struct {
	// AllowedFileRoots, when non-empty, restricts /v1/file so every root
	// requested by the Agent must reside within one of these broker-owned roots.
	AllowedFileRoots []string
	// DisableRootExec disables /v1/exec (returns 403 Forbidden).
	DisableRootExec bool
	// MaxConcurrentExec limits concurrent /v1/exec calls (defaults to DefaultMaxConcurrentExec).
	MaxConcurrentExec int
}

type Executor interface {
	Validate(protocol.SoftwareRequest) error
	Execute(context.Context, protocol.SoftwareRequest) protocol.SoftwareResponse
}

// OperationExecutor is the optional host-operation half of the broker: it
// runs closed-vocabulary operations (service control, firewall, cron, ...)
// for a non-root Agent whose own unit forbids privilege escalation.
type OperationExecutor interface {
	ValidateOperation(protocol.OperationRequest) error
	ExecuteOperation(context.Context, protocol.OperationRequest) protocol.OperationResponse
}

type peerKey struct{}
type peerPIDKey struct{}
type handler struct {
	uid             uint32
	executor        Executor
	busy            chan struct{}
	execSlots       chan struct{}
	allowedRoots    []string
	disableRootExec bool
	agentProcess    func(context.Context, int32) bool
}

func (h *handler) audit(r *http.Request, endpoint, action string, allowed bool, detail string) {
	uid, _ := r.Context().Value(peerKey{}).(uint32)
	pid, _ := r.Context().Value(peerPIDKey{}).(int32)
	log.Printf("softwarebroker audit endpoint=%s action=%s peer_uid=%d peer_pid=%d allowed=%t detail=%q", endpoint, action, uid, pid, allowed, detail)
}

func (h *handler) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	uid, ok := r.Context().Value(peerKey{}).(uint32)
	if !ok || uid != h.uid {
		http.Error(w, "forbidden", http.StatusForbidden)
		return
	}
	if h.agentProcess != nil {
		pid, ok := r.Context().Value(peerPIDKey{}).(int32)
		if !ok || !h.agentProcess(r.Context(), pid) {
			http.Error(w, "forbidden", http.StatusForbidden)
			return
		}
	}
	if r.Method == http.MethodPost && r.URL.Path == "/v1/operation" {
		h.serveOperation(w, r)
		return
	}
	if r.Method == http.MethodPost && r.URL.Path == "/v1/exec" {
		h.serveExec(w, r)
		return
	}
	if r.Method == http.MethodPost && r.URL.Path == "/v1/file" {
		h.serveFile(w, r)
		return
	}
	if r.Method == http.MethodPost && r.URL.Path == "/v1/terminal" {
		h.serveTerminal(w, r)
		return
	}
	if r.Method != http.MethodPost || r.URL.Path != "/v1/software" {
		http.NotFound(w, r)
		return
	}
	decoder := json.NewDecoder(http.MaxBytesReader(w, r.Body, 4096))
	decoder.DisallowUnknownFields()
	var request protocol.SoftwareRequest
	if decoder.Decode(&request) != nil || decoder.Decode(&struct{}{}) != io.EOF || h.executor.Validate(request) != nil {
		http.Error(w, "software request is not allowed", http.StatusBadRequest)
		return
	}
	result := protocol.SoftwareResponse{Operation: request.Operation, Software: request.Software}
	select {
	case h.busy <- struct{}{}:
		defer func() { <-h.busy }()
	default:
		result.Error = "restricted software helper is busy"
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(result)
		return
	}
	timeout := OperationTimeout
	if request.Operation == "preflight" {
		timeout = 15 * time.Second
	}
	ctx, cancel := context.WithTimeout(r.Context(), timeout)
	defer cancel()
	result = h.executor.Execute(ctx, request)
	result.Operation, result.Software = request.Operation, request.Software
	if len(result.Output) > MaxOutputBytes {
		result.Output = result.Output[:MaxOutputBytes]
		result.Success = false
		result.Error = "software helper output exceeded its limit"
	}
	w.Header().Set("Content-Type", "application/json")
	_ = json.NewEncoder(w).Encode(result)
}

func ListenAndServe(ctx context.Context, agentUID uint32, executor Executor) error {
	return ListenAndServeWithConfig(ctx, agentUID, executor, Config{})
}

func ListenAndServeWithConfig(ctx context.Context, agentUID uint32, executor Executor, cfg Config) error {
	if agentUID == 0 || executor == nil {
		return errors.New("software helper requires a dedicated non-root Agent account")
	}
	var allowedRoots []string
	if len(cfg.AllowedFileRoots) > 0 {
		normalized, ok := normalizeRelayRoots(cfg.AllowedFileRoots)
		if !ok {
			return errors.New("software helper allowed file roots are invalid")
		}
		allowedRoots = normalized
	}
	maxExec := cfg.MaxConcurrentExec
	if maxExec <= 0 {
		maxExec = DefaultMaxConcurrentExec
	}
	if info, err := os.Lstat(SocketPath); err == nil {
		if info.Mode()&os.ModeSocket == 0 {
			return errors.New("software helper socket path is not a socket")
		}
		if probe, dialErr := net.DialTimeout("unix", SocketPath, time.Second); dialErr == nil {
			_ = probe.Close()
			return errors.New("software helper socket is already active")
		}
		if removeErr := os.Remove(SocketPath); removeErr != nil {
			return removeErr
		}
	} else if !errors.Is(err, os.ErrNotExist) {
		return err
	}
	listener, err := net.Listen("unix", SocketPath)
	if err != nil {
		return err
	}
	defer listener.Close()
	if err := os.Chmod(SocketPath, 0660); err != nil {
		return err
	}
	server := &http.Server{
		Handler: &handler{
			uid:             agentUID,
			executor:        executor,
			busy:            make(chan struct{}, 1),
			execSlots:       make(chan struct{}, maxExec),
			allowedRoots:    allowedRoots,
			disableRootExec: cfg.DisableRootExec,
			agentProcess:    agentpeer.Authorized,
		},
		ReadHeaderTimeout: 2 * time.Second, ReadTimeout: 5 * time.Second,
		WriteTimeout: OperationTimeout + 10*time.Second, IdleTimeout: time.Second, MaxHeaderBytes: 8192,
		BaseContext: func(net.Listener) context.Context { return ctx },
		ConnContext: peerContext,
	}
	go func() {
		<-ctx.Done()
		_ = server.Close()
	}()
	err = server.Serve(listener)
	if errors.Is(err, http.ErrServerClosed) {
		return nil
	}
	return err
}

// peerContext records the connecting process's kernel-verified UID and PID.
func peerContext(ctx context.Context, conn net.Conn) context.Context {
	uid := ^uint32(0)
	var pid int32
	if unix, ok := conn.(*net.UnixConn); ok {
		if raw, err := unix.SyscallConn(); err == nil {
			_ = raw.Control(func(fd uintptr) {
				if cred, err := syscall.GetsockoptUcred(int(fd), syscall.SOL_SOCKET, syscall.SO_PEERCRED); err == nil {
					uid = cred.Uid
					pid = cred.Pid
				}
			})
		}
	}
	return context.WithValue(context.WithValue(ctx, peerPIDKey{}, pid), peerKey{}, uid)
}

func (h *handler) serveOperation(w http.ResponseWriter, r *http.Request) {
	executor, ok := h.executor.(OperationExecutor)
	if !ok {
		http.NotFound(w, r)
		return
	}
	decoder := json.NewDecoder(http.MaxBytesReader(w, r.Body, 16<<10))
	decoder.DisallowUnknownFields()
	var request protocol.OperationRequest
	if decoder.Decode(&request) != nil || decoder.Decode(&struct{}{}) != io.EOF || executor.ValidateOperation(request) != nil {
		http.Error(w, "operation request is not allowed", http.StatusBadRequest)
		return
	}
	ctx, cancel := context.WithTimeout(r.Context(), OperationRequestTimeout)
	defer cancel()
	result := executor.ExecuteOperation(ctx, request)
	result.Area, result.Action = request.Area, request.Action
	if len(result.Output) > MaxOutputBytes {
		result.Output = result.Output[:MaxOutputBytes]
	}
	w.Header().Set("Content-Type", "application/json")
	_ = json.NewEncoder(w).Encode(result)
}

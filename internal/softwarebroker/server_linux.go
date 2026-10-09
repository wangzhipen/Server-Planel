//go:build linux

package softwarebroker

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"net"
	"net/http"
	"os"
	"syscall"
	"time"

	"github.com/dapenginfo/server-panel-v4/internal/agent/protocol"
	"github.com/dapenginfo/server-panel-v4/internal/agentpeer"
)

type Executor interface {
	Validate(protocol.SoftwareRequest) error
	Execute(context.Context, protocol.SoftwareRequest) protocol.SoftwareResponse
}

type peerKey struct{}
type peerPIDKey struct{}
type handler struct {
	uid          uint32
	executor     Executor
	busy         chan struct{}
	agentProcess func(context.Context, int32) bool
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
	if agentUID == 0 || executor == nil {
		return errors.New("software helper requires a dedicated non-root Agent account")
	}
	// systemd owns the runtime directory. Refuse unexpected entries rather than
	// removing files or unbinding another live service.
	if _, err := os.Lstat(SocketPath); !errors.Is(err, os.ErrNotExist) {
		return errors.New("software helper socket already exists")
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
		Handler:           &handler{uid: agentUID, executor: executor, busy: make(chan struct{}, 1), agentProcess: agentpeer.Authorized},
		ReadHeaderTimeout: 2 * time.Second, ReadTimeout: 5 * time.Second,
		WriteTimeout: OperationTimeout + 10*time.Second, IdleTimeout: time.Second, MaxHeaderBytes: 8192,
		BaseContext: func(net.Listener) context.Context { return ctx },
		ConnContext: func(ctx context.Context, conn net.Conn) context.Context {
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
		},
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

//go:build linux

package vmlab

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"syscall"
	"time"
)

type peerUIDKey struct{}

type ExecutorBackend interface {
	Probe(context.Context) (ExecutorHostFacts, error)
	ImportImage(context.Context, string) error
	EnsureNetwork(context.Context, NetworkSpec) error
	Provision(context.Context, ProvisionSpec) (ExecutorResponse, error)
	Inspect(context.Context, string) (ExecutorResponse, error)
	Start(context.Context, string) (ExecutorResponse, error)
	Stop(context.Context, string) (ExecutorResponse, error)
	Retain(context.Context, string, NetworkSpec) (ExecutorResponse, error)
	Purge(context.Context, string, NetworkSpec) (ExecutorResponse, error)
	ReleaseDHCPReservation(context.Context, string, NetworkSpec) (ExecutorResponse, error)
	SealSeed(context.Context, string) error
	OpenConsole(context.Context, string) (io.ReadWriteCloser, error)
	SetEgress(context.Context, string, NetworkSpec, EgressSpec) (ExecutorResponse, error)
}

type extendedExecutorBackend interface {
	ForceStop(context.Context, string) (ExecutorResponse, error)
	SetAutostart(context.Context, string, bool) (ExecutorResponse, error)
	ListSnapshots(context.Context, string) (ExecutorResponse, error)
	CreateSnapshot(context.Context, string, string, string) (ExecutorResponse, error)
	RevertSnapshot(context.Context, string, string) (ExecutorResponse, error)
	DeleteSnapshot(context.Context, string, string) (ExecutorResponse, error)
	DomainStats(context.Context, string) (ExecutorResponse, error)
	Resize(context.Context, string, ResizeSpec) (ExecutorResponse, error)
	ListBackups(context.Context, string) (ExecutorResponse, error)
	CreateBackup(context.Context, string, string) (ExecutorResponse, error)
	DeleteBackup(context.Context, string, string) (ExecutorResponse, error)
	ChangeMedia(context.Context, string, MediaSpec) (ExecutorResponse, error)
	VNCDisplay(context.Context, string) (ExecutorResponse, error)
}

func ListenExecutor(ctx context.Context, socket string, panelUID uint32, backend ExecutorBackend) error {
	if backend == nil || socket == "" || !filepath.IsAbs(socket) || filepath.Clean(socket) != socket {
		return ErrInvalidInput
	}
	if err := prepareExecutorSocket(socket); err != nil {
		return err
	}
	listener, err := net.Listen("unix", socket)
	if err != nil {
		return fmt.Errorf("listen for VM executor: %w", err)
	}
	socketInfo, err := os.Lstat(socket)
	if err != nil || socketInfo.Mode()&os.ModeSocket == 0 {
		_ = listener.Close()
		return errors.New("VM executor did not create its expected Unix socket")
	}
	defer func() {
		_ = listener.Close()
		removeExecutorSocketIfOwned(socket, socketInfo)
	}()
	if err := os.Chmod(socket, 0660); err != nil {
		return err
	}
	server := &http.Server{
		Handler:           executorHandler{panelUID: panelUID, backend: backend},
		ReadHeaderTimeout: 2 * time.Second,
		ReadTimeout:       5 * time.Second,
		WriteTimeout:      2 * time.Minute,
		IdleTimeout:       5 * time.Second,
		MaxHeaderBytes:    8 << 10,
		ConnContext: func(parent context.Context, conn net.Conn) context.Context {
			unixConn, ok := conn.(*net.UnixConn)
			if !ok {
				return context.WithValue(parent, peerUIDKey{}, ^uint32(0))
			}
			raw, err := unixConn.SyscallConn()
			if err != nil {
				return context.WithValue(parent, peerUIDKey{}, ^uint32(0))
			}
			uid := ^uint32(0)
			_ = raw.Control(func(fd uintptr) {
				credentials, err := syscall.GetsockoptUcred(int(fd), syscall.SOL_SOCKET, syscall.SO_PEERCRED)
				if err == nil && credentials != nil {
					uid = credentials.Uid
				}
			})
			return context.WithValue(parent, peerUIDKey{}, uid)
		},
	}
	go func() {
		<-ctx.Done()
		shutdown, cancel := context.WithTimeout(context.Background(), 3*time.Second)
		defer cancel()
		_ = server.Shutdown(shutdown)
	}()
	err = server.Serve(listener)
	if errors.Is(err, http.ErrServerClosed) {
		return nil
	}
	return err
}

// prepareExecutorSocket recovers only the executor's own stale Unix socket.
// An accepting socket, a non-socket path, an unowned socket, or a path changed
// during the liveness check fails closed. The runtime directory is managed by
// systemd; no caller-provided data or VM files are removed here.
func prepareExecutorSocket(path string) error {
	info, err := os.Lstat(path)
	if errors.Is(err, os.ErrNotExist) {
		return nil
	}
	if err != nil {
		return err
	}
	if info.Mode()&os.ModeSocket == 0 {
		return errors.New("VM executor socket path is occupied by a non-socket file")
	}
	stat, ok := info.Sys().(*syscall.Stat_t)
	if !ok || stat.Uid != uint32(os.Geteuid()) {
		return errors.New("VM executor socket path is owned by another identity")
	}
	connection, dialErr := net.DialTimeout("unix", path, 250*time.Millisecond)
	if dialErr == nil {
		_ = connection.Close()
		return errors.New("VM executor socket is already accepting connections")
	}
	if !errors.Is(dialErr, syscall.ECONNREFUSED) && !errors.Is(dialErr, syscall.ENOENT) {
		return fmt.Errorf("cannot establish whether VM executor socket is stale: %w", dialErr)
	}
	current, err := os.Lstat(path)
	if errors.Is(err, os.ErrNotExist) {
		return nil
	}
	if err != nil || !os.SameFile(info, current) || current.Mode()&os.ModeSocket == 0 {
		return errors.New("VM executor socket path changed during stale-socket check")
	}
	if err := os.Remove(path); err != nil && !errors.Is(err, os.ErrNotExist) {
		return fmt.Errorf("remove stale VM executor socket: %w", err)
	}
	return nil
}

func removeExecutorSocketIfOwned(path string, expected os.FileInfo) {
	current, err := os.Lstat(path)
	if err != nil || current.Mode()&os.ModeSocket == 0 || !os.SameFile(expected, current) {
		return
	}
	stat, ok := current.Sys().(*syscall.Stat_t)
	if ok && stat.Uid == uint32(os.Geteuid()) {
		_ = os.Remove(path)
	}
}

type executorHandler struct {
	panelUID uint32
	backend  ExecutorBackend
}

func (h executorHandler) ServeHTTP(w http.ResponseWriter, request *http.Request) {
	uid, ok := request.Context().Value(peerUIDKey{}).(uint32)
	if !ok || uid != h.panelUID {
		h.write(w, http.StatusForbidden, ExecutorResponse{Reason: "Panel service identity is not authorized"})
		return
	}
	if request.Method != http.MethodPost || request.URL.Path != "/v1/execute" {
		h.write(w, http.StatusNotFound, ExecutorResponse{Reason: "Executor endpoint is unavailable"})
		return
	}
	decoder := json.NewDecoder(http.MaxBytesReader(w, request.Body, 64<<10))
	decoder.DisallowUnknownFields()
	var input ExecutorRequest
	if err := decoder.Decode(&input); err != nil || decoder.Decode(&struct{}{}) != io.EOF || input.Validate() != nil {
		h.write(w, http.StatusBadRequest, ExecutorResponse{ErrorCode: "invalid_input", Reason: "Structured VM request is invalid"})
		return
	}
	if input.Operation == ExecutorOpenConsole {
		h.openConsole(w, request, input.InstanceID)
		return
	}
	timeout := 20 * time.Second
	if input.Operation == ExecutorProvision || input.Operation == ExecutorEnsureNetwork {
		timeout = 90 * time.Second
	} else if input.Operation == ExecutorStop || input.Operation == ExecutorSnapshotCreate || input.Operation == ExecutorSnapshotRevert || input.Operation == ExecutorSnapshotDelete {
		timeout = 60 * time.Second
	} else if input.Operation == ExecutorPurgeInstance || input.Operation == ExecutorBackupCreate {
		timeout = 3 * time.Minute
	}
	ctx, cancel := context.WithTimeout(request.Context(), timeout)
	defer cancel()
	result, err := h.dispatch(ctx, input)
	if err != nil {
		h.write(w, http.StatusConflict, ExecutorResponse{ErrorCode: executorErrorCode(err), Reason: safeExecutorError(err)})
		return
	}
	result.Success = true
	h.write(w, http.StatusOK, result)
}

func (h executorHandler) openConsole(writer http.ResponseWriter, request *http.Request, instanceID string) {
	ctx, cancel := context.WithTimeout(request.Context(), 8*time.Second)
	console, err := h.backend.OpenConsole(ctx, instanceID)
	cancel()
	if err != nil {
		h.write(writer, http.StatusConflict, ExecutorResponse{ErrorCode: executorErrorCode(err), Reason: safeExecutorError(err)})
		return
	}
	hijacker, ok := writer.(http.Hijacker)
	if !ok {
		_ = console.Close()
		h.write(writer, http.StatusInternalServerError, ExecutorResponse{Reason: "VM console stream is unavailable"})
		return
	}
	connection, buffered, err := hijacker.Hijack()
	if err != nil {
		_ = console.Close()
		return
	}
	defer connection.Close()
	defer console.Close()
	_ = connection.SetDeadline(time.Time{}) // the executor HTTP write deadline must not cap a live console.
	if _, err = buffered.WriteString("HTTP/1.1 101 Switching Protocols\r\nConnection: Upgrade\r\nUpgrade: server-panel-vm-console\r\n\r\n"); err != nil {
		return
	}
	if err = buffered.Flush(); err != nil {
		return
	}
	copyDone := make(chan struct{}, 2)
	go func() { _, _ = io.Copy(console, connection); copyDone <- struct{}{} }()
	go func() { _, _ = io.Copy(connection, console); copyDone <- struct{}{} }()
	<-copyDone
	_ = console.Close()
	_ = connection.Close()
	<-copyDone
}

func (h executorHandler) dispatch(ctx context.Context, input ExecutorRequest) (ExecutorResponse, error) {
	switch input.Operation {
	case ExecutorProbe:
		facts, err := h.backend.Probe(ctx)
		return ExecutorResponse{Facts: &facts}, err
	case ExecutorImportImage:
		return ExecutorResponse{State: "imported"}, h.backend.ImportImage(ctx, input.ImageID)
	case ExecutorEnsureNetwork:
		return ExecutorResponse{State: "ready"}, h.backend.EnsureNetwork(ctx, *input.Network)
	case ExecutorProvision:
		return h.backend.Provision(ctx, *input.Instance)
	case ExecutorInspect:
		return h.backend.Inspect(ctx, input.InstanceID)
	case ExecutorStart:
		return h.backend.Start(ctx, input.InstanceID)
	case ExecutorStop:
		return h.backend.Stop(ctx, input.InstanceID)
	case ExecutorForceStop, ExecutorAutostart, ExecutorSnapshotList, ExecutorSnapshotCreate, ExecutorSnapshotRevert, ExecutorSnapshotDelete, ExecutorDomainStats, ExecutorResize, ExecutorBackupList, ExecutorBackupCreate, ExecutorBackupDelete, ExecutorMedia, ExecutorVNCDisplay:
		ext, ok := h.backend.(extendedExecutorBackend)
		if !ok {
			return ExecutorResponse{}, ErrUnavailable
		}
		switch input.Operation {
		case ExecutorForceStop:
			return ext.ForceStop(ctx, input.InstanceID)
		case ExecutorAutostart:
			return ext.SetAutostart(ctx, input.InstanceID, input.Autostart != nil && *input.Autostart)
		case ExecutorSnapshotList:
			return ext.ListSnapshots(ctx, input.InstanceID)
		case ExecutorSnapshotCreate:
			return ext.CreateSnapshot(ctx, input.InstanceID, input.SnapshotName, input.SnapshotNote)
		case ExecutorSnapshotRevert:
			return ext.RevertSnapshot(ctx, input.InstanceID, input.SnapshotName)
		case ExecutorSnapshotDelete:
			return ext.DeleteSnapshot(ctx, input.InstanceID, input.SnapshotName)
		case ExecutorDomainStats:
			return ext.DomainStats(ctx, input.InstanceID)
		case ExecutorResize:
			return ext.Resize(ctx, input.InstanceID, *input.Resize)
		case ExecutorBackupList:
			return ext.ListBackups(ctx, input.InstanceID)
		case ExecutorBackupCreate:
			return ext.CreateBackup(ctx, input.InstanceID, input.BackupName)
		case ExecutorBackupDelete:
			return ext.DeleteBackup(ctx, input.InstanceID, input.BackupName)
		case ExecutorMedia:
			return ext.ChangeMedia(ctx, input.InstanceID, *input.Media)
		case ExecutorVNCDisplay:
			return ext.VNCDisplay(ctx, input.InstanceID)
		}
		return ExecutorResponse{}, ErrInvalidInput
	case ExecutorRetainInstance:
		return h.backend.Retain(ctx, input.InstanceID, *input.Network)
	case ExecutorPurgeInstance:
		return h.backend.Purge(ctx, input.InstanceID, *input.Network)
	case ExecutorReleaseDHCPReservation:
		return h.backend.ReleaseDHCPReservation(ctx, input.InstanceID, *input.Network)
	case ExecutorSealSeed:
		return ExecutorResponse{State: "sealed"}, h.backend.SealSeed(ctx, input.InstanceID)
	case ExecutorSetEgress:
		return h.backend.SetEgress(ctx, input.InstanceID, *input.Network, *input.Egress)
	default:
		return ExecutorResponse{}, ErrInvalidInput
	}
}

func (h executorHandler) write(w http.ResponseWriter, status int, result ExecutorResponse) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(result)
}

func safeExecutorError(err error) string {
	switch {
	case errors.Is(err, ErrNATForwarding):
		return ErrNATForwarding.Error()
	case errors.Is(err, ErrCloudInitMedia):
		return "Cloud-init NoCloud media generation failed; VM readiness was not confirmed"
	case errors.Is(err, ErrDomainDefinition):
		return "libvirt rejected the managed VM domain definition; host compatibility must be checked"
	case errors.Is(err, ErrDomainStart):
		return "libvirt could not start the managed VM; managed storage access or host compatibility must be checked"
	case errors.Is(err, context.DeadlineExceeded):
		return "VM executor operation timed out; inspect actual VM state before retrying"
	case errors.Is(err, context.Canceled):
		return "VM executor operation was cancelled; inspect actual VM state before retrying"
	case errors.Is(err, ErrNetworkDefinitionConflict):
		return "Managed libvirt network definition does not match its saved Panel configuration"
	case errors.Is(err, ErrNetworkRouteConflict):
		return "A host route overlaps the requested managed VM network"
	case errors.Is(err, ErrNetworkInterfaceConflict):
		return "A host interface address overlaps the requested managed VM network"
	case errors.Is(err, ErrNetworkBridgeConflict):
		return "Managed libvirt bridge address does not match its configured gateway"
	case errors.Is(err, ErrOtherNetworkConflict):
		return "Another libvirt network overlaps the requested managed VM network"
	case errors.Is(err, ErrConflict):
		return "VM operation conflicts with an existing resource"
	case errors.Is(err, ErrNoCapacity):
		return "VM host resource budget is insufficient"
	default:
		return "VM executor operation failed; sensitive host output was not returned"
	}
}

// ExecutorClient uses one authenticated Unix connection for a single typed
// request. A failed call is never retried because a VM mutation may have
// completed before the connection was lost.
type ExecutorClient struct {
	Socket string
}

func (c ExecutorClient) Call(ctx context.Context, input ExecutorRequest) (ExecutorResponse, error) {
	if ctx == nil {
		ctx = context.Background()
	}
	if err := input.Validate(); err != nil {
		return ExecutorResponse{}, err
	}
	socket := c.Socket
	if socket == "" {
		socket = ExecutorSocketPath
	}
	if !filepath.IsAbs(socket) || filepath.Clean(socket) != socket {
		return ExecutorResponse{}, ErrInvalidInput
	}
	info, err := os.Lstat(socket)
	if errors.Is(err, os.ErrNotExist) {
		return ExecutorResponse{}, ErrExecutorUnavailable
	}
	if err != nil || info.Mode()&os.ModeSocket == 0 {
		return ExecutorResponse{}, ErrExecutorUnavailable
	}
	body, err := json.Marshal(input)
	if err != nil || len(body) > 64<<10 {
		return ExecutorResponse{}, ErrInvalidInput
	}
	transport := &http.Transport{Proxy: nil, DisableKeepAlives: true, DialContext: func(dialCtx context.Context, _, _ string) (net.Conn, error) {
		return (&net.Dialer{Timeout: time.Second}).DialContext(dialCtx, "unix", socket)
	}}
	defer transport.CloseIdleConnections()
	timeout := 22 * time.Second
	if input.Operation == ExecutorProvision || input.Operation == ExecutorEnsureNetwork {
		timeout = 92 * time.Second
	} else if input.Operation == ExecutorStop {
		timeout = 62 * time.Second
	} else if input.Operation == ExecutorPurgeInstance {
		timeout = 182 * time.Second
	}
	requestCtx, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()
	request, err := http.NewRequestWithContext(requestCtx, http.MethodPost, "http://vm-executor/v1/execute", bytes.NewReader(body))
	if err != nil {
		return ExecutorResponse{}, ErrInvalidInput
	}
	request.Header.Set("Content-Type", "application/json")
	client := &http.Client{Transport: transport, Timeout: timeout}
	response, err := client.Do(request)
	if err != nil {
		if errors.Is(err, context.DeadlineExceeded) || errors.Is(requestCtx.Err(), context.DeadlineExceeded) {
			return ExecutorResponse{}, context.DeadlineExceeded
		}
		return ExecutorResponse{}, ErrExecutorUnavailable
	}
	defer response.Body.Close()
	data, err := io.ReadAll(io.LimitReader(response.Body, (64<<10)+1))
	if err != nil || len(data) > 64<<10 {
		return ExecutorResponse{}, ErrExecutorUnavailable
	}
	var result ExecutorResponse
	if json.Unmarshal(data, &result) != nil {
		return ExecutorResponse{}, ErrExecutorUnavailable
	}
	if response.StatusCode != http.StatusOK || !result.Success {
		if result.ErrorCode != "" {
			return result, executorErrorFromCode(result.ErrorCode)
		}
		if response.StatusCode == http.StatusConflict {
			return result, ErrConflict
		}
		return result, ErrExecutorUnavailable
	}
	return result, nil
}

type executorConsoleStream struct {
	stream    io.ReadWriteCloser
	transport *http.Transport
	cancel    context.CancelFunc
}

func (s *executorConsoleStream) Read(p []byte) (int, error)  { return s.stream.Read(p) }
func (s *executorConsoleStream) Write(p []byte) (int, error) { return s.stream.Write(p) }
func (s *executorConsoleStream) Close() error {
	err := s.stream.Close()
	s.cancel()
	s.transport.CloseIdleConnections()
	return err
}

func (c ExecutorClient) OpenConsole(ctx context.Context, instanceID string) (io.ReadWriteCloser, error) {
	input := ExecutorRequest{Operation: ExecutorOpenConsole, InstanceID: instanceID}
	if err := input.Validate(); err != nil {
		return nil, err
	}
	if ctx == nil {
		ctx = context.Background()
	}
	socket := c.Socket
	if socket == "" {
		socket = ExecutorSocketPath
	}
	if !filepath.IsAbs(socket) || filepath.Clean(socket) != socket {
		return nil, ErrInvalidInput
	}
	info, err := os.Lstat(socket)
	if errors.Is(err, os.ErrNotExist) {
		return nil, ErrExecutorUnavailable
	}
	if err != nil || info.Mode()&os.ModeSocket == 0 {
		return nil, ErrExecutorUnavailable
	}
	body, err := json.Marshal(input)
	if err != nil || len(body) > 64<<10 {
		return nil, ErrInvalidInput
	}
	requestCtx, cancel := context.WithCancel(ctx)
	transport := &http.Transport{Proxy: nil, DisableKeepAlives: true, ResponseHeaderTimeout: 12 * time.Second, DialContext: func(dialCtx context.Context, _, _ string) (net.Conn, error) {
		return (&net.Dialer{Timeout: time.Second}).DialContext(dialCtx, "unix", socket)
	}}
	request, err := http.NewRequestWithContext(requestCtx, http.MethodPost, "http://vm-executor/v1/execute", bytes.NewReader(body))
	if err != nil {
		cancel()
		transport.CloseIdleConnections()
		return nil, ErrInvalidInput
	}
	request.Header.Set("Content-Type", "application/json")
	request.Header.Set("Connection", "Upgrade")
	request.Header.Set("Upgrade", "server-panel-vm-console")
	response, err := (&http.Client{Transport: transport}).Do(request)
	if err != nil {
		cancel()
		transport.CloseIdleConnections()
		if errors.Is(err, context.DeadlineExceeded) {
			return nil, context.DeadlineExceeded
		}
		return nil, ErrExecutorUnavailable
	}
	stream, ok := response.Body.(io.ReadWriteCloser)
	if response.StatusCode != http.StatusSwitchingProtocols || !strings.EqualFold(response.Header.Get("Upgrade"), "server-panel-vm-console") || !ok {
		_ = response.Body.Close()
		cancel()
		transport.CloseIdleConnections()
		return nil, ErrExecutorUnavailable
	}
	return &executorConsoleStream{stream: stream, transport: transport, cancel: cancel}, nil
}

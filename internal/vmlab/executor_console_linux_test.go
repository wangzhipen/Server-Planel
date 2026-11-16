//go:build linux

package vmlab

import (
	"context"
	"errors"
	"io"
	"net"
	"os"
	"path/filepath"
	"sync/atomic"
	"syscall"
	"testing"
	"time"
)

type consoleStreamTestBackend struct {
	stream io.ReadWriteCloser
	calls  atomic.Int32
}

type networkCaptureExecutorBackend struct {
	*consoleStreamTestBackend
	operation ExecutorOperation
	instance  string
	network   NetworkSpec
}

func (b *networkCaptureExecutorBackend) Retain(_ context.Context, instance string, network NetworkSpec) (ExecutorResponse, error) {
	b.operation, b.instance, b.network = ExecutorRetainInstance, instance, network
	return ExecutorResponse{State: "retained"}, nil
}

func (b *networkCaptureExecutorBackend) Purge(_ context.Context, instance string, network NetworkSpec) (ExecutorResponse, error) {
	b.operation, b.instance, b.network = ExecutorPurgeInstance, instance, network
	return ExecutorResponse{State: "purged"}, nil
}

func (b *networkCaptureExecutorBackend) ReleaseDHCPReservation(_ context.Context, instance string, network NetworkSpec) (ExecutorResponse, error) {
	b.operation, b.instance, b.network = ExecutorReleaseDHCPReservation, instance, network
	return ExecutorResponse{State: "address-released"}, nil
}

func (b *consoleStreamTestBackend) Probe(context.Context) (ExecutorHostFacts, error) {
	return ExecutorHostFacts{}, errors.New("unexpected probe")
}
func (b *consoleStreamTestBackend) ImportImage(context.Context, string) error {
	return errors.New("unexpected image import")
}
func (b *consoleStreamTestBackend) EnsureNetwork(context.Context, NetworkSpec) error {
	return errors.New("unexpected network create")
}
func (b *consoleStreamTestBackend) Provision(context.Context, ProvisionSpec) (ExecutorResponse, error) {
	return ExecutorResponse{}, errors.New("unexpected VM provision")
}
func (b *consoleStreamTestBackend) Inspect(context.Context, string) (ExecutorResponse, error) {
	return ExecutorResponse{}, errors.New("unexpected VM inspect")
}
func (b *consoleStreamTestBackend) Start(context.Context, string) (ExecutorResponse, error) {
	return ExecutorResponse{}, errors.New("unexpected VM start")
}
func (b *consoleStreamTestBackend) Stop(context.Context, string) (ExecutorResponse, error) {
	return ExecutorResponse{}, errors.New("unexpected VM stop")
}
func (b *consoleStreamTestBackend) Retain(context.Context, string, NetworkSpec) (ExecutorResponse, error) {
	return ExecutorResponse{}, errors.New("unexpected VM retain")
}
func (b *consoleStreamTestBackend) Purge(context.Context, string, NetworkSpec) (ExecutorResponse, error) {
	return ExecutorResponse{}, errors.New("unexpected VM purge")
}
func (b *consoleStreamTestBackend) ReleaseDHCPReservation(context.Context, string, NetworkSpec) (ExecutorResponse, error) {
	return ExecutorResponse{}, errors.New("unexpected VM address release")
}
func (b *consoleStreamTestBackend) SealSeed(context.Context, string) error {
	return errors.New("unexpected seed seal")
}
func (b *consoleStreamTestBackend) SetEgress(context.Context, string, NetworkSpec, EgressSpec) (ExecutorResponse, error) {
	return ExecutorResponse{}, errors.New("unexpected egress change")
}
func (b *consoleStreamTestBackend) OpenConsole(context.Context, string) (io.ReadWriteCloser, error) {
	b.calls.Add(1)
	return b.stream, nil
}

func TestExecutorConsoleUsesAuthenticatedUnixStreamAndCarriesBothDirections(t *testing.T) {
	fds, err := syscall.Socketpair(syscall.AF_UNIX, syscall.SOCK_STREAM, 0)
	if err != nil {
		t.Fatal(err)
	}
	leftFile := os.NewFile(uintptr(fds[0]), "console-test-client")
	rightFile := os.NewFile(uintptr(fds[1]), "console-test-backend")
	left, err := net.FileConn(leftFile)
	_ = leftFile.Close()
	if err != nil {
		_ = rightFile.Close()
		t.Fatal(err)
	}
	right, err := net.FileConn(rightFile)
	_ = rightFile.Close()
	if err != nil {
		_ = left.Close()
		t.Fatal(err)
	}
	defer left.Close()

	backend := &consoleStreamTestBackend{stream: right}
	socket := filepath.Join(t.TempDir(), "executor.sock")
	serverContext, stopServer := context.WithCancel(context.Background())
	defer stopServer()
	serverErr := make(chan error, 1)
	go func() { serverErr <- ListenExecutor(serverContext, socket, uint32(os.Getuid()), backend) }()
	deadline := time.Now().Add(2 * time.Second)
	for {
		if info, statErr := os.Lstat(socket); statErr == nil && info.Mode()&os.ModeSocket != 0 {
			break
		}
		if time.Now().After(deadline) {
			t.Fatal("executor UDS did not become ready")
		}
		time.Sleep(10 * time.Millisecond)
	}

	client, err := (ExecutorClient{Socket: socket}).OpenConsole(context.Background(), "00000000-0000-4000-8000-000000000001")
	if err != nil {
		t.Fatalf("open console stream: %v", err)
	}
	defer client.Close()

	input := []byte("guest-login\r")
	if _, err := client.Write(input); err != nil {
		t.Fatalf("write console input: %v", err)
	}
	_ = left.SetReadDeadline(time.Now().Add(2 * time.Second))
	readInput := make([]byte, len(input))
	if _, err := io.ReadFull(left, readInput); err != nil || string(readInput) != string(input) {
		t.Fatalf("backend input=%q err=%v", readInput, err)
	}

	output := []byte("Ubuntu login:")
	if _, err := left.Write(output); err != nil {
		t.Fatalf("write backend output: %v", err)
	}
	readOutput := make([]byte, len(output))
	outputRead := make(chan error, 1)
	go func() { _, readErr := io.ReadFull(client, readOutput); outputRead <- readErr }()
	select {
	case readErr := <-outputRead:
		if readErr != nil || string(readOutput) != string(output) {
			t.Fatalf("client output=%q err=%v", readOutput, readErr)
		}
	case <-time.After(2 * time.Second):
		t.Fatal("console output did not return through the executor stream")
	}
	if backend.calls.Load() != 1 {
		t.Fatalf("console backend calls=%d, want exactly one", backend.calls.Load())
	}

	stopServer()
	_ = client.Close()
	select {
	case err := <-serverErr:
		if err != nil {
			t.Fatalf("executor shutdown: %v", err)
		}
	case <-time.After(3 * time.Second):
		t.Fatal("executor did not stop after the console stream closed")
	}
}

func TestExecutorDispatchPassesManagedNetworkForInstanceCleanup(t *testing.T) {
	for _, operation := range []ExecutorOperation{ExecutorRetainInstance, ExecutorPurgeInstance, ExecutorReleaseDHCPReservation} {
		id := "c0ffee00-0000-4000-8000-000000000001"
		network := DefaultNetwork()
		backend := &networkCaptureExecutorBackend{consoleStreamTestBackend: &consoleStreamTestBackend{}}
		handler := executorHandler{backend: backend}
		result, err := handler.dispatch(context.Background(), ExecutorRequest{Operation: operation, InstanceID: id, Network: &network})
		wantState := "retained"
		if operation == ExecutorPurgeInstance {
			wantState = "purged"
		} else if operation == ExecutorReleaseDHCPReservation {
			wantState = "address-released"
		}
		if err != nil || result.State != wantState {
			t.Fatalf("dispatch %s result=%+v err=%v", operation, result, err)
		}
		if backend.operation != operation || backend.instance != id || backend.network != network {
			t.Fatalf("dispatch %s passed operation=%s instance=%q network=%+v", operation, backend.operation, backend.instance, backend.network)
		}
	}
}

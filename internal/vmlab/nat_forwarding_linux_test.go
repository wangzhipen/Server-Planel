//go:build linux

package vmlab

import (
	"context"
	"errors"
	"reflect"
	"testing"
)

type forwardingProbeRunner struct {
	value string
	err   error
	calls int
}

func (r *forwardingProbeRunner) Run(_ context.Context, binary string, args ...string) (string, error) {
	r.calls++
	if binary != sysctlPath || !reflect.DeepEqual(args, []string{"-n", "net.ipv4.ip_forward"}) {
		return "", errors.New("unexpected or mutating command")
	}
	return r.value, r.err
}

func TestNATForwardingRequiresVerifiedEnabledStateWithoutMutation(t *testing.T) {
	for _, value := range []string{"1\n", "0\n", "", "1\n0\n"} {
		runner := &forwardingProbeRunner{value: value}
		err := NewLibvirtBackend("/tmp/unused", runner).requireNATForwarding(context.Background())
		if (value == "1\n") != (err == nil) {
			t.Fatalf("value %q error %v", value, err)
		}
		if err != nil && !errors.Is(err, ErrNATForwarding) {
			t.Fatal(err)
		}
		if runner.calls != 1 {
			t.Fatal("network prerequisite performed extra operations")
		}
	}
	runner := &forwardingProbeRunner{err: context.DeadlineExceeded}
	if err := NewLibvirtBackend("/tmp/unused", runner).requireNATForwarding(context.Background()); !errors.Is(err, context.DeadlineExceeded) {
		t.Fatal(err)
	}
}

func TestEnsureNetworkDoesNotDefineOrStartWhenForwardingDisabled(t *testing.T) {
	runner := &forwardingProbeRunner{value: "0\n"}
	if err := NewLibvirtBackend("/tmp/unused", runner).EnsureNetwork(context.Background(), DefaultNetwork()); !errors.Is(err, ErrNATForwarding) {
		t.Fatal(err)
	}
	if runner.calls != 1 {
		t.Fatalf("performed %d commands before refusing network creation", runner.calls)
	}
}

type stoppedDomainForwardingRunner struct{ calls int }

func (r *stoppedDomainForwardingRunner) Run(_ context.Context, binary string, args ...string) (string, error) {
	r.calls++
	if binary == sysctlPath && reflect.DeepEqual(args, []string{"-n", "net.ipv4.ip_forward"}) {
		return "0\n", nil
	}
	if binary == virshPath && len(args) == 4 && args[0] == "-c" && args[1] == libvirtURI {
		if args[2] == "domuuid" {
			return "00000000-0000-4000-8000-000000000001", nil
		}
		if args[2] == "domstate" {
			return "shut off", nil
		}
	}
	return "", errors.New("unexpected or mutating command")
}

func TestStartDoesNotBootWhenNATForwardingDisabled(t *testing.T) {
	runner := &stoppedDomainForwardingRunner{}
	_, err := NewLibvirtBackend("/tmp/unused", runner).Start(context.Background(), "00000000-0000-4000-8000-000000000001")
	if !errors.Is(err, ErrNATForwarding) || runner.calls != 3 {
		t.Fatalf("start error %v commands %d", err, runner.calls)
	}
}

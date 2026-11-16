package vmlab

import (
	"context"
	"fmt"
	"net/netip"
	"strings"

	"github.com/dapenginfo/server-panel-v4/internal/hosts"
)

// Restore drills (design V) cut a throwaway machine off from everything
// but the panel: while software is installed it may reach the internet but
// not private networks or the panel's other hosts, and before the restored
// services start it may reach nothing at all. The rule lives on the KVM
// host (the root executor), not inside the machine, so nothing restored
// into the machine can lift it.

const (
	EgressOpen     = "open"     // no restriction (the rule is removed)
	EgressInternet = "internet" // no private networks, no denied addresses
	EgressNone     = "none"     // nothing leaves the machine
	maxEgressDeny  = 256
)

// EgressSpec is the outbound rule for one machine.
type EgressSpec struct {
	Mode string `json:"mode"`
	// Deny lists further IPv4 addresses or prefixes (the panel's hosts).
	Deny []string `json:"deny,omitempty"`
}

// PrivateRanges are never reachable from a drill machine.
var PrivateRanges = []string{"10.0.0.0/8", "172.16.0.0/12", "192.168.0.0/16", "100.64.0.0/10", "169.254.0.0/16"}

func (e EgressSpec) Validate() error {
	if e.Mode != EgressOpen && e.Mode != EgressInternet && e.Mode != EgressNone {
		return ErrInvalidInput
	}
	if len(e.Deny) > maxEgressDeny {
		return ErrInvalidInput
	}
	for _, item := range e.Deny {
		if _, err := egressPrefix(item); err != nil {
			return ErrInvalidInput
		}
	}
	return nil
}

func egressPrefix(value string) (netip.Prefix, error) {
	value = strings.TrimSpace(value)
	if prefix, err := netip.ParsePrefix(value); err == nil && prefix.Addr().Is4() {
		return prefix.Masked(), nil
	}
	addr, err := netip.ParseAddr(value)
	if err != nil || !addr.Is4() {
		return netip.Prefix{}, ErrInvalidInput
	}
	return netip.PrefixFrom(addr, 32), nil
}

// egressChain is the iptables chain of one machine (at most 28 characters).
func egressChain(id string) string {
	return "SPDRILL-" + strings.ToUpper(strings.ReplaceAll(id, "-", "")[:16])
}

// egressRules are the iptables argument lists that fill a machine's chain.
func egressRules(chain string, spec EgressSpec) [][]string {
	rules := [][]string{}
	if spec.Mode == EgressNone {
		return append(rules, []string{"-A", chain, "-j", "DROP"})
	}
	for _, item := range append(append([]string{}, PrivateRanges...), spec.Deny...) {
		prefix, err := egressPrefix(item)
		if err != nil {
			continue
		}
		rules = append(rules, []string{"-A", chain, "-d", prefix.String(), "-j", "DROP"})
	}
	return append(rules, []string{"-A", chain, "-j", "RETURN"})
}

// SetEgress applies an outbound rule to a machine the actor owns.
func (s *Service) SetEgress(ctx context.Context, actor hosts.User, instanceID string, spec EgressSpec) error {
	if s == nil || s.Repository == nil || s.Executor == nil {
		return ErrUnavailable
	}
	if err := spec.Validate(); err != nil {
		return err
	}
	instance, err := s.Repository.GetInstance(ctx, instanceID)
	if err != nil {
		return err
	}
	if instance.UserID != actor.ID && actor.Role != "admin" {
		return ErrNotFound
	}
	network, err := s.Repository.GetNetwork(ctx, instance.NetworkID)
	if err != nil {
		return err
	}
	response, err := s.Executor.Call(ctx, ExecutorRequest{Operation: ExecutorSetEgress, InstanceID: instance.ID, Network: &network.NetworkSpec, Egress: &spec})
	if err != nil {
		return err
	}
	if response.State != spec.Mode {
		return fmt.Errorf("%w: the executor did not confirm the outbound rule", ErrExecutorUnavailable)
	}
	return nil
}

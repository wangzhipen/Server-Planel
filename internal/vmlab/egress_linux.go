//go:build linux

package vmlab

import (
	"context"
	"encoding/xml"
	"errors"
	"net/netip"
	"strings"
)

const iptablesPath = "/usr/sbin/iptables"

// reservedAddress is the address libvirt hands this machine (its managed
// DHCP reservation), read from the live network.
func (b *LibvirtBackend) reservedAddress(ctx context.Context, network NetworkSpec, id string) (string, error) {
	name := networkDomainName(network.ID)
	encoded, err := b.runVirsh(ctx, "net-dumpxml", name)
	if err != nil || !networkXMLMatches(encoded, network, name) {
		return "", ErrNetworkDefinitionConflict
	}
	entry, present, err := managedDHCPReservation(encoded, network, id)
	if err != nil {
		return "", err
	}
	if !present {
		return "", ErrNotFound
	}
	var host libvirtDHCPHost
	if xml.Unmarshal([]byte(entry), &host) != nil {
		return "", ErrConflict
	}
	address, err := netip.ParseAddr(host.IP)
	if err != nil || !address.Is4() {
		return "", ErrConflict
	}
	return address.String(), nil
}

func (b *LibvirtBackend) iptables(ctx context.Context, args ...string) (string, error) {
	return b.Runner.Run(ctx, iptablesPath, append([]string{"-w", "5"}, args...)...)
}

// SetEgress fills the machine's own chain and makes sure FORWARD sends the
// machine's traffic through it first. Without iptables it fails, so a drill
// never starts restored services on a machine that can still reach out.
func (b *LibvirtBackend) SetEgress(ctx context.Context, id string, network NetworkSpec, spec EgressSpec) (ExecutorResponse, error) {
	if !validInstanceUUID(id) || network.Validate() != nil || spec.Validate() != nil {
		return ExecutorResponse{}, ErrInvalidInput
	}
	if !isExecutable(iptablesPath) {
		return ExecutorResponse{}, ErrUnavailable
	}
	address, err := b.reservedAddress(ctx, network, id)
	if err != nil {
		return ExecutorResponse{}, err
	}
	chain := egressChain(id)
	if spec.Mode == EgressOpen {
		return ExecutorResponse{State: EgressOpen}, b.clearEgress(ctx, chain, address)
	}
	if _, err := b.iptables(ctx, "-n", "-L", chain); err != nil {
		if _, err := b.iptables(ctx, "-N", chain); err != nil {
			return ExecutorResponse{}, ErrExecutorUnavailable
		}
	}
	if _, err := b.iptables(ctx, "-F", chain); err != nil {
		return ExecutorResponse{}, ErrExecutorUnavailable
	}
	for _, rule := range egressRules(chain, spec) {
		if _, err := b.iptables(ctx, rule...); err != nil {
			return ExecutorResponse{}, ErrExecutorUnavailable
		}
	}
	jump := []string{"FORWARD", "-s", address + "/32", "-j", chain}
	if _, err := b.iptables(ctx, append([]string{"-C"}, jump...)...); err != nil {
		if _, err := b.iptables(ctx, append([]string{"-I", "FORWARD", "1"}, jump[1:]...)...); err != nil {
			return ExecutorResponse{}, ErrExecutorUnavailable
		}
	}
	return ExecutorResponse{State: spec.Mode}, nil
}

// clearEgress removes the machine's chain and every jump to it.
func (b *LibvirtBackend) clearEgress(ctx context.Context, chain, address string) error {
	if !isExecutable(iptablesPath) {
		return nil
	}
	for attempt := 0; attempt < 8; attempt++ {
		if _, err := b.iptables(ctx, "-D", "FORWARD", "-s", address+"/32", "-j", chain); err != nil {
			break
		}
	}
	if _, err := b.iptables(ctx, "-n", "-L", chain); err != nil {
		return nil
	}
	_, flushErr := b.iptables(ctx, "-F", chain)
	_, deleteErr := b.iptables(ctx, "-X", chain)
	if flushErr != nil || deleteErr != nil {
		return errors.Join(ErrExecutorUnavailable, flushErr, deleteErr)
	}
	return nil
}

// clearEgressFor runs before a machine's address is released, so a later
// machine given the same address never inherits a drill's rule.
func (b *LibvirtBackend) clearEgressFor(ctx context.Context, network NetworkSpec, id string) error {
	address, err := b.reservedAddress(ctx, network, id)
	if errors.Is(err, ErrNotFound) {
		return nil
	}
	if err != nil {
		return err
	}
	if strings.TrimSpace(address) == "" {
		return nil
	}
	return b.clearEgress(ctx, egressChain(id), address)
}

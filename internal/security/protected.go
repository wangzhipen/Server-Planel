package security

import (
	"context"
	"github.com/dapenginfo/server-panel-v4/internal/cmdledger"
	"net"
	"strings"
	"time"
)

type operatorKey struct{}

// WithOperator records the address of the person making a request, so a block
// that would lock them out can be refused however it was reached.
func WithOperator(ctx context.Context, address string) context.Context {
	return context.WithValue(ctx, operatorKey{}, strings.TrimSpace(address))
}

func operatorAddress(ctx context.Context) string {
	address, _ := ctx.Value(operatorKey{}).(string)
	return address
}

// networksOverlap reports whether two addresses or CIDR ranges share any
// address: blocking 1.2.3.0/24 also blocks 1.2.3.4.
func networksOverlap(a, b string) bool {
	first, second := parseNetwork(a), parseNetwork(b)
	if first == nil || second == nil {
		return false
	}
	return first.Contains(second.IP) || second.Contains(first.IP)
}

func parseNetwork(value string) *net.IPNet {
	value = strings.TrimSpace(value)
	if strings.Contains(value, "/") {
		_, network, err := net.ParseCIDR(value)
		if err != nil {
			return nil
		}
		return network
	}
	ip := net.ParseIP(value)
	if ip == nil {
		return nil
	}
	bits := 128
	if four := ip.To4(); four != nil {
		ip, bits = four, 32
	}
	return &net.IPNet{IP: ip, Mask: net.CIDRMask(bits, bits)}
}

// addressProtected reports whether blocking target (an address or a range)
// would hit a whitelisted address or the person doing it.
func (s *Service) addressProtected(ctx context.Context, hostID, target string) bool {
	if operator := operatorAddress(ctx); operator != "" && networksOverlap(target, operator) {
		return true
	}
	for _, entry := range s.loadWhitelist(ctx) {
		if entry.Kind == WhitelistIP && (entry.HostID == "" || entry.HostID == hostID) && networksOverlap(target, entry.Value) {
			return true
		}
	}
	return false
}

// hostProtects reports whether a range covers an address the host itself says
// it must not block: its SSH session and the panel's connections.
func (s *Service) hostProtects(ctx context.Context, hostID, target string) (bool, error) {
	output, err := s.guard(cmdledger.WithRoutine(ctx, true), hostID, "protected", 30*time.Second)
	if err != nil {
		return false, err
	}
	for _, line := range strings.Split(output, "\n") {
		if line = strings.TrimSpace(line); line != "" && networksOverlap(target, line) {
			return true, nil
		}
	}
	return false, nil
}

// syncFail2banWhitelist applies a whitelist change to the hosts where the
// panel manages fail2ban, and frees an address that was just whitelisted.
func (s *Service) syncFail2banWhitelist(ctx context.Context, entry WhitelistEntry, added bool) {
	if entry.Kind != WhitelistIP || s.Hosts == nil || s.Runner == nil {
		return
	}
	go func() {
		syncCtx, cancel := context.WithTimeout(context.WithoutCancel(ctx), 5*time.Minute)
		defer cancel()
		for _, host := range s.Hosts(syncCtx) {
			if !host.Enabled || (entry.HostID != "" && entry.HostID != host.ID) || s.agentOffline(syncCtx, host.ID) || strings.Contains(strings.ToLower(host.OS), "windows") {
				continue
			}
			tools, err := s.ToolStatus(syncCtx, host.ID, true)
			if err != nil || !tools.Fail2ban || !tools.Fail2banPanel {
				continue
			}
			if err := s.SetupFail2ban(syncCtx, host.ID); err != nil {
				continue
			}
			if added && !strings.Contains(entry.Value, "/") {
				if script, err := fail2banBanScript("sshd", entry.Value, false); err == nil {
					_, _, _ = s.run(syncCtx, host.ID, script, 60*time.Second)
				}
			}
		}
	}()
}

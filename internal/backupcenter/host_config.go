package backupcenter

import (
	"context"
	"strings"
)

// When a host is added the page asks whether to back up its system
// configuration, ticked by default (delivery plan 2.4). Whether that means
// /etc is only known once the host says what it runs, so the page saves the
// policy switched off under a fixed source id, and the host's first report
// decides: Linux turns it on, Windows (no /etc) removes it.

// HostConfigSourceID is the source id of a host's configuration backup.
func HostConfigSourceID(hostID string) string { return "host-config-" + hostID }

// HostReported settles a host's waiting configuration backup once the host
// has said which system it runs. It returns what it did: "enabled",
// "removed" or "" when nothing was waiting.
func (s *Service) HostReported(ctx context.Context, hostID, system string) (string, error) {
	if s == nil || s.Repository == nil || strings.TrimSpace(hostID) == "" || strings.TrimSpace(system) == "" {
		return "", nil
	}
	policies, err := s.Repository.ListPolicies(ctx)
	if err != nil {
		return "", err
	}
	for _, policy := range policies {
		if policy.Enabled || policy.Source.ID != HostConfigSourceID(hostID) || policy.Source.HostID != hostID || policy.Source.Kind != SourceFiles {
			continue
		}
		if strings.Contains(strings.ToLower(system), "windows") {
			return "removed", s.Repository.DeletePolicy(ctx, policy.ID)
		}
		policy.Enabled, policy.UpdatedAt = true, s.now()
		return "enabled", s.Repository.SavePolicy(ctx, policy)
	}
	return "", nil
}

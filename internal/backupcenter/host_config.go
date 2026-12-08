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

// Names the add-host form gave a host's configuration backup, in both
// languages. The host's name is the part before the marker.
var hostConfigNames = []struct{ policy, waiting, source string }{
	{" 系统配置每日备份", "（主机上线后开启）", " 系统配置"},
	{" configuration daily backup", " (starts once the host is online)", " system configuration"},
}

// SyncHostConfigName keeps the configuration backup the add-host form made
// named after the host as it is called now: a renamed host showed its old
// name, and an enabled policy still said it starts once the host is online.
// A policy someone renamed is left alone. It reports whether it changed one.
func (s *Service) SyncHostConfigName(ctx context.Context, hostID, hostName string) (bool, error) {
	hostName = strings.TrimSpace(hostName)
	if s == nil || s.Repository == nil || strings.TrimSpace(hostID) == "" || hostName == "" {
		return false, nil
	}
	policies, err := s.Repository.ListPolicies(ctx)
	if err != nil {
		return false, err
	}
	changed := false
	for _, policy := range policies {
		if policy.Source.ID != HostConfigSourceID(hostID) || policy.Source.HostID != hostID {
			continue
		}
		for _, names := range hostConfigNames {
			at := strings.Index(policy.Name, names.policy)
			if at < 0 {
				continue
			}
			rest := strings.TrimSpace(policy.Name[at+len(names.policy):])
			if rest != "" && rest != strings.TrimSpace(names.waiting) {
				break
			}
			want := hostName + names.policy
			if !policy.Enabled {
				want += names.waiting
			}
			if policy.Name == want {
				break
			}
			policy.Name, policy.Source.Name, policy.UpdatedAt = want, hostName+names.source, s.now()
			if err := s.Repository.SavePolicy(ctx, policy); err != nil {
				return changed, err
			}
			changed = true
			break
		}
	}
	return changed, nil
}

package cloudsync

import (
	"context"
	"strings"
	"time"

	"github.com/dapenginfo/server-panel-v4/internal/hostprofile"
	"github.com/dapenginfo/server-panel-v4/internal/hosts"
)

func providerDisplayName(provider string) string {
	switch provider {
	case ProviderAliyun:
		return "阿里云 ECS"
	case ProviderTencent:
		return "腾讯云 CVM"
	case ProviderCloudflare:
		return "Cloudflare"
	default:
		return provider
	}
}

func providerRenewURL(provider string) string {
	switch provider {
	case ProviderAliyun:
		return "https://ecs.console.aliyun.com/"
	case ProviderTencent:
		return "https://console.cloud.tencent.com/cvm"
	default:
		return ""
	}
}

// SyncAccount runs a read-only sync for one saved cloud account, matches any
// returned instances against panel hosts, and backfills expiry dates into
// hostprofile.Store while preserving existing owner/note fields.
func (s *Store) SyncAccount(ctx context.Context, accountID string, panelHosts []hosts.Host, profiles *hostprofile.Store, opts ClientOptions) (SyncResult, error) {
	rec, key, secret, err := s.openCredentials(ctx, accountID)
	if err != nil {
		return SyncResult{}, err
	}

	result := SyncResult{
		AccountID:  rec.ID,
		Provider:   rec.Provider,
		SyncedAt:   opts.now().Format(time.RFC3339),
		Instances:  []CloudInstance{},
		DNSRecords: []DNSRecord{},
	}

	switch rec.Provider {
	case ProviderAliyun:
		instances, syncErr := syncAliyunECS(ctx, key, secret, rec.Region, opts)
		if syncErr != nil {
			s.RecordSyncStatus(ctx, rec.ID, "error", syncErr.Error(), rec.InstanceCount, rec.DNSCount)
			return result, syncErr
		}
		result.Instances = instances
	case ProviderTencent:
		instances, syncErr := syncTencentCVM(ctx, key, secret, rec.Region, opts)
		if syncErr != nil {
			s.RecordSyncStatus(ctx, rec.ID, "error", syncErr.Error(), rec.InstanceCount, rec.DNSCount)
			return result, syncErr
		}
		result.Instances = instances
	case ProviderCloudflare:
		records, syncErr := syncCloudflareDNS(ctx, secret, opts)
		if syncErr != nil {
			s.RecordSyncStatus(ctx, rec.ID, "error", syncErr.Error(), rec.InstanceCount, rec.DNSCount)
			return result, syncErr
		}
		result.DNSRecords = records
	default:
		return result, ErrInvalid
	}

	matched, backfilled := BackfillHostProfiles(ctx, result.Instances, panelHosts, profiles)
	result.MatchedHosts = matched
	result.BackfilledProfiles = backfilled
	s.RecordSyncStatus(ctx, rec.ID, "ok", "", len(result.Instances), len(result.DNSRecords))
	return result, nil
}

// BackfillHostProfiles links cloud instances to existing panel hosts by IP or
// hostname and updates expiry dates in hostprofile.Store without overwriting
// manually entered owner or note fields.
func BackfillHostProfiles(ctx context.Context, instances []CloudInstance, panelHosts []hosts.Host, profiles *hostprofile.Store) (int, int) {
	byAddr := make(map[string]hosts.Host, len(panelHosts))
	byName := make(map[string]hosts.Host, len(panelHosts))
	for _, h := range panelHosts {
		if addr := strings.TrimSpace(h.Address); addr != "" {
			byAddr[addr] = h
		}
		if name := strings.ToLower(strings.TrimSpace(h.Name)); name != "" {
			byName[name] = h
		}
	}

	matched := 0
	backfilled := 0
	for i := range instances {
		inst := &instances[i]
		var target hosts.Host
		var ok bool
		if inst.PublicIP != "" {
			target, ok = byAddr[inst.PublicIP]
		}
		if !ok && inst.PrivateIP != "" {
			target, ok = byAddr[inst.PrivateIP]
		}
		if !ok && inst.Name != "" {
			target, ok = byName[strings.ToLower(strings.TrimSpace(inst.Name))]
		}
		if !ok {
			continue
		}
		inst.MatchedHostID = target.ID
		inst.MatchedHostName = target.Name
		matched++

		if profiles == nil {
			continue
		}
		existing, _ := profiles.Get(ctx, target.ID)
		updated := existing
		updated.HostID = target.ID
		changed := false
		if inst.ExpiresOn != "" && updated.ExpiresOn != inst.ExpiresOn {
			updated.ExpiresOn = inst.ExpiresOn
			changed = true
		}
		if updated.Provider == "" {
			updated.Provider = providerDisplayName(inst.Provider)
			changed = true
		}
		if updated.RenewURL == "" {
			if link := providerRenewURL(inst.Provider); link != "" {
				updated.RenewURL = link
				changed = true
			}
		}
		if changed {
			if _, err := profiles.Save(ctx, updated); err == nil {
				backfilled++
			}
		}
	}
	return matched, backfilled
}

package web

import (
	"context"
	"errors"
	"strings"

	v8api "github.com/dapenginfo/server-panel-v4/internal/api"
	"github.com/dapenginfo/server-panel-v4/internal/hosts"
)

var credentialAdmin = hosts.User{ID: "credential-usage", Role: "admin"}

// credentialUsage finds the hosts, backup policies and lab VMs that use each
// credential, and moves hosts and policies from one credential to another.
type credentialUsage struct{ s *Server }

func (u credentialUsage) CredentialUses(ctx context.Context) (map[string][]v8api.CredentialUse, error) {
	uses := map[string][]v8api.CredentialUse{}
	add := func(credentialID string, use v8api.CredentialUse) {
		if id := strings.TrimSpace(credentialID); id != "" {
			uses[id] = append(uses[id], use)
		}
	}
	services := u.s.services
	if services.Hosts == nil {
		return nil, errors.New("host listing unavailable")
	}
	items, err := services.Hosts.ManagedHosts(credentialAdmin)
	if err != nil {
		return nil, err
	}
	byID := map[string]hosts.Host{}
	for _, host := range items {
		byID[host.ID] = host
		add(host.CredentialID, v8api.CredentialUse{Kind: "host", ID: host.ID, Name: host.Name})
	}
	// The database pages keep each server's login as db-<engine>-<hostId>.
	if services.Credentials != nil {
		if stored, err := services.Credentials.Public(); err == nil {
			for _, credential := range stored {
				if engine, hostID, ok := databaseCredential(credential.ID); ok {
					if host, found := byID[hostID]; found {
						add(credential.ID, v8api.CredentialUse{Kind: "database", ID: host.ID, Name: host.Name + " · " + engine})
					}
				}
			}
		}
	}
	if services.BackupCenter != nil {
		policies, err := services.BackupCenter.ListPolicies(ctx)
		if err != nil {
			return nil, err
		}
		for _, policy := range policies {
			add(policy.Source.CredentialID, v8api.CredentialUse{Kind: "backup-policy", ID: policy.ID, Name: policy.Name})
		}
	}
	if services.VMLab != nil {
		// The lab is optional; a host without it simply lists no VMs.
		if instances, err := services.VMLab.ListInstances(ctx, credentialAdmin); err == nil {
			for _, instance := range instances {
				add(instance.CredentialID, v8api.CredentialUse{Kind: "vm", ID: instance.ID, Name: instance.Name})
			}
		}
	}
	return uses, nil
}

// ReplaceCredential repoints hosts and backup policies. Lab VMs keep theirs:
// it is the guest's own login, set when the VM was created. Hosts the lab
// manages cannot be edited and are reported as skipped.
func (u credentialUsage) ReplaceCredential(ctx context.Context, from, to string) (int, []string, error) {
	services := u.s.services
	if services.Hosts == nil || services.HostManager == nil {
		return 0, nil, errors.New("host management unavailable")
	}
	items, err := services.Hosts.ManagedHosts(credentialAdmin)
	if err != nil {
		return 0, nil, err
	}
	replaced, skipped := 0, []string{}
	for _, host := range items {
		if strings.TrimSpace(host.CredentialID) != from {
			continue
		}
		host.CredentialID = to
		if _, err := services.HostManager.Update(ctx, host.ID, host); err != nil {
			if errors.Is(err, hosts.ErrManagedHost) {
				skipped = append(skipped, host.Name+" (managed by the VM lab)")
				continue
			}
			return replaced, skipped, errors.New("could not update host " + host.Name + ": " + err.Error())
		}
		replaced++
	}
	if services.BackupCenter != nil {
		policies, err := services.BackupCenter.ListPolicies(ctx)
		if err != nil {
			return replaced, skipped, err
		}
		for _, policy := range policies {
			if strings.TrimSpace(policy.Source.CredentialID) != from {
				continue
			}
			policy.Source.CredentialID = to
			if _, err := services.BackupCenter.SavePolicy(ctx, credentialAdmin, policy); err != nil {
				return replaced, skipped, errors.New("could not update backup policy " + policy.Name + ": " + err.Error())
			}
			replaced++
		}
	}
	if services.VMLab != nil {
		if instances, err := services.VMLab.ListInstances(ctx, credentialAdmin); err == nil {
			for _, instance := range instances {
				if strings.TrimSpace(instance.CredentialID) == from {
					skipped = append(skipped, instance.Name+" (lab VM login, kept)")
				}
			}
		}
	}
	if engine, hostID, ok := databaseCredential(from); ok {
		skipped = append(skipped, hostID+" "+engine+" (database login, kept)")
	}
	return replaced, skipped, nil
}

// databaseCredential reads the engine and host of a database server login
// stored under the database pages' db-<engine>-<hostId> name.
func databaseCredential(id string) (engine, hostID string, ok bool) {
	rest, found := strings.CutPrefix(id, "db-")
	if !found {
		return "", "", false
	}
	engine, hostID, found = strings.Cut(rest, "-")
	return engine, hostID, found && engine != "" && hostID != ""
}

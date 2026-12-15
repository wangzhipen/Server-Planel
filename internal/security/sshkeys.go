package security

import (
	"context"
	"encoding/json"
	"sort"
	"strings"
	"time"
)

// The SSH key audit: which login keys are on which hosts and accounts,
// built from each host's latest SSH check. A key on many hosts, a key
// nobody recognises, or a weak key stands out in one list.

// SSHKeyPlacement is one account on one host that accepts a key.
type SSHKeyPlacement struct {
	HostID   string `json:"hostId"`
	HostName string `json:"hostName"`
	User     string `json:"user"`
	LastUsed string `json:"lastUsed,omitempty"` // last login with this key in the checked window
	From     string `json:"from,omitempty"`
}

// SSHKeyRow is one key across the fleet.
type SSHKeyRow struct {
	Fingerprint string            `json:"fingerprint"`
	Type        string            `json:"type"`
	Bits        int               `json:"bits"`
	Comments    []string          `json:"comments"`
	Weak        bool              `json:"weak"`
	Root        bool              `json:"root"` // accepted by a root account somewhere
	Placements  []SSHKeyPlacement `json:"placements"`
}

// SSHKeyHost says whether a host's keys are known and how fresh they are.
type SSHKeyHost struct {
	HostID    string `json:"hostId"`
	HostName  string `json:"hostName"`
	CheckedAt string `json:"checkedAt,omitempty"`
	Keys      int    `json:"keys"`
	Missing   bool   `json:"missing"` // no SSH check yet, or one from before keys were listed
}

type SSHKeyAudit struct {
	Keys  []SSHKeyRow  `json:"keys"`
	Hosts []SSHKeyHost `json:"hosts"`
}

// buildSSHKeyAudit groups the keys of each host's report by fingerprint.
func buildSSHKeyAudit(hosts []HostRef, reports map[string]SSHReport, checked map[string]time.Time) SSHKeyAudit {
	audit := SSHKeyAudit{Keys: []SSHKeyRow{}, Hosts: []SSHKeyHost{}}
	rows := map[string]*SSHKeyRow{}
	for _, host := range hosts {
		name := host.Name
		if name == "" {
			name = host.ID
		}
		report, ok := reports[host.ID]
		state := SSHKeyHost{HostID: host.ID, HostName: name, Missing: !ok || report.KeyList == nil}
		if at, found := checked[host.ID]; found && !at.IsZero() {
			state.CheckedAt = at.UTC().Format(time.RFC3339)
		}
		if ok {
			state.Keys = len(report.KeyList)
		}
		audit.Hosts = append(audit.Hosts, state)
		if !ok {
			continue
		}
		used := map[string]SSHLogin{}
		for _, login := range report.Logins {
			if login.Key != "" {
				used[login.User+"|"+login.Key] = login // logins are oldest first, so the last one wins
			}
		}
		for _, key := range report.KeyList {
			row := rows[key.Fingerprint]
			if row == nil {
				row = &SSHKeyRow{Fingerprint: key.Fingerprint, Type: key.Type, Bits: key.Bits, Comments: []string{}, Placements: []SSHKeyPlacement{}}
				rows[key.Fingerprint] = row
			}
			if key.Comment != "" && !containsString(row.Comments, key.Comment) && len(row.Comments) < 5 {
				row.Comments = append(row.Comments, key.Comment)
			}
			row.Weak = row.Weak || key.Weak
			row.Root = row.Root || key.User == "root"
			placement := SSHKeyPlacement{HostID: host.ID, HostName: name, User: key.User}
			if login, found := used[key.User+"|"+key.Fingerprint]; found {
				placement.LastUsed, placement.From = login.Time, login.From
			}
			row.Placements = append(row.Placements, placement)
		}
	}
	for _, row := range rows {
		sort.Slice(row.Placements, func(i, j int) bool {
			if row.Placements[i].HostName != row.Placements[j].HostName {
				return row.Placements[i].HostName < row.Placements[j].HostName
			}
			return row.Placements[i].User < row.Placements[j].User
		})
		audit.Keys = append(audit.Keys, *row)
	}
	// Weak keys first, then the most widely trusted.
	sort.Slice(audit.Keys, func(i, j int) bool {
		a, b := audit.Keys[i], audit.Keys[j]
		if a.Weak != b.Weak {
			return a.Weak
		}
		if len(a.Placements) != len(b.Placements) {
			return len(a.Placements) > len(b.Placements)
		}
		return a.Fingerprint < b.Fingerprint
	})
	sort.Slice(audit.Hosts, func(i, j int) bool {
		return strings.ToLower(audit.Hosts[i].HostName) < strings.ToLower(audit.Hosts[j].HostName)
	})
	return audit
}

func containsString(list []string, value string) bool {
	for _, item := range list {
		if item == value {
			return true
		}
	}
	return false
}

// SSHKeys is the key audit over every host, from the stored SSH checks.
func (s *Service) SSHKeys(ctx context.Context) (SSHKeyAudit, error) {
	// Windows hosts have no authorized_keys to read.
	hosts := []HostRef{}
	for _, host := range s.hostsList(ctx) {
		if !strings.Contains(strings.ToLower(host.OS), "windows") {
			hosts = append(hosts, host)
		}
	}
	reports, checked := map[string]SSHReport{}, map[string]time.Time{}
	for _, host := range hosts {
		raw, at, err := s.Store.Report(ctx, host.ID, "ssh")
		if err != nil {
			continue
		}
		var report SSHReport
		if json.Unmarshal(raw, &report) != nil {
			continue
		}
		reports[host.ID], checked[host.ID] = report, at
	}
	return buildSSHKeyAudit(hosts, reports, checked), nil
}

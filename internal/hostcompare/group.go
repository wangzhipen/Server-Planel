package hostcompare

import (
	"sort"
	"strings"

	"github.com/dapenginfo/server-panel-v4/internal/changetrack"
	"github.com/dapenginfo/server-panel-v4/internal/inventory"
)

// Member is one host of a group with its comparable fingerprint and the
// ignore rules that apply to it.
type Member struct {
	HostID string
	Name   string
	State  map[string]string
	Rules  []changetrack.IgnoreRule
}

// Outlier is a host that differs from the rest of its group.
type Outlier struct {
	HostID string `json:"hostId"`
	Name   string `json:"name"`
	// Entries are what this host has differently from most of the group,
	// at most MaxEntries of them; Count is how many there are in all.
	Entries []Entry `json:"entries"`
	Count   int     `json:"count"`
}

// Entry is one entry where a host differs from the group's usual value.
type Entry struct {
	Category string `json:"category"`
	Key      string `json:"key"`
	Value    string `json:"value,omitempty"`
	Usual    string `json:"usual,omitempty"`
	// Missing: this host does not have the entry; UsualMissing: most of the
	// group does not.
	Missing      bool `json:"missing,omitempty"`
	UsualMissing bool `json:"usualMissing,omitempty"`
}

// MaxEntries is how many entries an outlier lists.
const MaxEntries = 20

// Outliers finds the hosts that differ from the rest. With three or more
// hosts an entry's usual value is the one more than half of them have, and
// a host without it stands out; entries with no majority are left alone.
// With two hosts there is no majority, so both are listed with what they
// do not share.
func Outliers(members []Member) []Outlier {
	if len(members) < 2 {
		return nil
	}
	identities := map[string]bool{}
	for _, member := range members {
		for identity := range member.State {
			identities[identity] = true
		}
	}
	byHost := map[string]*Outlier{}
	for identity := range identities {
		category, key, _ := strings.Cut(identity, "\x00")
		counts := map[string]int{}
		for _, member := range members {
			counts[valueOf(member, identity)]++
		}
		if len(counts) < 2 {
			continue
		}
		usual, usualCount := "", 0
		for value, count := range counts {
			if count > usualCount || count == usualCount && value < usual {
				usual, usualCount = value, count
			}
		}
		majority := len(members) > 2 && usualCount*2 > len(members)
		if len(members) > 2 && !majority {
			continue
		}
		for _, member := range members {
			value := valueOf(member, identity)
			if majority && value == usual {
				continue
			}
			if changetrack.Ignored(inventory.Change{Category: category, Key: key}, member.Rules) {
				continue
			}
			outlier := byHost[member.HostID]
			if outlier == nil {
				outlier = &Outlier{HostID: member.HostID, Name: member.Name, Entries: []Entry{}}
				byHost[member.HostID] = outlier
			}
			outlier.Count++
			entry := Entry{Category: category, Key: key, Value: present(value), Missing: value == missing}
			if majority {
				entry.Usual, entry.UsualMissing = present(usual), usual == missing
			}
			outlier.Entries = append(outlier.Entries, entry)
		}
	}
	out := make([]Outlier, 0, len(byHost))
	for _, outlier := range byHost {
		sort.Slice(outlier.Entries, func(i, j int) bool {
			if outlier.Entries[i].Category != outlier.Entries[j].Category {
				return outlier.Entries[i].Category < outlier.Entries[j].Category
			}
			return outlier.Entries[i].Key < outlier.Entries[j].Key
		})
		if len(outlier.Entries) > MaxEntries {
			outlier.Entries = outlier.Entries[:MaxEntries]
		}
		out = append(out, *outlier)
	}
	sort.Slice(out, func(i, j int) bool {
		if out[i].Count != out[j].Count {
			return out[i].Count > out[j].Count
		}
		return out[i].Name < out[j].Name
	})
	return out
}

// missing marks an entry a host does not have, so it compares unlike any
// value (an empty value is a real value: a port with no process name).
const missing = "\x00missing"

func valueOf(member Member, identity string) string {
	if value, ok := member.State[identity]; ok {
		return value
	}
	return missing
}

// present is a value as shown: an entry the host does not have is empty
// and the page words it "missing".
func present(value string) string {
	if value == missing {
		return ""
	}
	return value
}

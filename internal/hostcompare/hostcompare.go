// Package hostcompare compares two hosts' fingerprints (O3): what only one
// of them has, what differs, and the steps that bring one in line with the
// other. It also finds the odd one out in a group of hosts that should look
// alike.
package hostcompare

import (
	"net"
	"sort"
	"strings"

	"github.com/dapenginfo/server-panel-v4/internal/changetrack"
	"github.com/dapenginfo/server-panel-v4/internal/inventory"
)

// Kinds of difference, seen from the host being looked at ("this").
const (
	OnlyThis  = "only_this"
	OnlyOther = "only_other"
	Different = "different"
)

// Difference is one entry the two hosts do not share.
type Difference struct {
	Category string `json:"category"`
	Key      string `json:"key"`
	Kind     string `json:"kind"`
	This     string `json:"this,omitempty"`
	Other    string `json:"other,omitempty"`
	// Align is the step that makes this host match the other, when the
	// panel has one; configuration files and the like are only listed.
	Align *Step `json:"align,omitempty"`
}

// Step is one plan step: an MCP tool with its arguments.
type Step struct {
	Tool      string         `json:"tool"`
	Arguments map[string]any `json:"arguments"`
}

// Categories that say something about how a host is set up. Hardware,
// disks, addresses and the host name differ between any two machines and
// are left out.
var comparedCategories = map[string]bool{
	"system": true, "software": true, "package": true, "docker": true,
	"config": true, "listen": true, "unit": true, "firewall": true, "container": true, "account": true, "cron": true,
}

// Entries that are expected to differ on every host.
var ownEntries = map[string]bool{
	"system\x00hostname":        true,
	"config\x00/etc/hostname":   true,
	"config\x00/etc/hosts":      true,
	"config\x00/etc/machine-id": true,
}

// Comparable is the part of a host's fingerprint (inventory.StableIndex)
// worth comparing with another host. A port bound to one of the host's own
// addresses is shown as bound to "host address", so two hosts listening on
// their own IPs compare equal.
func Comparable(index map[string]string) map[string]string {
	out := make(map[string]string, len(index))
	for identity, value := range index {
		category, key, _ := strings.Cut(identity, "\x00")
		if !comparedCategories[category] || ownEntries[identity] {
			continue
		}
		if category == "listen" {
			key = ownAddress(key)
		}
		out[category+"\x00"+key] = value
	}
	return out
}

// HostAddress replaces a host's own address in a listening port.
const HostAddress = "host-address"

func ownAddress(key string) string {
	// tcp:10.0.0.5:80, tcp:[fe80::1]:80
	proto, rest, ok := strings.Cut(key, ":")
	if !ok {
		return key
	}
	index := strings.LastIndex(rest, ":")
	if index < 0 {
		return key
	}
	address, port := strings.Trim(rest[:index], "[]"), rest[index+1:]
	ip := net.ParseIP(address)
	if ip == nil || ip.IsUnspecified() || ip.IsLoopback() {
		return key
	}
	return proto + ":" + HostAddress + ":" + port
}

// Compare lists how this host differs from the other. rules are the ignore
// rules of both hosts: an entry either host ignores is not reported.
func Compare(this, other map[string]string, rules []changetrack.IgnoreRule) []Difference {
	out := []Difference{}
	for _, difference := range changetrack.Compare(other, this) {
		if changetrack.Ignored(inventory.Change{Category: difference.Category, Key: difference.Key}, rules) {
			continue
		}
		item := Difference{Category: difference.Category, Key: difference.Key}
		switch difference.Kind {
		case "added":
			item.Kind, item.This = OnlyThis, difference.After
		case "removed":
			item.Kind, item.Other = OnlyOther, difference.Before
		default:
			item.Kind, item.This, item.Other = Different, difference.After, difference.Before
		}
		item.Align = alignStep(item)
		out = append(out, item)
	}
	return out
}

// alignStep is what makes this host match the other for one entry: start
// or enable a service it has, or install software the other has. Removing
// anything is never proposed.
func alignStep(item Difference) *Step {
	switch item.Category {
	case "unit":
		if item.Kind != Different || !strings.HasSuffix(item.Key, ".service") {
			return nil
		}
		name := strings.TrimSuffix(item.Key, ".service")
		this, other := strings.Fields(item.This), strings.Fields(item.Other)
		switch {
		case has(other, "enabled") && !has(this, "enabled"):
			return &Step{Tool: "service.enable", Arguments: map[string]any{"service": name, "confirm": true}}
		case has(other, "running") && !has(this, "running"):
			return &Step{Tool: "service.start", Arguments: map[string]any{"service": name, "confirm": true}}
		}
	case "software":
		if item.Kind == OnlyOther && item.Other != "" {
			return &Step{Tool: "software.install", Arguments: map[string]any{"software": item.Key, "confirm": true}}
		}
	}
	return nil
}

func has(words []string, word string) bool {
	for _, candidate := range words {
		if candidate == word {
			return true
		}
	}
	return false
}

// Plan is the steps for the chosen entries, in a fixed order: software
// first (a service may come with it), then enabling, then starting. An
// entry with no step is skipped. keys are "category\x00key"; empty means
// every entry that has a step.
func Plan(differences []Difference, keys []string) []Step {
	wanted := map[string]bool{}
	for _, key := range keys {
		wanted[key] = true
	}
	order := map[string]int{"software.install": 0, "service.enable": 1, "service.start": 2}
	steps := []Step{}
	for _, item := range differences {
		if item.Align == nil || len(wanted) > 0 && !wanted[item.Category+"\x00"+item.Key] {
			continue
		}
		steps = append(steps, *item.Align)
	}
	sort.SliceStable(steps, func(i, j int) bool { return order[steps[i].Tool] < order[steps[j].Tool] })
	return steps
}

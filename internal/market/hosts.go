package market

import (
	"regexp"
	"sort"
	"strings"
)

// Download hosts are every host an app's recipe downloads from: the
// official site and its mirrors. The probe checks each from the host; an
// app counts as reachable when any of them answers, and otherwise the panel
// relays the download (see the relay in the prelude).

var urlHost = regexp.MustCompile(`https://([a-z0-9][a-z0-9.-]*\.[a-z]{2,})(?:[/"' ]|$)`)

// DownloadHosts lists the hosts e downloads from, its declared sources
// first.
func (e Entry) DownloadHosts() []string {
	seen := map[string]bool{}
	var out []string
	add := func(host string) {
		if host != "" && !seen[host] {
			seen[host] = true
			out = append(out, host)
		}
	}
	for _, source := range e.Sources {
		add(source)
	}
	r := e.recipe
	var found []string
	for _, text := range []string{r.Select, r.Install, r.Build, r.Post, r.Repo, r.AfterStart} {
		for _, match := range urlHost.FindAllStringSubmatch(text, -1) {
			found = append(found, match[1])
		}
	}
	sort.Strings(found)
	for _, host := range found {
		add(host)
	}
	return out
}

// Relayable kinds download one archive with fetch(), which the panel can
// relay; installers run vendor scripts that download on their own.
func (e Entry) Relayable() bool {
	return e.Kind == KindBinary || e.Kind == KindSource
}

// AllSources is every download host the catalog uses, for the probe's
// reachability check.
func AllSources() []string {
	seen := map[string]bool{}
	var out []string
	for _, e := range catalog {
		for _, host := range e.DownloadHosts() {
			if !seen[host] {
				seen[host] = true
				out = append(out, host)
			}
		}
	}
	sort.Strings(out)
	return out
}

// RelayHost reports whether the panel may fetch from host for a relay: only
// hosts the catalog itself downloads from, so a host's output cannot make
// the panel fetch anything else.
func RelayHost(host string) bool {
	host = strings.ToLower(strings.TrimSpace(host))
	for _, known := range AllSources() {
		if host == known {
			return true
		}
	}
	return false
}

package web

import (
	"context"
	"net"
	"net/url"
	"strings"
	"time"

	v8api "github.com/dapenginfo/server-panel-v4/internal/api"
	"github.com/dapenginfo/server-panel-v4/internal/hosts"
)

// hostImpact lists what depends on a host, from what the panel already
// knows: the sites whose certificates it serves, the probes pointed at it or
// at those sites, the clusters reached through it, the apps installed there
// and its running containers. The container list is read live and skipped
// when the host does not answer quickly.
func hostImpact(services Services) func(ctx context.Context, user hosts.User, hostID, address string) []v8api.ImpactItem {
	return func(ctx context.Context, user hosts.User, hostID, address string) []v8api.ImpactItem {
		items := []v8api.ImpactItem{}
		domains := map[string]bool{}
		if address = strings.ToLower(strings.TrimSpace(address)); address != "" {
			if host, _, err := net.SplitHostPort(address); err == nil {
				address = host
			}
			domains[address] = true
		}
		if services.SiteSSL != nil {
			if certs, err := services.SiteSSL.List(ctx, hostID); err == nil {
				for _, cert := range certs {
					domains[strings.ToLower(cert.Domain)] = true
					detail := cert.State
					if cert.NotAfter != "" {
						detail += " · " + cert.NotAfter
					}
					items = append(items, v8api.ImpactItem{Kind: "site", Name: cert.Domain, Detail: detail, State: cert.State, Link: "/websites"})
				}
			}
		}
		if services.Probe != nil && len(domains) > 0 {
			if checks, err := services.Probe.List(ctx); err == nil {
				for _, check := range checks {
					if !domains[strings.ToLower(probeHost(check.Spec.Target))] && !domains[strings.ToLower(check.Site)] {
						continue
					}
					items = append(items, v8api.ImpactItem{Kind: "probe", Name: check.Name, Detail: check.Spec.Target, State: check.State, Link: "/probe", Availability: check.Availability24h})
				}
			}
		}
		if services.K8s != nil {
			if clusters, err := services.K8s.Clusters(ctx, user); err == nil {
				for _, cluster := range clusters {
					if cluster.HostID != hostID && cluster.RelayHostID != hostID {
						continue
					}
					items = append(items, v8api.ImpactItem{Kind: "cluster", Name: cluster.Name, Detail: cluster.Version, State: cluster.Status, Link: "/k8s"})
				}
			}
		}
		if services.AppCenter != nil && services.AppCenter.Instances != nil {
			if apps, err := services.AppCenter.Instances.List(ctx, hostID, "", ""); err == nil {
				for _, app := range apps {
					items = append(items, v8api.ImpactItem{Kind: "app", Name: app.Name, Detail: app.TemplateID, State: app.Status, Link: "/apps"})
				}
			}
		}
		if services.DockerStats != nil {
			sampleCtx, cancel := context.WithTimeout(ctx, 8*time.Second)
			stats, err := services.DockerStats.Sample(sampleCtx, hostID)
			cancel()
			if err == nil {
				for _, stat := range stats {
					items = append(items, v8api.ImpactItem{Kind: "container", Name: stat.Name, Detail: stat.MemUsage, State: "running", Link: "/docker"})
				}
			}
		}
		return items
	}
}

// probeHost is the host name a probe target points at.
func probeHost(target string) string {
	if strings.Contains(target, "://") {
		if parsed, err := url.Parse(target); err == nil {
			return parsed.Hostname()
		}
	}
	if host, _, err := net.SplitHostPort(target); err == nil {
		return host
	}
	host, _, _ := strings.Cut(target, "/")
	return host
}

package web

import (
	"context"
	"time"

	"github.com/dapenginfo/server-panel-v4/internal/hostprofile"
	"github.com/dapenginfo/server-panel-v4/internal/notification"
	"github.com/dapenginfo/server-panel-v4/internal/taskcenter"
)

func (s *Server) newDigestService() *notification.DigestService {
	if s == nil || s.services.NotifyChannels == nil {
		return nil
	}
	profileStore := hostprofile.NewStore(s.services.Database)
	svc := &notification.DigestService{
		Channels: s.services.NotifyChannels,
		Collect: func(ctx context.Context) notification.DigestSnapshot {
			now := time.Now()
			snap := notification.DigestSnapshot{
				GeneratedAt:   now.UTC().Format(time.RFC3339),
				ExpiringHosts: []notification.DigestHostExpiry{},
				ExpiringCerts: []notification.DigestCertExpiry{},
			}
			// 1. Expiring hosts (<= 30 days)
			if profileStore != nil && s.services.Hosts != nil {
				if profiles, err := profileStore.List(ctx); err == nil {
					names := map[string]string{}
					if items, hostErr := s.services.Hosts.AccessibleHosts(alertHubUser); hostErr == nil {
						for _, item := range items {
							names[item.ID] = item.Name
						}
					}
					byHost := map[string]hostprofile.Profile{}
					for _, p := range profiles {
						byHost[p.HostID] = p
					}
					for _, r := range hostprofile.Reminders(profiles, now, time.Local) {
						if r.Resolved || r.Days > 30 {
							continue
						}
						name, ok := names[r.HostID]
						if !ok {
							continue
						}
						snap.ExpiringHosts = append(snap.ExpiringHosts, notification.DigestHostExpiry{
							HostID:   r.HostID,
							Name:     name,
							DaysLeft: r.Days,
							DueDate:  byHost[r.HostID].ExpiresOn,
						})
					}
				}
			}
			// 2. Expiring SSL certs (<= 14 days)
			if s.services.SiteSSL != nil {
				if certs, err := s.services.SiteSSL.List(ctx, ""); err == nil {
					for _, cert := range certs {
						if cert.NotAfter == "" {
							continue
						}
						parsed, err := time.Parse(time.RFC3339, cert.NotAfter)
						if err != nil {
							continue
						}
						days := int(time.Until(parsed).Hours() / 24)
						if days <= 14 {
							snap.ExpiringCerts = append(snap.ExpiringCerts, notification.DigestCertExpiry{
								Domain:   cert.Domain,
								HostID:   cert.HostID,
								DaysLeft: days,
								NotAfter: parsed.UTC().Format("2006-01-02"),
							})
						}
					}
				}
			}
			// 3. Firing alerts
			if s.services.AlertHub != nil {
				sum := s.services.AlertHub.Summary(ctx)
				snap.FiringAlerts = sum.Firing
			}
			// 4. Failed tasks in last 24h
			if s.services.TaskCenter != nil {
				if items, _, err := s.services.TaskCenter.List(ctx, alertHubUser.ID, alertHubUser.Role, taskcenter.Filter{Status: "failed", Limit: 200}); err == nil {
					cutoff := now.Add(-24 * time.Hour)
					for _, item := range items {
						if item.UpdatedAt.After(cutoff) {
							snap.FailedTasks24h++
						}
					}
				}
			}
			// 5. Failed recent backup restore drills
			if s.services.BackupCenter != nil {
				if drills, err := s.services.BackupCenter.RecentDrills(ctx, "", 50); err == nil {
					cutoff := now.Add(-7 * 24 * time.Hour)
					for _, d := range drills {
						if d.Status == "failed" && d.At.After(cutoff) {
							snap.FailedDrills++
						}
					}
				}
			}
			return snap
		},
	}
	if s.runtimeShutdown != nil {
		go func() {
			ctx, cancel := context.WithCancel(context.Background())
			defer cancel()
			go func() {
				<-s.runtimeShutdown
				cancel()
			}()
			svc.Run(ctx)
		}()
	}
	return svc
}

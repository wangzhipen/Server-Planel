package web

import (
	"context"
	"log"
	"net/url"
	"strconv"
	"time"

	v8api "github.com/dapenginfo/server-panel-v4/internal/api"
	"github.com/dapenginfo/server-panel-v4/internal/duty"
	"github.com/dapenginfo/server-panel-v4/internal/hostcompare"
	"github.com/dapenginfo/server-panel-v4/internal/inventory"
)

// Group consistency (O3): a group marked "should look alike" is compared
// once a day, and a host that differs from the rest is put on the duty
// card under "watching". Off by default.

func (s *Server) groupChecks() *hostcompare.SQLStore {
	if s.services.GroupChecks == nil && s.services.Database != nil {
		s.services.GroupChecks = hostcompare.NewSQLStore(s.services.Database)
	}
	return s.services.GroupChecks
}

// checkGroup compares the hosts of one group now and stores the result.
func (s *Server) checkGroup(ctx context.Context, groupID string) (hostcompare.GroupCheck, error) {
	store := s.groupChecks()
	check, err := store.Get(ctx, groupID)
	if err != nil {
		return check, err
	}
	now := time.Now().UTC()
	check.CheckedAt, check.Error, check.Outliers = &now, "", []hostcompare.Outlier{}
	members := []hostcompare.Member{}
	var hostIDs []string
	if s.services.HostMeta != nil {
		hostIDs, err = s.services.HostMeta.Members(ctx, groupID)
	}
	if err != nil {
		check.Error = err.Error()
	}
	for _, hostID := range hostIDs {
		if s.services.Inventory == nil {
			break
		}
		items, err := s.services.Inventory.List(ctx, hostID)
		if err != nil || len(items) == 0 {
			continue
		}
		member := hostcompare.Member{HostID: hostID, Name: hostID, State: hostcompare.Comparable(inventory.StableIndex(items))}
		if s.services.Hosts != nil {
			if host, err := s.services.Hosts.AuthorizeHost(alertHubUser, hostID); err == nil && host.Name != "" {
				member.Name = host.Name
			}
		}
		if s.services.ChangeRules != nil {
			if rules, err := s.services.ChangeRules.Rules(ctx, hostID); err == nil {
				member.Rules = rules
			}
		}
		members = append(members, member)
	}
	check.Hosts = len(members)
	if outliers := hostcompare.Outliers(members); outliers != nil {
		check.Outliers = outliers
	}
	if err := store.SaveResult(ctx, check); err != nil {
		return check, err
	}
	if s.services.Duty != nil {
		s.services.Duty.Invalidate()
	}
	return check, nil
}

// startGroupChecks runs the daily checks: every hour it checks the enabled
// groups whose last check is a day old.
func (s *Server) startGroupChecks() {
	store := s.groupChecks()
	if store == nil {
		return
	}
	go func() {
		timer := time.NewTimer(5 * time.Minute)
		defer timer.Stop()
		for {
			select {
			case <-s.runtimeShutdown:
				return
			case <-timer.C:
			}
			ctx, cancel := context.WithTimeout(context.Background(), 10*time.Minute)
			checks, err := store.List(ctx)
			if err != nil {
				log.Printf("group checks: %v", err)
			}
			for _, check := range checks {
				if hostcompare.Due(check, time.Now()) {
					if _, err := s.checkGroup(ctx, check.GroupID); err != nil {
						log.Printf("group check %s: %v", check.GroupID, err)
					}
				}
			}
			cancel()
			timer.Reset(time.Hour)
		}
	}()
}

// groupDriftItems are the hosts that differ from the rest of an enabled
// group, from the last check. groupName returns "" for a group that no
// longer exists, whose old result is not shown.
func groupDriftItems(ctx context.Context, store hostcompare.Store, groupName func(ctx context.Context, id string) string) ([]duty.Item, error) {
	checks, err := store.List(ctx)
	if err != nil {
		return nil, err
	}
	out := []duty.Item{}
	for _, check := range checks {
		if !check.Enabled || check.CheckedAt == nil {
			continue
		}
		group := groupName(ctx, check.GroupID)
		if group == "" {
			continue
		}
		for _, outlier := range check.Outliers {
			params := map[string]string{"host": outlier.Name, "group": group, "count": strconv.Itoa(outlier.Count)}
			row := duty.New(duty.GroupWatching, duty.KindGroupDrift, "group-drift:"+check.GroupID+":"+outlier.HostID, params)
			row.Ref = duty.Ref{Type: "host", ID: outlier.HostID, HostID: outlier.HostID, Path: "/hosts?hostId=" + url.QueryEscape(outlier.HostID) + "&detail=assets"}
			row.At = *check.CheckedAt
			row.NoStreak = true
			out = append(out, row)
		}
	}
	return out, nil
}

func (s *Server) groupConsistencyHandler() *v8api.GroupConsistencyHandler {
	handler := &v8api.GroupConsistencyHandler{Audit: s.services.Audit, Run: s.checkGroup}
	if store := s.groupChecks(); store != nil {
		handler.Store = store
	}
	if meta := s.services.HostMeta; meta != nil {
		handler.GroupExists = func(ctx context.Context, groupID string) bool {
			groups, err := meta.Groups(ctx)
			if err != nil {
				return false
			}
			for _, group := range groups {
				if group.ID == groupID {
					return true
				}
			}
			return false
		}
	}
	if feed := s.services.Duty; feed != nil {
		handler.Changed = feed.Invalidate
	}
	return handler
}

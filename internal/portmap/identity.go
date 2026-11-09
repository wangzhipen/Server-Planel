package portmap

import (
	"context"
	"github.com/dapenginfo/server-panel-v4/internal/hosts"
	"time"
)

func (s *Service) mappingUser(ctx context.Context, id string) (hosts.User, error) {
	if s.ResolveUser == nil {
		return hosts.User{}, hosts.ErrDenied
	}
	bounded, cancel := context.WithTimeout(ctx, 3*time.Second)
	defer cancel()
	user, err := s.ResolveUser(bounded, id)
	if err != nil || user.ID != id || user.Role != "admin" {
		return hosts.User{}, hosts.ErrDenied
	}
	return user, nil
}

func (s *Service) mappingAccess(item *runtime) bool {
	item.mu.Lock()
	rule := item.rule
	item.mu.Unlock()
	actor, err := s.mappingUser(context.Background(), rule.CreatedBy)
	if err != nil {
		return false
	}
	_, err = s.Hosts.AuthorizeHost(actor, rule.HostID)
	return err == nil
}

func (s *Service) watchMappingAccess(ctx context.Context, item *runtime, cancel context.CancelFunc) {
	ticker := time.NewTicker(s.recheckInterval())
	defer ticker.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
			if !s.mappingAccess(item) {
				s.revokeMapping(item)
				cancel()
				return
			}
		}
	}
}

func (s *Service) recheckInterval() time.Duration {
	if s.accessInterval > 0 {
		return s.accessInterval
	}
	return 5 * time.Second
}
func (s *Service) revokeMapping(item *runtime) {
	item.mu.Lock()
	item.lastError = "mapping creator access revoked; recreate this mapping with an active administrator"
	item.revoked = true
	item.mu.Unlock()
	s.stop(item)
}

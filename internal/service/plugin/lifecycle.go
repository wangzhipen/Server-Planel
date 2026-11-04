package plugin

import (
	"context"
	"errors"
	"github.com/dapenginfo/server-panel-v4/internal/hosts"
	core "github.com/dapenginfo/server-panel-v4/internal/mcp"
	registry "github.com/dapenginfo/server-panel-v4/internal/plugin"
	"github.com/google/uuid"
	"strings"
	"time"
)

func (s *Service) restoreLifecycle(ctx context.Context, actor hosts.User, j *registry.LifecycleJournal) error {
	current, err := s.registry.Lifecycle(ctx)
	if err != nil {
		return err
	}
	if current == nil || current.Owner != j.Owner || !time.Now().Before(current.Expires) {
		return registry.ErrLifecyclePending
	}
	if !j.Snapshot {
		return nil
	}
	if j.Previous == nil {
		if s.mcp != nil && !j.MCPExisted {
			if err := s.mcp.Remove(ctx, core.User{ID: actor.ID, Role: "admin"}, j.PluginID); err != nil && !errors.Is(err, core.ErrConnectorMissing) {
				return err
			}
		}
		err := s.registry.Uninstall(ctx, j.PluginID)
		if errors.Is(err, registry.ErrMissing) {
			return nil
		}
		return err
	}
	old := *j.Previous
	if err := s.registry.RestoreLifecyclePlugin(ctx, old); err != nil {
		return err
	}
	if s.mcp != nil {
		if j.MCPBefore == nil {
			err := s.mcp.Remove(ctx, core.User{ID: actor.ID, Role: "admin"}, j.PluginID)
			if errors.Is(err, core.ErrConnectorMissing) {
				return nil
			}
			return err
		}
		before := *j.MCPBefore
		if _, err := s.mcp.Install(ctx, core.User{ID: actor.ID, Role: "admin"}, before.Manifest); err != nil && !errors.Is(err, core.ErrConnectorExists) {
			return err
		}
		_, err := s.mcp.SetEnabled(ctx, core.User{ID: actor.ID, Role: "admin"}, before.Manifest.ID, before.Enabled)
		return err
	}
	return nil
}

// Registry metadata calls have an 8s budget. A 30s durable claim leaves time
// for bounded compensation and prevents another process reconciling live work.
func (s *Service) reconcileLifecycle(ctx context.Context, actor hosts.User) error {
	j, err := s.registry.Lifecycle(ctx)
	if err != nil || j == nil {
		return err
	}
	if time.Now().Before(j.Expires) {
		return registry.ErrLifecyclePending
	}
	actor = hosts.User{ID: j.UserID, Role: "admin"}
	oldOwner := j.Owner
	j.Owner = uuid.NewString()
	j.Expires = time.Now().Add(30 * time.Second)
	ok, err := s.registry.ClaimLifecycle(ctx, oldOwner, *j)
	if err != nil {
		return err
	}
	if !ok {
		return registry.ErrLifecyclePending
	}
	bounded, stop := context.WithTimeout(context.WithoutCancel(ctx), 8*time.Second)
	defer stop()
	if err := s.restoreLifecycle(bounded, actor, j); err != nil {
		return errors.Join(registry.ErrLifecyclePending, err)
	}
	return s.registry.ClearLifecycle(bounded, j.Owner)
}

func (s *Service) lifecycle(ctx context.Context, actor hosts.User, id string, uninstall bool, action func(context.Context) (registry.Plugin, error)) (registry.Plugin, error) {
	if !s.admin(actor) {
		return registry.Plugin{}, ErrPermissionDenied
	}
	s.lifecycleMu.Lock()
	defer s.lifecycleMu.Unlock()
	if err := s.reconcileLifecycle(ctx, actor); err != nil {
		return registry.Plugin{}, err
	}
	claimCtx, stopClaim := context.WithTimeout(ctx, 8*time.Second)
	defer stopClaim()
	j := registry.LifecycleJournal{UserID: actor.ID, Owner: uuid.NewString(), PluginID: id, Expires: time.Now().Add(30 * time.Second)}
	if err := s.registry.BeginLifecycle(claimCtx, j); err != nil {
		return registry.Plugin{}, err
	}
	snapshotErr := func() error {
		old, err := s.registry.Get(claimCtx, id)
		if err == nil {
			j.Previous = &old
		} else if !errors.Is(err, registry.ErrMissing) {
			return err
		}
		if uninstall {
			if err := s.registry.CanUninstall(claimCtx, id); err != nil {
				return err
			}
		}
		if reader, ok := s.mcp.(interface {
			Contract(context.Context) (string, []core.ConnectorView, []core.ToolDefinition, error)
		}); ok {
			_, connectors, _, err := reader.Contract(claimCtx)
			if err != nil {
				return err
			}
			for _, c := range connectors {
				if c.Manifest.ID == id {
					j.MCPExisted = true
					copy := c
					j.MCPBefore = &copy
				}
			}
		}
		j.Snapshot = true
		ok, err := s.registry.ClaimLifecycle(claimCtx, j.Owner, j)
		if err != nil {
			return err
		}
		if !ok {
			return registry.ErrLifecyclePending
		}
		return nil
	}()
	if snapshotErr != nil {
		cleanup, stop := context.WithTimeout(context.WithoutCancel(ctx), 5*time.Second)
		defer stop()
		return registry.Plugin{}, errors.Join(snapshotErr, s.registry.ClearLifecycle(cleanup, j.Owner))
	}
	operation, stop := context.WithTimeout(ctx, 8*time.Second)
	item, opErr := action(operation)
	stop()
	finish, cancel := context.WithTimeout(context.WithoutCancel(ctx), 8*time.Second)
	defer cancel()
	if opErr != nil {
		if err := s.restoreLifecycle(finish, actor, &j); err != nil {
			return registry.Plugin{}, errors.Join(opErr, registry.ErrLifecyclePending, err)
		}
	}
	if err := s.registry.ClearLifecycle(finish, j.Owner); err != nil {
		return registry.Plugin{}, errors.Join(opErr, registry.ErrLifecyclePending, err)
	}
	return item, opErr
}
func (s *Service) Install(ctx context.Context, actor hosts.User, m registry.Manifest) (registry.Plugin, error) {
	item, err := m.Plugin("", "v8")
	if err != nil {
		return registry.Plugin{}, err
	}
	return s.lifecycle(ctx, actor, item.ID, false, func(ctx context.Context) (registry.Plugin, error) {
		item, err := s.installUnsafe(ctx, actor, m)
		if err == nil && len(item.MCPTools) > 0 && s.mcp != nil {
			_, err = s.mcp.SetEnabled(ctx, core.User{ID: actor.ID, Role: actor.Role}, item.ID, item.Enabled)
		}
		return item, err
	})
}
func (s *Service) SetEnabled(ctx context.Context, actor hosts.User, id string, enabled bool) (registry.Plugin, error) {
	return s.lifecycle(ctx, actor, strings.ToLower(strings.TrimSpace(id)), false, func(ctx context.Context) (registry.Plugin, error) { return s.setEnabledUnsafe(ctx, actor, id, enabled) })
}
func (s *Service) Uninstall(ctx context.Context, actor hosts.User, id string) error {
	_, err := s.lifecycle(ctx, actor, strings.ToLower(strings.TrimSpace(id)), true, func(ctx context.Context) (registry.Plugin, error) {
		return registry.Plugin{}, s.uninstallUnsafe(ctx, actor, id)
	})
	return err
}

func (s *Service) reconcileRead(ctx context.Context) error {
	s.lifecycleMu.Lock()
	defer s.lifecycleMu.Unlock()
	return s.reconcileLifecycle(ctx, hosts.User{})
}

func (s *Service) StartReconciliation(done <-chan struct{}) {
	go func() {
		ticker := time.NewTicker(10 * time.Second)
		defer ticker.Stop()
		for {
			ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
			_ = s.reconcileRead(ctx)
			cancel()
			select {
			case <-done:
				return
			case <-ticker.C:
			}
		}
	}()
}

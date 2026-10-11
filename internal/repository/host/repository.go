// Package host provides the V8 Host repository adapter.
package host

import (
	"context"

	"github.com/dapenginfo/server-panel-v4/internal/hosts"
)

// Repository is the V8 read seam. Authorization stays in the existing Host
// access resolver so V4 and V8 cannot drift apart during migration.
type Repository interface {
	List(context.Context, hosts.User) ([]hosts.Host, error)
	Get(context.Context, hosts.User, string) (hosts.Host, error)
}

type AccessAdapter struct {
	access *hosts.AccessResolver
}

func NewAccessAdapter(access *hosts.AccessResolver) *AccessAdapter {
	return &AccessAdapter{access: access}
}

func (r *AccessAdapter) List(_ context.Context, actor hosts.User) ([]hosts.Host, error) {
	if r == nil || r.access == nil {
		return nil, hosts.ErrDenied
	}
	return r.access.AccessibleHosts(actor)
}

func (r *AccessAdapter) Get(_ context.Context, actor hosts.User, id string) (hosts.Host, error) {
	if r == nil || r.access == nil {
		return hosts.Host{}, hosts.ErrDenied
	}
	return r.access.AuthorizeHost(actor, id)
}

func (r *AccessAdapter) ManagementList(_ context.Context, actor hosts.User) ([]hosts.Host, error) {
	return r.access.ManagedHosts(actor)
}
func (r *AccessAdapter) ManagementGet(_ context.Context, actor hosts.User, id string) (hosts.Host, error) {
	return r.access.ManagedHost(actor, id)
}

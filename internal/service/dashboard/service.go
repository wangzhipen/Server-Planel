// Package dashboard is the V8 adapter for the existing server-owned dashboard
// aggregation. The aggregate remains the single source of truth for legacy
// dashboard pages and the new V8 operations summary.
package dashboard

import (
	"context"
	"errors"

	"github.com/dapenginfo/server-panel-v4/internal/dashboard"
	"github.com/dapenginfo/server-panel-v4/internal/hosts"
)

var ErrUnavailable = errors.New("dashboard service unavailable")

type Service struct {
	dashboard *dashboard.Service
}

func NewService(dashboard *dashboard.Service) *Service {
	return &Service{dashboard: dashboard}
}

func (s *Service) Operations(ctx context.Context, actor hosts.User) (dashboard.Snapshot, error) {
	if s == nil || s.dashboard == nil {
		return dashboard.Snapshot{}, ErrUnavailable
	}
	return s.dashboard.Snapshot(ctx, actor)
}

package web

import (
	"github.com/dapenginfo/server-panel-v4/internal/panelrelease"
	"github.com/dapenginfo/server-panel-v4/internal/updates"
)

// panelUpgrader serves Settings → System → Panel updates; nil without a
// settings store (the page then says updates are unavailable).
func (s *Server) panelUpgrader() *updates.Upgrader {
	if s.services.Settings == nil || s.services.Settings.Store == nil {
		return nil
	}
	return &updates.Upgrader{Settings: s.services.Settings.Store, Current: func() string { return panelrelease.Store{}.Info().Current }}
}

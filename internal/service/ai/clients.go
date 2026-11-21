package ai

import (
	core "github.com/dapenginfo/server-panel-v4/internal/ai"
	"github.com/dapenginfo/server-panel-v4/internal/hosts"
)

// ClientEngine is an engine with a channel to its users' Windows clients
// (DA0).
type ClientEngine interface {
	Clients() *core.ClientHub
}

// Clients is the channel to the Windows clients.
func (s *Service) Clients() (*core.ClientHub, error) {
	if s == nil || s.engine == nil {
		return nil, core.ErrUnavailable
	}
	engine, ok := s.engine.(ClientEngine)
	if !ok {
		return nil, ErrRunsUnsupported
	}
	return engine.Clients(), nil
}

// ClientDevices are the actor's connected clients.
func (s *Service) ClientDevices(actor hosts.User) ([]core.ClientDevice, error) {
	hub, err := s.Clients()
	if err != nil {
		return nil, err
	}
	return hub.Devices(actor.ID), nil
}

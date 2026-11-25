package settings

import "context"

// modulesKey stores which heavy modules the panel's interface shows.
const modulesKey = "ui.modules"

// Modules says which heavy modules the panel's interface shows: Kubernetes,
// the VM lab, MCP (AI capabilities and connectors) and plugins. A panel run by
// one person rarely needs them, so each is off until an administrator turns
// it on in Settings. It is a panel-wide setting, the same on every device and
// in the Windows client.
//
// Hiding is an interface matter only: a module that is off keeps its routes,
// its data and its APIs (the gateway still answers them with the usual
// permission checks); its navigation entries, search and launcher entries and
// dashboard cards are left out, and its address shows a notice instead.
type Modules struct {
	K8s     bool `json:"k8s"`
	VMLab   bool `json:"vmlab"`
	MCP     bool `json:"mcp"`
	Plugins bool `json:"plugins"`
}

// Modules returns the saved module switches; never saved means all off.
func (s *Service) Modules(ctx context.Context) (Modules, error) {
	value := Modules{}
	_, err := s.getJSON(ctx, modulesKey, &value)
	return value, err
}

// SaveModules stores the module switches.
func (s *Service) SaveModules(ctx context.Context, value Modules) (Modules, error) {
	return value, s.setJSON(ctx, modulesKey, value)
}

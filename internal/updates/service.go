// Package updates models the safe, server-owned view of the installed release.
// Actual upgrade/rollback remains the deploy/upgrade.sh atomic seam; the HTTP
// API never accepts a path, command, token, or arbitrary release artifact.
package updates

import "time"

type Metadata struct {
	CurrentVersion string    `json:"currentVersion"`
	LatestVersion  string    `json:"latestVersion"`
	Commit         string    `json:"commit"`
	FrontendHash   string    `json:"frontendHash"`
	ContractHash   string    `json:"contractHash"`
	AgentVersion   string    `json:"agentVersion,omitempty"`
	Available      bool      `json:"available"`
	CheckedAt      time.Time `json:"checkedAt"`
}

type Change struct {
	Version string `json:"version"`
	Summary string `json:"summary"`
}

func (m Metadata) HasUpdate() bool {
	return m.Available && m.LatestVersion != "" && m.LatestVersion != m.CurrentVersion
}

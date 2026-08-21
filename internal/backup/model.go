// Package backup provides an explicit, local backup/restore boundary for
// panel, configuration, and Agent configuration artifacts.
package backup

import "time"

type Kind string

const (
	Database      Kind = "database"
	Configuration Kind = "config"
	AgentConfig   Kind = "agent_config"
)

type Record struct {
	ID        string    `json:"id"`
	Kind      string    `json:"kind"`
	Name      string    `json:"name"`
	SHA256    string    `json:"sha256"`
	Path      string    `json:"-"`
	Size      int64     `json:"size"`
	CreatedAt time.Time `json:"createdAt"`
}

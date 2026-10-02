package docker

import (
	"github.com/dapenginfo/server-panel-v4/internal/agent/protocol"
	"regexp"
	"strings"
)

var projectNamePattern = regexp.MustCompile(`^[a-z][a-z0-9-]{0,31}$`)

func validateProjectRequest(r protocol.DockerRequest) error {
	switch r.Action {
	case "project_policy_get":
		return nil
	case "project_policy_set":
		if !r.Confirm || len(r.BrokerPolicy) == 0 || len(r.BrokerPolicy) > 8192 {
			return ErrInvalid
		}
		return nil
	case "project_save", "project_read", "project_exists", "project_validate", "project_up", "project_ps", "project_logs", "project_stop", "project_restart", "project_down", "project_delete", "project_uninstall":
		if !projectNamePattern.MatchString(r.ProjectName) || r.ComposeFile != "" {
			return ErrInvalid
		}
		if r.Action == "project_save" {
			if !r.Confirm || len(r.ComposeContent) == 0 || len(r.ComposeContent) > 32768 || len(r.ProjectFiles) > 16 {
				return ErrInvalid
			}
			total := len(r.ComposeContent)
			for name, content := range r.ProjectFiles {
				if !regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9_.-]{0,63}$`).MatchString(name) || name == "compose.yml" || strings.Contains(name, "..") {
					return ErrInvalid
				}
				total += len(content)
			}
			if total > 45000 {
				return ErrInvalid
			}
		}
		if (r.Action == "project_up" || r.Action == "project_stop" || r.Action == "project_restart" || r.Action == "project_down" || r.Action == "project_delete" || r.Action == "project_uninstall") && !r.Confirm {
			return ErrInvalid
		}
		if r.DeleteData && r.Action != "project_uninstall" {
			return ErrInvalid
		}
		return nil
	default:
		return ErrInvalid
	}
}

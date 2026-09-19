package ai

import (
	"encoding/json"
	"strings"
	"time"
)

// AIContext is the bounded, server-owned envelope sent to the provider. The
// raw page snapshot remains untrusted evidence; identity and host scope are
// explicit fields so downstream prompts cannot silently change them.
type AIContext struct {
	UserID             string    `json:"userId"`
	Role               string    `json:"role"`
	CurrentPage        string    `json:"currentPage"`
	CurrentModule      string    `json:"currentModule"`
	HostID             string    `json:"hostId,omitempty"`
	HostName           string    `json:"hostName,omitempty"`
	HostOS             string    `json:"hostOs,omitempty"`
	HostOnline         *bool     `json:"hostOnline,omitempty"`
	HostCapabilities   []string  `json:"hostCapabilities,omitempty"`
	CurrentTaskID      string    `json:"currentTaskId,omitempty"`
	CurrentAlertID     string    `json:"currentAlertId,omitempty"`
	CurrentAppID       string    `json:"currentAppId,omitempty"`
	CurrentContainerID string    `json:"currentContainerId,omitempty"`
	Route              string    `json:"route"`
	Timestamp          time.Time `json:"timestamp"`
	Evidence           string    `json:"evidence,omitempty"`
}

func newAIContext(userID, role, hostID, page, evidence string, now time.Time) AIContext {
	page = strings.TrimSpace(page)
	value := AIContext{UserID: strings.TrimSpace(userID), Role: strings.TrimSpace(role), CurrentPage: page, CurrentModule: page, HostID: strings.TrimSpace(hostID), Route: page, Timestamp: now.UTC(), Evidence: truncate(evidence, 12000)}
	// The service context callback keeps its transport-neutral text format;
	// extract only stable identity fields into the typed envelope and leave all
	// remaining text as untrusted evidence.
	for _, line := range strings.Split(evidence, "\n") {
		if strings.HasPrefix(strings.TrimSpace(line), "agent:") {
			for _, field := range strings.Fields(line) {
				parts := strings.SplitN(field, "=", 2)
				if len(parts) == 2 && parts[0] == "status" {
					status := strings.EqualFold(strings.TrimSpace(parts[1]), "online")
					value.HostOnline = &status
				}
			}
		}
		for _, field := range strings.Fields(line) {
			parts := strings.SplitN(field, "=", 2)
			if len(parts) != 2 {
				continue
			}
			switch parts[0] {
			case "host":
				value.HostName = strings.TrimSpace(parts[1])
			case "os":
				value.HostOS = strings.TrimSpace(parts[1])
			case "agent":
				status := strings.EqualFold(strings.TrimSpace(parts[1]), "online")
				value.HostOnline = &status
			}
		}
	}
	return value
}

func encodeAIContext(value AIContext) (string, error) {
	data, err := json.Marshal(value)
	if err != nil {
		return "", err
	}
	return string(data), nil
}

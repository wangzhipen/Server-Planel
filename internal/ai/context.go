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
	value := AIContext{UserID: safeContextValue(userID, 128), Role: safeContextValue(role, 64), CurrentPage: safeContextValue(page, 128), CurrentModule: safeContextValue(page, 128), HostID: safeContextValue(hostID, 128), Route: safeContextValue(page, 256), Timestamp: now.UTC(), Evidence: truncate(evidence, 12000)}
	// The service context callback keeps its transport-neutral text format;
	// extract only stable identity fields into the typed envelope and leave all
	// remaining text as untrusted evidence.
	for _, line := range strings.Split(evidence, "\n") {
		line = strings.TrimSpace(line)
		if line == "" {
			continue
		}
		if strings.HasPrefix(strings.TrimSpace(line), "agent:") {
			for _, field := range strings.Fields(line) {
				parts := strings.SplitN(field, "=", 2)
				if len(parts) == 2 && parts[0] == "status" {
					status := strings.EqualFold(strings.TrimSpace(parts[1]), "online")
					value.HostOnline = &status
				}
			}
		}
		if strings.HasPrefix(line, "agent capability:") {
			// Capability names are intentionally treated as a closed, bounded
			// list. They are useful for tool selection but are never copied from
			// arbitrary provider content.
			for _, field := range strings.Fields(strings.TrimPrefix(line, "agent capability:")) {
				parts := strings.SplitN(field, "=", 2)
				if len(parts) != 2 {
					continue
				}
				name, raw := strings.TrimSpace(parts[0]), strings.TrimSpace(parts[1])
				switch name {
				case "remoteDesktopSupported":
					if strings.EqualFold(raw, "true") {
						value.HostCapabilities = appendBoundedCapability(value.HostCapabilities, "remote_desktop")
					}
				case "protocols":
					for _, protocol := range strings.FieldsFunc(raw, func(r rune) bool { return r == '[' || r == ']' || r == ',' || r == '"' }) {
						protocol = safeContextValue(protocol, 32)
						if protocol != "" {
							value.HostCapabilities = appendBoundedCapability(value.HostCapabilities, "remote_desktop:"+protocol)
						}
					}
				}
			}
		}
		for _, field := range strings.Fields(line) {
			parts := strings.SplitN(field, "=", 2)
			if len(parts) != 2 {
				continue
			}
			name, raw := strings.TrimSpace(parts[0]), strings.TrimSpace(parts[1])
			switch name {
			case "host":
				value.HostName = safeContextValue(raw, 160)
			case "os":
				value.HostOS = safeContextValue(raw, 80)
			case "agent":
				status := strings.EqualFold(raw, "online")
				value.HostOnline = &status
			case "currentTaskId", "taskId":
				value.CurrentTaskID = safeContextValue(raw, 128)
			case "currentAlertId", "alertId":
				value.CurrentAlertID = safeContextValue(raw, 128)
			case "currentAppId", "appId", "instanceId":
				value.CurrentAppID = safeContextValue(raw, 128)
			case "currentContainerId", "containerId":
				value.CurrentContainerID = safeContextValue(raw, 160)
			}
		}
	}
	return value
}

func safeContextValue(value string, limit int) string {
	value = strings.TrimSpace(value)
	if limit <= 0 {
		limit = 128
	}
	value = strings.Map(func(r rune) rune {
		if r == '\r' || r == '\n' || r == '\x00' {
			return -1
		}
		return r
	}, value)
	if len(value) > limit {
		value = truncate(value, limit)
	}
	return value
}

func appendBoundedCapability(values []string, capability string) []string {
	capability = safeContextValue(capability, 64)
	if capability == "" || len(values) >= 16 {
		return values
	}
	for _, existing := range values {
		if existing == capability {
			return values
		}
	}
	return append(values, capability)
}

func encodeAIContext(value AIContext) (string, error) {
	data, err := json.Marshal(value)
	if err != nil {
		return "", err
	}
	return string(data), nil
}

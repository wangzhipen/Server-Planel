// Package protocol defines the versioned HTTPS contract between the Go Agent and Panel.
package protocol

import "encoding/json"

const Version = "v4"

type Identity struct {
	Hostname     string `json:"hostname"`
	OS           string `json:"os"`
	OSVersion    string `json:"osVersion"`
	Kernel       string `json:"kernel"`
	Architecture string `json:"architecture"`
}
type Envelope struct {
	ProtocolVersion string `json:"protocolVersion"`
	AgentVersion    string `json:"agentVersion"`
	AgentID         string `json:"agentId"`
	HostID          string `json:"hostId"`
	Timestamp       string `json:"timestamp"`
}
type RegisterRequest struct {
	Envelope          `json:"envelope"`
	RegistrationToken string   `json:"registrationToken"`
	Identity          Identity `json:"identity"`
}
type RegisterResponse struct {
	AgentID    string `json:"agentId"`
	HostID     string `json:"hostId"`
	Credential string `json:"credential"`
}
type HeartbeatRequest struct {
	Envelope `json:"envelope"`
	Identity Identity `json:"identity"`
}
type MetricsRequest struct {
	Envelope `json:"envelope"`
	Sample   json.RawMessage `json:"sample"`
}

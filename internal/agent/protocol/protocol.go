// Package protocol defines the versioned HTTPS contract between the Go Agent and Panel.
package protocol

import "encoding/json"

const Version = "v4"

type Identity struct {
	Hostname      string           `json:"hostname"`
	MachineID     string           `json:"machineId,omitempty"`
	OS            string           `json:"os"`
	OSVersion     string           `json:"osVersion"`
	Kernel        string           `json:"kernel"`
	Architecture  string           `json:"architecture"`
	IPs           []NetworkAddress `json:"ips,omitempty"`
	RemoteDesktop RemoteDesktop    `json:"remoteDesktop,omitempty"`
}
type NetworkAddress struct {
	Interface string `json:"interface"`
	Address   string `json:"address"`
}
type RemoteDesktop struct {
	Supported      bool   `json:"supported"`
	Enabled        bool   `json:"enabled"`
	ServiceRunning bool   `json:"serviceRunning"`
	Listening      bool   `json:"listening"`
	Reason         string `json:"reason,omitempty"`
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

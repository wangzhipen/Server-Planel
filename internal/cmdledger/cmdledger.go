// Package cmdledger is the two-sided command ledger (log audit LA2, design
// section 3.2): the panel notes every changing command it sends to an Agent,
// the Agent notes every one it receives, and the panel reconciles the two.
// Both sides decide "is this a change" with the same Classify, so the two
// books list the same commands.
package cmdledger

import (
	"crypto/hmac"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"strconv"
	"strings"

	"github.com/dapenginfo/server-panel-v4/internal/agent/protocol"
	"github.com/dapenginfo/server-panel-v4/internal/audit"
)

// Tunnel purposes that can carry a change (agentsession purposes).
const (
	PurposeOperations = "operations"
	PurposeFile       = "file"
	PurposeTransfer   = "transfer"
	PurposeDocker     = "docker"
	PurposeSoftware   = "software"
	PurposeDatabase   = "database"
)

// Phases of an Agent ledger entry.
const (
	PhaseReceived = "received"
	PhaseFinished = "finished"
)

// MaxSummary bounds a command summary.
const MaxSummary = 300

// Command is what both books say about one command.
type Command struct {
	Purpose string `json:"purpose"`
	Summary string `json:"summary"`
}

var fileReads = map[string]bool{
	"list": true, "read": true, "stat": true, "search": true, "dirsize": true, "download": true,
	"download.chunk": true, "download.finalize": true, "capabilities": true, "drives": true,
	"clipboard.read": true, "clipboard.write": true, "upload.begin": true, "upload.chunk": true,
	"upload.cancel": true, "open": true, "close": true,
}

var dockerReads = map[string]bool{
	"status": true, "containers": true, "images": true, "volumes": true, "networks": true,
	"network_inspect": true, "logs": true, "inspect": true, "recovery_inspect": true, "events": true, "stats": true,
}

var databaseReads = map[string]bool{
	"list_databases": true, "list_users": true, "status": true, "size": true,
	"redis_status": true, "postgres_status": true,
}

// operationReads are operations that only read (area → actions).
var operationReads = map[string]map[string]bool{
	"overview":  {"get": true},
	"services":  {"list": true, "status": true, "logs": true},
	"processes": {"list": true},
	"ports":     {"list": true},
	"network":   {"status": true, "interfaces": true, "routes": true, "dns": true, "ports": true, "connections": true, "ping": true, "traceroute": true},
	"firewall":  {"status": true, "list": true},
	"cron":      {"list": true},
	"website":   {"list": true, "status": true},
	"logs":      {"list": true, "read": true, "tail": true},
	"market":    {"status": true, "list": true, "log": true},
	"database":  {"list": true, "status": true},
	"desktop":   {"status": true, "list": true},
}

// Classify reports whether a data frame of a purpose carries a change, and
// what it was, redacted. Anything it cannot read as a known read-only
// request counts as a change: the ledger errs towards listing too much.
func Classify(purpose string, payload []byte) (Command, bool) {
	if len(payload) == 0 {
		return Command{}, false
	}
	switch purpose {
	case PurposeOperations:
		var request protocol.OperationRequest
		if json.Unmarshal(payload, &request) != nil {
			return Command{}, false
		}
		area := strings.ToLower(strings.TrimSpace(request.Area))
		action := strings.ToLower(strings.TrimSpace(request.Action))
		if area == "" || operationReads[area][action] {
			return Command{}, false
		}
		if area == "exec" {
			return command(purpose, "exec "+action+": "+request.Command), true
		}
		return command(purpose, join(area, action, request.Name, request.User, request.Domain, request.Scope)), true
	case PurposeFile, PurposeTransfer:
		var request protocol.FileRequest
		if json.Unmarshal(payload, &request) != nil {
			return Command{}, false
		}
		action := strings.ToLower(strings.TrimSpace(request.Action))
		if action == "" || fileReads[action] {
			return Command{}, false
		}
		summary := join("file", action, request.Path)
		if request.Target != "" {
			summary += " → " + request.Target
		}
		return command(PurposeFile, summary), true
	case PurposeDocker:
		var request protocol.DockerRequest
		if json.Unmarshal(payload, &request) != nil {
			return Command{}, false
		}
		action := strings.ToLower(strings.TrimSpace(request.Action))
		if action == "" || dockerReads[action] {
			return Command{}, false
		}
		return command(purpose, join("docker", action, firstOf(request.ContainerName, request.ContainerID), request.ImageRef)), true
	case PurposeSoftware:
		var request protocol.SoftwareRequest
		if json.Unmarshal(payload, &request) != nil {
			return Command{}, false
		}
		operation := strings.ToLower(strings.TrimSpace(request.Operation))
		if operation == "" || operation == "inventory" || operation == "preflight" {
			return Command{}, false
		}
		return command(purpose, join("software", operation, request.Software, request.Version)), true
	case PurposeDatabase:
		var request protocol.DatabaseRequest
		if json.Unmarshal(payload, &request) != nil {
			return Command{}, false
		}
		action := strings.ToLower(strings.TrimSpace(request.Action))
		if action == "" || databaseReads[action] {
			return Command{}, false
		}
		return command(purpose, join("database", action, request.Engine, request.Database, request.User)), true
	}
	return Command{}, false
}

func command(purpose, summary string) Command {
	return Command{Purpose: purpose, Summary: Clip(audit.Redact(strings.TrimSpace(summary)))}
}

// Clip bounds a summary on a rune boundary.
func Clip(value string) string {
	runes := []rune(value)
	if len(runes) > MaxSummary {
		return string(runes[:MaxSummary]) + "…"
	}
	return value
}

func join(parts ...string) string {
	out := make([]string, 0, len(parts))
	for _, part := range parts {
		if part = strings.TrimSpace(part); part != "" {
			out = append(out, part)
		}
	}
	return strings.Join(out, " ")
}

func firstOf(values ...string) string {
	for _, value := range values {
		if strings.TrimSpace(value) != "" {
			return value
		}
	}
	return ""
}

// Key is the ledger's signing key: the SHA-256 of the Agent's credential.
// The Agent derives it from its credential; the panel holds the same digest
// (it stores no credential), so it can check the Agent's chain.
func Key(credential string) []byte {
	sum := sha256.Sum256([]byte(credential))
	return sum[:]
}

// Entry is one line of the Agent's ledger.
type Entry struct {
	Seq       int64  `json:"seq"`
	CommandID string `json:"commandId"`
	TraceID   string `json:"traceId,omitempty"`
	Purpose   string `json:"purpose"`
	Summary   string `json:"summary,omitempty"`
	Phase     string `json:"phase"`
	Outcome   string `json:"outcome,omitempty"`
	At        string `json:"at"`
	Prev      string `json:"prev"`
	Hash      string `json:"hash"`
}

// Sign computes an entry's hash over every field but Hash.
func Sign(key []byte, entry Entry) string {
	mac := hmac.New(sha256.New, key)
	for _, part := range []string{
		strconv.FormatInt(entry.Seq, 10), entry.CommandID, entry.TraceID, entry.Purpose,
		entry.Summary, entry.Phase, entry.Outcome, entry.At, entry.Prev,
	} {
		mac.Write([]byte(part))
		mac.Write([]byte{0})
	}
	return hex.EncodeToString(mac.Sum(nil))
}

// Fields are an entry as log event fields (it travels as an "agent_command"
// event); FromFields reads them back.
func (e Entry) Fields() map[string]string {
	return map[string]string{
		"ledgerSeq": strconv.FormatInt(e.Seq, 10), "commandId": e.CommandID, "traceId": e.TraceID, "purpose": e.Purpose,
		"phase": e.Phase, "outcome": e.Outcome, "at": e.At, "prev": e.Prev, "hash": e.Hash,
	}
}

// FromFields rebuilds an entry from event fields and the event's message
// (the summary).
func FromFields(fields map[string]string, summary string) Entry {
	seq, err := strconv.ParseInt(fields["ledgerSeq"], 10, 64)
	if err != nil {
		seq = -1
	}
	return Entry{Seq: seq, CommandID: fields["commandId"], TraceID: fields["traceId"], Purpose: fields["purpose"], Summary: summary,
		Phase: fields["phase"], Outcome: fields["outcome"], At: fields["at"], Prev: fields["prev"], Hash: fields["hash"]}
}

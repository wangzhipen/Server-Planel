// Package logaudit stores the security-relevant events Agents ship from
// their hosts (log audit design, docs/log-audit-design-2026-11-17.md): logins,
// privilege use, account changes, container operations, cleared logs. Each
// host's events form a hash chain, so an edited, inserted or deleted record
// shows; gaps in an Agent's sequence are recorded as events of their own.
package logaudit

import "time"

// Kinds the panel knows. Agents may only send these; anything else is
// refused, so a compromised Agent can't invent categories the UI trusts.
const (
	KindLoginSuccess     = "login_success"
	KindLoginFailure     = "login_failure"
	KindPrivilege        = "privilege"
	KindAccountCreated   = "account_created"
	KindAccountDeleted   = "account_deleted"
	KindAccountChanged   = "account_changed"
	KindGroupChanged     = "group_changed"
	KindServiceInstalled = "service_installed"
	KindTaskCreated      = "task_created"
	KindPackageChanged   = "package_changed"
	KindLogCleared       = "log_cleared"
	KindContainerExec    = "container_exec"
	KindContainer        = "container_lifecycle"
	KindVolumeRemoved    = "volume_removed"
	KindImageRemoved     = "image_removed"
	KindAgentStart       = "agent_start"
	KindAgentStop        = "agent_stop"
	KindClockJump        = "clock_jump"
	// Kubernetes API Server audit (LA6), from a k3s server's Agent.
	KindK8sWrite      = "k8s_write"
	KindK8sDelete     = "k8s_delete"
	KindK8sSecretRead = "k8s_secret_read"
	KindK8sRBAC       = "k8s_rbac"
	KindK8sExec       = "k8s_exec"
	// Written by the panel, never accepted from an Agent.
	KindLogGap      = "log_gap"
	KindSourceReset = "log_source_reset"
	// KindIntegrity is a change the integrity check found (LA4).
	KindIntegrity = "integrity_change"
	// KindBulkDelete is a bulk delete in a guarded directory (LA8).
	KindBulkDelete = "bulk_delete"
	// KindDBDrop is a DROP or TRUNCATE in a database, KindDBBulkDelete a
	// DELETE without a WHERE clause or of many rows (LA8b).
	KindDBDrop       = "db_drop"
	KindDBBulkDelete = "db_bulk_delete"
)

var agentKinds = map[string]bool{
	KindLoginSuccess: true, KindLoginFailure: true, KindPrivilege: true,
	KindAccountCreated: true, KindAccountDeleted: true, KindAccountChanged: true, KindGroupChanged: true,
	KindServiceInstalled: true, KindTaskCreated: true, KindPackageChanged: true, KindLogCleared: true,
	KindContainerExec: true, KindContainer: true, KindVolumeRemoved: true, KindImageRemoved: true,
	KindAgentStart: true, KindAgentStop: true, KindClockJump: true, KindAgentCommand: true,
	KindK8sWrite: true, KindK8sDelete: true, KindK8sSecretRead: true, KindK8sRBAC: true, KindK8sExec: true,
}

// Kinds lists every kind, for filters.
func Kinds() []string {
	return []string{KindLoginSuccess, KindLoginFailure, KindPrivilege, KindAccountCreated, KindAccountDeleted, KindAccountChanged, KindGroupChanged, KindServiceInstalled, KindTaskCreated, KindPackageChanged, KindLogCleared, KindContainerExec, KindContainer, KindVolumeRemoved, KindImageRemoved, KindAgentStart, KindAgentStop, KindClockJump, KindLogGap, KindSourceReset, KindAgentCommand, KindLedgerCheck, KindRoutineCommands, KindIntegrity, KindK8sWrite, KindK8sDelete, KindK8sSecretRead, KindK8sRBAC, KindK8sExec, KindBulkDelete, KindDBDrop, KindDBBulkDelete}
}

// Sources an Agent may ship from.
var agentSources = map[string]bool{"auth": true, "journald": true, "file": true, "winevent": true, "docker": true, "agent": true, "packages": true, SourceK8sAudit: true}

// SourceK8sAudit is a k3s server's API Server audit log (LA6).
const SourceK8sAudit = "k8s-audit"

// K8sKind reports whether kind is a Kubernetes API audit kind.
func K8sKind(kind string) bool {
	switch kind {
	case KindK8sWrite, KindK8sDelete, KindK8sSecretRead, KindK8sRBAC, KindK8sExec:
		return true
	}
	return false
}

// K8sOutside reports whether a Kubernetes audit event was made outside the
// panel (kubectl, CI, another tool), not through its service account.
func K8sOutside(kind string, fields map[string]string) bool {
	return K8sKind(kind) && fields["via"] == "outside"
}

const (
	SeverityInfo     = "info"
	SeverityNotice   = "notice"
	SeverityWarning  = "warning"
	SeverityCritical = "critical"
)

// Event is one stored event. Seq is the Agent's sequence within its source;
// ChainSeq is the event's place in its host's hash chain.
type Event struct {
	ID           string            `json:"id"`
	HostID       string            `json:"hostId"`
	Source       string            `json:"source"`
	Seq          int64             `json:"seq"`
	ChainSeq     int64             `json:"chainSeq"`
	Kind         string            `json:"kind"`
	Severity     string            `json:"severity"`
	Actor        string            `json:"actor,omitempty"`
	Origin       string            `json:"origin,omitempty"`
	Target       string            `json:"target,omitempty"`
	Outcome      string            `json:"outcome,omitempty"`
	Message      string            `json:"message,omitempty"`
	Fields       map[string]string `json:"fields,omitempty"`
	TraceID      string            `json:"traceId,omitempty"`
	At           time.Time         `json:"at"`
	ReceivedAt   time.Time         `json:"receivedAt"`
	ClockSuspect bool              `json:"clockSuspect,omitempty"`
	PrevHash     string            `json:"-"`
	Hash         string            `json:"-"`
}

// Filter narrows a listing. HostIDs, when set, limits it to those hosts (the
// hosts a member may see); an empty HostIDs with Restricted means none.
type Filter struct {
	HostID     string
	HostIDs    []string
	Restricted bool
	Kinds      []string
	Outcome    string
	Query      string
	// TraceID keeps events of one panel request (their own trace or their
	// attribution); AttributedTo those attributed to a panel user.
	TraceID      string
	AttributedTo string
	ExcludeKinds []string
	From, To     time.Time
	Limit        int
	Offset       int
}

// Source is the panel's view of one Agent log source.
type Source struct {
	HostID      string    `json:"hostId"`
	Source      string    `json:"source"`
	Epoch       string    `json:"epoch"`
	LastSeq     int64     `json:"lastSeq"`
	LastAt      time.Time `json:"lastAt"`
	ReceivedAt  time.Time `json:"receivedAt"`
	Mode        string    `json:"mode,omitempty"`
	BufferBytes int64     `json:"bufferBytes"`
	Dropped     int64     `json:"dropped"`
	Gaps        int64     `json:"gaps"`
	Error       string    `json:"error,omitempty"`
}

// Count is a value and how often it occurred.
type Count struct {
	Value string `json:"value"`
	Count int    `json:"count"`
}

// Summary is a host's "logins and audit" card.
type Summary struct {
	Since          time.Time `json:"since"`
	LoginSuccess   int       `json:"loginSuccess"`
	LoginFailure   int       `json:"loginFailure"`
	Privilege      int       `json:"privilege"`
	AccountChanges int       `json:"accountChanges"`
	Containers     int       `json:"containers"`
	Gaps           int       `json:"gaps"`
	FailedOrigins  []Count   `json:"failedOrigins"`
	Recent         []Event   `json:"recent"`
	Sources        []Source  `json:"sources"`
	Chain          Verify    `json:"chain"`
}

// Verify is the result of checking one host's chain.
type Verify struct {
	Checked   int    `json:"checked"`
	Intact    bool   `json:"intact"`
	BrokenAt  int64  `json:"brokenAt,omitempty"`
	BrokenID  string `json:"brokenId,omitempty"`
	Problem   string `json:"problem,omitempty"`
	AnchorSeq int64  `json:"anchorSeq,omitempty"`
	HeadSeq   int64  `json:"headSeq,omitempty"`
	// Archived is how many of the checked records were in archived segments.
	Archived int `json:"archived,omitempty"`
}

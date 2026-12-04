// Package protocol defines the versioned HTTP/WS contract between the Go Agent and Panel.
package protocol

import "encoding/json"

const Version = "v8"

const (
	TransferOpen     = "transfer_open"
	TransferChunk    = "transfer_chunk"
	TransferAck      = "transfer_ack"
	TransferCancel   = "transfer_cancel"
	TransferResume   = "transfer_resume"
	TransferComplete = "transfer_complete"
	TransferError    = "transfer_error"
)

type Identity struct {
	Hostname      string           `json:"hostname"`
	MachineID     string           `json:"machineId,omitempty"`
	OS            string           `json:"os"`
	OSVersion     string           `json:"osVersion"`
	Kernel        string           `json:"kernel"`
	Architecture  string           `json:"architecture"`
	IPs           []NetworkAddress `json:"ips,omitempty"`
	RemoteDesktop RemoteDesktop    `json:"remoteDesktop,omitempty"`
	Capabilities  []string         `json:"capabilities,omitempty"`
}
type NetworkAddress struct {
	Interface string `json:"interface"`
	Address   string `json:"address"`
}
type RemoteDesktop struct {
	Supported          bool                       `json:"supported"`
	Enabled            bool                       `json:"enabled"`
	ServiceRunning     bool                       `json:"serviceRunning"`
	Listening          bool                       `json:"listening"`
	PreferredProtocol  string                     `json:"preferredProtocol,omitempty"`
	AvailableProtocols []string                   `json:"availableProtocols,omitempty"`
	ProvisionState     string                     `json:"provisionState,omitempty"`
	ManagedByPanel     bool                       `json:"managedByPanel,omitempty"`
	Reason             string                     `json:"reason,omitempty"`
	RDP                *DesktopProtocolCapability `json:"rdp,omitempty"`
	VNC                *DesktopProtocolCapability `json:"vnc,omitempty"`
}

// DesktopProtocolCapability is the agent's bounded, local observation for one
// remote desktop protocol. It intentionally contains no credentials or target
// addresses; the panel derives the loopback target from the reported port.
type DesktopProtocolCapability struct {
	Supported      bool   `json:"supported"`
	Enabled        bool   `json:"enabled"`
	ServiceRunning bool   `json:"serviceRunning"`
	Listener       bool   `json:"listener"`
	Installed      bool   `json:"installed"`
	Running        bool   `json:"running"`
	Port           int    `json:"port,omitempty"`
	Provider       string `json:"provider,omitempty"`
	Reason         string `json:"reason,omitempty"`
}

// FileRequest is a capability-scoped file operation carried only inside an
// authenticated purpose=file or purpose=transfer tunnel session.
type FileRequest struct {
	Action           string          `json:"action"`
	Path             string          `json:"path,omitempty"`
	Target           string          `json:"target,omitempty"`
	Offset           int64           `json:"offset,omitempty"`
	Length           int64           `json:"length,omitempty"`
	Size             int64           `json:"size,omitempty"`
	Checksum         string          `json:"checksum,omitempty"`
	Sequence         uint64          `json:"sequence,omitempty"`
	Final            bool            `json:"final,omitempty"`
	Data             json.RawMessage `json:"data,omitempty"`
	ExpectedRevision string          `json:"expectedRevision,omitempty"`
	Mode             string          `json:"mode,omitempty"`
	// Paths lists the sources of "archive.create".
	Paths []string `json:"paths,omitempty"`
	// Staged uploads write a hidden file next to the target and move it into
	// place on finalize, so an interrupted upload never leaves a cut-off file
	// under the real name. Resume continues that hidden file from its current
	// size (the reply's offset); Overwrite lets finalize replace an existing
	// file. Older Agents ignore all three and write the target directly.
	Staged    bool `json:"staged,omitempty"`
	Resume    bool `json:"resume,omitempty"`
	Overwrite bool `json:"overwrite,omitempty"`
	// Limit makes "download" stop after about this many bytes with a
	// "download.segment" frame, so the reader asks for the next part when it
	// is ready instead of the whole file filling the tunnel. Older Agents
	// ignore it and send the whole file.
	Limit int64 `json:"limit,omitempty"`
}

type FileEntry struct {
	Name       string `json:"name,omitempty"`
	Path       string `json:"path,omitempty"`
	Directory  bool   `json:"directory"`
	Size       int64  `json:"size"`
	ModifiedAt string `json:"modifiedAt,omitempty"`
	Mode       string `json:"mode,omitempty"`
	// Symlink marks a symbolic link; Target is what it points to. A link to a
	// directory is also Directory, so it opens like one.
	Symlink bool   `json:"symlink,omitempty"`
	Target  string `json:"target,omitempty"`
}

// OperationRequest is a closed command vocabulary for Host Operations. It is
// intentionally structured so neither a browser nor a Panel handler can send
// an arbitrary system command to an Agent.
type OperationRequest struct {
	Area     string `json:"area"`
	Action   string `json:"action"`
	Name     string `json:"name,omitempty"`
	PID      int    `json:"pid,omitempty"`
	Confirm  bool   `json:"confirm,omitempty"`
	Schedule string `json:"schedule,omitempty"`
	Command  string `json:"command,omitempty"`
	Scope    string `json:"scope,omitempty"`
	User     string `json:"user,omitempty"`
	Domain   string `json:"domain,omitempty"`
	Root     string `json:"root,omitempty"`
	Proxy    string `json:"proxy,omitempty"`
	Port     int    `json:"port,omitempty"`
	// Market jobs: app version, job id and the log offset for status reads.
	Version string `json:"version,omitempty"`
	Job     string `json:"job,omitempty"`
	Offset  int64  `json:"offset,omitempty"`
	// Secret carries a password for desktop-account actions only; the Agent
	// hands it to the command through the environment, never its arguments.
	Secret string `json:"secret,omitempty"`
	// TimeoutSeconds bounds an "exec" script (default 60, at most 600).
	TimeoutSeconds int `json:"timeoutSeconds,omitempty"`
	// Env carries allowlisted secret environment variables (such as
	// REDISCLI_AUTH, MYSQL_PWD, PGPASSWORD) for "exec" commands so credentials
	// are injected via process env and never appear in shell arguments.
	Env map[string]string `json:"env,omitempty"`
	// Website only: the site kind on create/update ("static", "proxy",
	// "php") and the access rules of "access" (IP allowlist, Basic Auth
	// user with an apr1 hash made by the panel, requests per second).
	Kind      string   `json:"kind,omitempty"`
	Allow     []string `json:"allow,omitempty"`
	AuthUser  string   `json:"authUser,omitempty"`
	AuthHash  string   `json:"authHash,omitempty"`
	RateLimit int      `json:"rateLimit,omitempty"`
}

type OperationResponse struct {
	Success   bool           `json:"success"`
	Area      string         `json:"area"`
	Action    string         `json:"action"`
	Output    string         `json:"output,omitempty"`
	Processes []ProcessEntry `json:"processes,omitempty"`
	Ports     []PortEntry    `json:"ports,omitempty"`
	Error     string         `json:"error,omitempty"`
	// ExitCode is the script's exit status for "exec" operations.
	ExitCode int `json:"exitCode,omitempty"`
	// Identity says which account ran an "exec" command: "root", or "agent"
	// when the host has no root broker running.
	Identity string `json:"identity,omitempty"`
}

// ProcessEntry is the transport-neutral process shape shared by Direct SSH
// and Agent operations. Unknown OS fields remain empty instead of being
// guessed from presentation text.
type ProcessEntry struct {
	PID            int     `json:"pid"`
	User           string  `json:"user,omitempty"`
	Name           string  `json:"name,omitempty"`
	Command        string  `json:"command,omitempty"`
	CPUPercent     float64 `json:"cpuPercent,omitempty"`
	MemoryPercent  float64 `json:"memoryPercent,omitempty"`
	StartTime      string  `json:"startTime,omitempty"`
	ElapsedSeconds int64   `json:"elapsedSeconds,omitempty"`
}

// PortEntry is the normalized listener/connection shape. It deliberately
// carries protocol and endpoint fields so React never has to parse ss output.
type PortEntry struct {
	Protocol      string `json:"protocol"`
	LocalAddress  string `json:"localAddress,omitempty"`
	LocalPort     int    `json:"localPort,omitempty"`
	State         string `json:"state,omitempty"`
	PID           int    `json:"pid,omitempty"`
	Process       string `json:"process,omitempty"`
	User          string `json:"user,omitempty"`
	RemoteAddress string `json:"remoteAddress,omitempty"`
	RemotePort    int    `json:"remotePort,omitempty"`
}

// SoftwareRequest is a closed, catalog-derived deployment request. The Agent
// validates the identifiers again; the Panel never sends a shell command.
type SoftwareRequest struct {
	Operation string `json:"operation"`
	Software  string `json:"softwareId"`
	Version   string `json:"version"`
	TargetDir string `json:"targetDir,omitempty"`
}

type SoftwareResponse struct {
	Success   bool   `json:"success"`
	Operation string `json:"operation"`
	Software  string `json:"softwareId"`
	Output    string `json:"output,omitempty"`
	Error     string `json:"error,omitempty"`
	Installed bool   `json:"installed,omitempty"`
	Version   string `json:"version,omitempty"`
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
	AgentID         string `json:"agentId"`
	HostID          string `json:"hostId"`
	Credential      string `json:"credential"`
	RelayCredential string `json:"relayCredential,omitempty"`
}
type HeartbeatRequest struct {
	Envelope `json:"envelope"`
	Identity Identity `json:"identity"`
	// Tunnel is how the Agent's tunnel stands and why it last dropped, so a
	// diagnosis can say it after the Agent goes quiet. Older Agents omit it.
	Tunnel *TunnelReport `json:"tunnel,omitempty"`
}

// TunnelReport is the Agent's own view of its tunnel.
type TunnelReport struct {
	Status    string `json:"status"`
	LastError string `json:"lastError,omitempty"`
}
type MetricsRequest struct {
	Envelope `json:"envelope"`
	Sample   json.RawMessage `json:"sample"`
}

// InventoryItem is a generic, bounded key/value record. Keeping the wire
// contract extensible lets new Linux facts ship without changing the schema.
type InventoryItem struct {
	Category string `json:"category"`
	Key      string `json:"key"`
	Value    string `json:"value"`
}

type InventoryRequest struct {
	Envelope  `json:"envelope"`
	Inventory []InventoryItem `json:"inventory"`
}

type InventoryResponse struct {
	Success   bool            `json:"success"`
	Accepted  int             `json:"accepted,omitempty"`
	Inventory []InventoryItem `json:"inventory,omitempty"`
	Error     string          `json:"error,omitempty"`
}

// LogEvent is one host event the Agent ships to the panel (log audit LA1).
// Seq increases by one per source within an epoch, so the panel can tell a
// missing event from a retry. Message and every field are redacted on the
// host before they leave it.
type LogEvent struct {
	Source   string            `json:"source"`
	Seq      int64             `json:"seq"`
	Time     string            `json:"time"`
	Kind     string            `json:"kind"`
	Severity string            `json:"severity,omitempty"`
	Actor    string            `json:"actor,omitempty"`
	Origin   string            `json:"origin,omitempty"`
	Target   string            `json:"target,omitempty"`
	Outcome  string            `json:"outcome,omitempty"`
	Message  string            `json:"message,omitempty"`
	Fields   map[string]string `json:"fields,omitempty"`
}

// LogSourceState is how one Agent log source is doing. Epoch changes when
// the Agent loses its sequence state (reinstall, deleted state file), so the
// panel restarts its count instead of reporting a gap.
type LogSourceState struct {
	Source      string `json:"source"`
	Epoch       string `json:"epoch"`
	Mode        string `json:"mode,omitempty"`
	BufferBytes int64  `json:"bufferBytes,omitempty"`
	Dropped     int64  `json:"dropped,omitempty"`
	Error       string `json:"error,omitempty"`
}

type LogsRequest struct {
	Envelope `json:"envelope"`
	Sources  []LogSourceState `json:"sources"`
	Events   []LogEvent       `json:"events"`
}

// LogsResponse names, per source, the highest sequence the panel has stored;
// the Agent drops everything up to it from its buffer.
type LogsResponse struct {
	Success  bool             `json:"success"`
	Accepted map[string]int64 `json:"accepted,omitempty"`
	Error    string           `json:"error,omitempty"`
	// Collect, on /agent/v8/oplogs only, is the full list of operational log
	// sources this host should ship (log audit LA3); empty means none.
	Collect []OpsLogSource `json:"collect,omitempty"`
}

// OpsLogSource is one operational log the panel asks an Agent to ship: a
// systemd unit, a log file, a container, or a web server access log.
type OpsLogSource struct {
	Kind   string `json:"kind"`
	Target string `json:"target"`
}

// Source is the name the Agent ships the source under.
func (s OpsLogSource) Source() string { return s.Kind + ":" + s.Target }

// InventoryCommand is sent over a purpose-bound tunnel to request a fresh
// Agent-owned snapshot. It contains no command or target path.
type InventoryCommand struct {
	Action string `json:"action"`
}

// DockerRequest is a closed, structured Docker vocabulary. Container IDs and
// compose paths are validated by both Panel and Agent; no shell text crosses
// the tunnel.
type DockerRequest struct {
	Action      string `json:"action"`
	ContainerID string `json:"containerId,omitempty"`
	// Create uses a closed profile (acceptance, managed or custom), never a
	// general Docker option bag.
	ContainerName  string   `json:"containerName,omitempty"`
	ImageRef       string   `json:"imageRef,omitempty"`
	CommandProfile string   `json:"commandProfile,omitempty"`
	CPUMilli       int      `json:"cpuMilli,omitempty"`
	MemoryMiB      int      `json:"memoryMiB,omitempty"`
	Command        []string `json:"command,omitempty"`
	Ports          []string `json:"ports,omitempty"`
	DataTarget     string   `json:"dataTarget,omitempty"`
	// Env, Binds and RestartPolicy belong to the "custom" create profile
	// (docker.ValidateCustomCreate): system directories, the Docker socket,
	// privilege, devices and host namespaces still cannot cross.
	Env            []string          `json:"env,omitempty"`
	Binds          []string          `json:"binds,omitempty"`
	RestartPolicy  string            `json:"restartPolicy,omitempty"`
	ImageID        string            `json:"imageId,omitempty"`
	VolumeName     string            `json:"volumeName,omitempty"`
	NetworkID      string            `json:"networkId,omitempty"`
	NetworkName    string            `json:"networkName,omitempty"`
	NetworkDriver  string            `json:"networkDriver,omitempty"`
	ComposeFile    string            `json:"composeFile,omitempty"`
	ProjectName    string            `json:"projectName,omitempty"`
	ProjectOwner   string            `json:"projectOwner,omitempty"`
	DeleteData     bool              `json:"deleteData,omitempty"`
	ComposeContent string            `json:"composeContent,omitempty"`
	ProjectFiles   map[string]string `json:"projectFiles,omitempty"`
	BrokerPolicy   string            `json:"brokerPolicy,omitempty"`
	HealthURL      string            `json:"healthUrl,omitempty"`
	HealthMethod   string            `json:"healthMethod,omitempty"`
	ExpectedStatus int               `json:"expectedStatus,omitempty"`
	HealthTimeout  int               `json:"healthTimeout,omitempty"`
	Tail           int               `json:"tail,omitempty"`
	Confirm        bool              `json:"confirm,omitempty"`
	// Mirrors replaces the Docker daemon's registry-mirrors list
	// (registry_mirrors_set). Restart restarts the daemon when a reload
	// does not apply them.
	Mirrors []string `json:"mirrors,omitempty"`
	Restart bool     `json:"restart,omitempty"`
	// EventsSince and EventsUntil bound the read-only "events" action (log
	// audit): Unix seconds, at most a day apart.
	EventsSince int64 `json:"eventsSince,omitempty"`
	EventsUntil int64 `json:"eventsUntil,omitempty"`
}

type DockerStatus struct {
	Installed         bool   `json:"installed"`
	Version           string `json:"version,omitempty"`
	Running           bool   `json:"running"`
	ComposeVersion    string `json:"composeVersion,omitempty"`
	ManagedWriteReady bool   `json:"managedWriteReady,omitempty"`
}

type DockerContainer struct {
	ContainerID string `json:"containerId"`
	Name        string `json:"name"`
	Image       string `json:"image"`
	Status      string `json:"status"`
	Managed     bool   `json:"managed,omitempty"`
	Ports       string `json:"ports,omitempty"`
	CreatedAt   string `json:"createdAt,omitempty"`
	// StartedAt and FinishedAt come from docker inspect (RFC 3339, UTC);
	// empty when the container never ran or never stopped.
	StartedAt  string `json:"startedAt,omitempty"`
	FinishedAt string `json:"finishedAt,omitempty"`
}

type DockerImage struct {
	ImageID    string `json:"imageId"`
	Repository string `json:"repository"`
	Tag        string `json:"tag"`
	Size       string `json:"size,omitempty"`
	CreatedAt  string `json:"createdAt,omitempty"`
}

type DockerVolume struct {
	Name       string `json:"name"`
	Driver     string `json:"driver,omitempty"`
	Mountpoint string `json:"mountpoint,omitempty"`
}

type DockerNetwork struct {
	NetworkID  string   `json:"networkId"`
	Name       string   `json:"name"`
	Driver     string   `json:"driver,omitempty"`
	Scope      string   `json:"scope,omitempty"`
	Containers []string `json:"containers,omitempty"`
}

type DockerResponse struct {
	Success    bool              `json:"success"`
	Status     DockerStatus      `json:"status,omitempty"`
	StatusCode int               `json:"statusCode,omitempty"`
	Containers []DockerContainer `json:"containers,omitempty"`
	Images     []DockerImage     `json:"images,omitempty"`
	Volumes    []DockerVolume    `json:"volumes,omitempty"`
	Networks   []DockerNetwork   `json:"networks,omitempty"`
	Logs       []string          `json:"logs,omitempty"`
	Output     string            `json:"output,omitempty"`
	Error      string            `json:"error,omitempty"`
	// Mirrors are the configured registry mirrors (daemon.json) and
	// ActiveMirrors those the running daemon reports.
	Mirrors         []string `json:"mirrors,omitempty"`
	ActiveMirrors   []string `json:"activeMirrors,omitempty"`
	RestartRequired bool     `json:"restartRequired,omitempty"`
}

// DatabaseRequest is a closed, structured MySQL/MariaDB/PostgreSQL management protocol.
// Passwords are transient wire fields only; callers must never persist or log
// them. Identifiers and backup paths are validated by both Panel and Agent.
type DatabaseRequest struct {
	Action          string `json:"action"`
	Engine          string `json:"engine"`
	Port            int    `json:"port,omitempty"`
	AdminUsername   string `json:"adminUsername,omitempty"`
	AdminPassword   string `json:"adminPassword,omitempty"`
	Database        string `json:"database,omitempty"`
	RestoreDatabase string `json:"restoreDatabase,omitempty"`
	User            string `json:"user,omitempty"`
	Permission      string `json:"permission,omitempty"`
	Password        string `json:"password,omitempty"`
	BackupPath      string `json:"backupPath,omitempty"`
	ExpectedSHA256  string `json:"expectedSha256,omitempty"`
	// Target is the table name or thread id of an operations action.
	Target      string             `json:"target,omitempty"`
	Confirm     bool               `json:"confirm,omitempty"`
	Table       string             `json:"table,omitempty"`
	TableSearch string             `json:"tableSearch,omitempty"`
	TableMatch  string             `json:"tableMatch,omitempty"`
	Limit       int                `json:"limit,omitempty"`
	Offset      int                `json:"offset,omitempty"`
	Filters     map[string]*string `json:"filters,omitempty"`
	Values      map[string]*string `json:"values,omitempty"`
	Key         map[string]*string `json:"key,omitempty"`
	Original    map[string]*string `json:"original,omitempty"`
	// SQL is the SQL editor's one statement; ReadOnly runs it in a
	// read-only session.
	SQL      string `json:"sql,omitempty"`
	ReadOnly bool   `json:"readOnly,omitempty"`
}

type DatabaseColumn struct {
	Name          string `json:"name"`
	Type          string `json:"type"`
	Nullable      bool   `json:"nullable"`
	Primary       bool   `json:"primary"`
	Generated     bool   `json:"generated"`
	AutoIncrement bool   `json:"autoIncrement"`
	HasDefault    bool   `json:"hasDefault"`
}

type DatabaseEntry struct {
	Name string `json:"name"`
}

type DatabaseUser struct {
	Name string `json:"name"`
	Host string `json:"host,omitempty"`
}

type DatabasePermission struct {
	Name string `json:"name"`
}

type DatabaseResponse struct {
	Success      bool                 `json:"success"`
	Version      string               `json:"version,omitempty"`
	Databases    []DatabaseEntry      `json:"databases,omitempty"`
	Users        []DatabaseUser       `json:"users,omitempty"`
	Permissions  []DatabasePermission `json:"permissions,omitempty"`
	Output       string               `json:"output,omitempty"`
	Rows         [][]string           `json:"rows,omitempty"`
	Tables       []string             `json:"tables,omitempty"`
	Columns      []DatabaseColumn     `json:"columns,omitempty"`
	Records      [][]*string          `json:"records,omitempty"`
	HasMore      bool                 `json:"hasMore,omitempty"`
	Total        int                  `json:"total,omitempty"`
	AffectedRows int                  `json:"affectedRows,omitempty"`
	InsertID     string               `json:"insertId,omitempty"`
	Error        string               `json:"error,omitempty"`
}

// TunnelFrame is the single authenticated transport envelope shared by Agent
// shell, file, transfer, and remote-desktop operations. Targets are never
// supplied by a browser: the Panel creates purpose-bound session IDs first.
type TunnelFrame struct {
	Type        string          `json:"type"`
	SessionID   string          `json:"sessionId,omitempty"`
	RequestID   string          `json:"requestId,omitempty"`
	Generation  uint64          `json:"generation,omitempty"`
	ChannelType string          `json:"channelType,omitempty"`
	Purpose     string          `json:"purpose,omitempty"`
	Sequence    uint64          `json:"sequence,omitempty"`
	Payload     json.RawMessage `json:"payload,omitempty"`
	Binary      []byte          `json:"binary,omitempty"`
	Error       string          `json:"error,omitempty"`
	// CommandID names a changing command in the two-sided command ledger
	// (internal/cmdledger); the Agent notes it in its own ledger.
	CommandID string `json:"commandId,omitempty"`
}

// BlackboxRequest is the Agent's black box check-in (O2), every 20 seconds:
// one sealed segment when it has one (Segment is a blackbox.Segment), and
// how many wait.
type BlackboxRequest struct {
	Envelope `json:"envelope"`
	Segment  json.RawMessage `json:"segment,omitempty"`
	Sealed   int             `json:"sealed"`
	Pending  int             `json:"pending"`
	Interval int             `json:"interval"`
}

// BlackboxResponse says whether the segment was kept and hands the Agent
// the seal requests waiting for it.
type BlackboxResponse struct {
	Success bool `json:"success"`
	// Stored: the segment was kept; Rejected: it is invalid and must not be
	// sent again. Neither: try again later.
	Stored   bool                  `json:"stored,omitempty"`
	Rejected bool                  `json:"rejected,omitempty"`
	Requests []BlackboxSealRequest `json:"requests,omitempty"`
	Error    string                `json:"error,omitempty"`
}

// BlackboxSealRequest asks the Agent to seal the window around At (RFC 3339).
type BlackboxSealRequest struct {
	Reason string `json:"reason"`
	Detail string `json:"detail,omitempty"`
	At     string `json:"at"`
}

// Package deletion builds the deletion card (log audit design LA8, 10.5):
// for a delete the panel saw — a bulk delete in a guarded directory, a K8s
// object deleted, a container or volume removed, a delete made in the
// panel — who most likely did it, ranked by how strong the evidence is,
// what evidence is missing and how to get it, and every way back sorted by
// how much data each loses.
package deletion

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"path"
	"sort"
	"strconv"
	"strings"
	"time"

	"github.com/dapenginfo/server-panel-v4/internal/audit"
	"github.com/dapenginfo/server-panel-v4/internal/guard"
	"github.com/dapenginfo/server-panel-v4/internal/logaudit"
	"github.com/dapenginfo/server-panel-v4/internal/recovery"
)

// Evidence strengths.
const (
	Certain = "certain" // the panel's audit trail, auditd, the K8s audit log
	Likely  = "likely"  // logins, terminal sessions, scheduled tasks in the window
	Weak    = "clue"    // shell history (no time, may be edited)
)

// Subject kinds.
const (
	SubjectBulk      = "bulk_delete"
	SubjectK8s       = "k8s_delete"
	SubjectContainer = "container"
	SubjectVolume    = "volume"
	SubjectPanel     = "panel"
	// SubjectDB is a DROP, TRUNCATE or mass DELETE in a database.
	SubjectDB = "db_delete"
)

// Candidate kinds.
const (
	FromRecycle = "recycle"
	FromGuard   = "guard"
	FromExport  = "k8s_export"
	FromBackup  = "backup"
	// FromPITR restores the database as it was just before the delete.
	FromPITR = "pitr"
)

var (
	ErrNotFound = errors.New("the delete was not found")
	ErrInvalid  = errors.New("invalid deletion card request")
)

// Subject is the delete the card is about.
type Subject struct {
	Kind    string    `json:"kind"`
	HostID  string    `json:"hostId,omitempty"`
	Host    string    `json:"host,omitempty"`
	Target  string    `json:"target"`
	At      time.Time `json:"at"`
	Since   time.Time `json:"since,omitempty"`
	Files   int64     `json:"files,omitempty"`
	Bytes   int64     `json:"bytes,omitempty"`
	Sample  []string  `json:"sample,omitempty"`
	Actor   string    `json:"actor,omitempty"`
	EventID string    `json:"eventId,omitempty"`
	// ClusterID / Namespace / Resource / Name for a K8s delete.
	ClusterID string `json:"clusterId,omitempty"`
	Namespace string `json:"namespace,omitempty"`
	Resource  string `json:"resource,omitempty"`
	Name      string `json:"name,omitempty"`
	// Engine / Database / Table / Statement / Rows for a database delete;
	// Drop is a DROP or TRUNCATE.
	Engine    string `json:"engine,omitempty"`
	Database  string `json:"database,omitempty"`
	Table     string `json:"table,omitempty"`
	Statement string `json:"statement,omitempty"`
	Rows      int64  `json:"rows,omitempty"`
	Drop      bool   `json:"drop,omitempty"`
}

// Clue is one piece of evidence about who deleted.
type Clue struct {
	Strength string `json:"strength"`
	// Source: panel, auditd, k8s_audit, session, login, privilege, task,
	// panel_activity, history.
	Source string            `json:"source"`
	Who    string            `json:"who,omitempty"`
	At     time.Time         `json:"at,omitempty"`
	Params map[string]string `json:"params,omitempty"`
	// Link opens the evidence (a recording, an event).
	Link string `json:"link,omitempty"`
}

// Missing is evidence the card could not have, and how to get it.
type Missing struct {
	// Code: auditd_off, auditd_failed, no_log_audit.
	Code   string `json:"code"`
	Detail string `json:"detail,omitempty"`
}

// Candidate is one way back.
type Candidate struct {
	ID    string    `json:"id"`
	Kind  string    `json:"kind"`
	Label string    `json:"label"`
	At    time.Time `json:"at"`
	// LossSeconds is how much newer data it does not have (0: nothing).
	LossSeconds     int64 `json:"lossSeconds"`
	Size            int64 `json:"size,omitempty"`
	Files           int64 `json:"files,omitempty"`
	EstimateSeconds int64 `json:"estimateSeconds"`
	// PointID is the recycle bin point to restore; Keep means the card must
	// first make it one (POST keep with ID).
	PointID string `json:"pointId,omitempty"`
	Keep    bool   `json:"keep,omitempty"`
	// Link opens it elsewhere (a backup in the backup center).
	Link string `json:"link,omitempty"`
	// Engine and Database name the database a point-in-time restore
	// brings back (into a new database).
	Engine   string `json:"engine,omitempty"`
	Database string `json:"database,omitempty"`
}

// Card is the deletion card.
type Card struct {
	Subject     Subject     `json:"subject"`
	Attribution []Clue      `json:"attribution"`
	Missing     []Missing   `json:"missing"`
	Candidates  []Candidate `json:"candidates"`
}

// Backup is a scheduled backup of a host.
type Backup struct {
	ID    string
	Label string
	At    time.Time
	Size  int64
}

// Export is a K8s hourly export.
type Export struct {
	ID        string
	ClusterID string
	Namespace string
	At        time.Time
	Objects   int
	Size      int64
}

// Deps are what the card reads. Any may be nil.
type Deps struct {
	Event        func(ctx context.Context, id string) (logaudit.Event, bool, error)
	Attributions func(ctx context.Context, ids []string) (map[string]logaudit.Attribution, error)
	Evidence     func(ctx context.Context, hostID string, from, to time.Time) ([]logaudit.Event, map[string]logaudit.Attribution, error)
	PanelAudit   func(ctx context.Context, hostID string, from, to time.Time) ([]audit.Event, error)
	Points       func(ctx context.Context, hostID string) ([]recovery.Point, error)
	GuardHost    func(ctx context.Context, hostID string) (guard.Host, bool)
	Snapshots    func(ctx context.Context, hostID, dir string) ([]guard.Snapshot, error)
	History      func(ctx context.Context, hostID, target string) []HistoryLine
	ExportBefore func(ctx context.Context, hostID, namespace string, at time.Time) (Export, bool)
	// PITR reports whether a point-in-time restore of a database to at
	// is possible.
	PITR     func(ctx context.Context, hostID, engine, database string, at time.Time) bool
	Backups  func(ctx context.Context, hostID string, before time.Time) []Backup
	HostName func(ctx context.Context, hostID string) string
	// LogAudit reports whether a host's Agent ships audit events.
	LogAudit func(ctx context.Context, hostID string) bool
	Now      func() time.Time
}

// HistoryLine is a shell history line that names the target.
type HistoryLine struct {
	User string
	Line string
}

// Request names the delete: a host event, or a delete made in the panel.
type Request struct {
	EventID string
	HostID  string
	Target  string
	At      time.Time
	Actor   string
	Action  string
}

// Build makes the card.
func Build(ctx context.Context, deps Deps, request Request) (Card, error) {
	subject, event, err := subjectFor(ctx, deps, request)
	if err != nil {
		return Card{}, err
	}
	if deps.HostName != nil && subject.HostID != "" {
		subject.Host = deps.HostName(ctx, subject.HostID)
	}
	card := Card{Subject: subject, Attribution: []Clue{}, Missing: []Missing{}, Candidates: []Candidate{}}
	card.Attribution, card.Missing = attribute(ctx, deps, subject, event, request)
	card.Candidates = candidates(ctx, deps, subject)
	return card, nil
}

func subjectFor(ctx context.Context, deps Deps, request Request) (Subject, *logaudit.Event, error) {
	if request.EventID == "" {
		if request.HostID == "" || request.Target == "" || request.At.IsZero() {
			return Subject{}, nil, ErrInvalid
		}
		return Subject{Kind: SubjectPanel, HostID: request.HostID, Target: request.Target, At: request.At, Actor: request.Actor}, nil, nil
	}
	if deps.Event == nil {
		return Subject{}, nil, ErrNotFound
	}
	event, found, err := deps.Event(ctx, request.EventID)
	if err != nil {
		return Subject{}, nil, err
	}
	if !found {
		return Subject{}, nil, ErrNotFound
	}
	subject := Subject{HostID: event.HostID, Target: event.Target, At: event.At, Actor: event.Actor, EventID: event.ID}
	switch event.Kind {
	case logaudit.KindBulkDelete:
		subject.Kind = SubjectBulk
		subject.Files, _ = strconv.ParseInt(event.Fields["files"], 10, 64)
		subject.Bytes, _ = strconv.ParseInt(event.Fields["bytes"], 10, 64)
		subject.Since, _ = time.Parse(time.RFC3339, event.Fields["since"])
		if sample := event.Fields["sample"]; sample != "" {
			subject.Sample = strings.Split(sample, "\n")
		}
	case logaudit.KindK8sDelete:
		subject.Kind = SubjectK8s
		parts := strings.Split(event.Target, "/")
		switch len(parts) {
		case 3:
			subject.Namespace, subject.Resource, subject.Name = parts[0], parts[1], parts[2]
		case 2:
			subject.Resource, subject.Name = parts[0], parts[1]
			if subject.Resource == "namespaces" {
				subject.Namespace = subject.Name
			}
		}
		subject.Resource = firstNonEmpty(event.Fields["resource"], subject.Resource)
		subject.Namespace = firstNonEmpty(event.Fields["namespace"], subject.Namespace)
		subject.Name = firstNonEmpty(event.Fields["name"], subject.Name)
		if subject.Resource == "namespaces" && subject.Namespace == "" {
			subject.Namespace = subject.Name
		}
	case logaudit.KindDBDrop, logaudit.KindDBBulkDelete:
		subject.Kind = SubjectDB
		subject.Engine, subject.Database, subject.Table = event.Fields["engine"], event.Fields["database"], event.Fields["table"]
		subject.Statement = event.Fields["statement"]
		subject.Rows, _ = strconv.ParseInt(event.Fields["rows"], 10, 64)
		subject.Drop = event.Kind == logaudit.KindDBDrop
		subject.Since, _ = time.Parse(time.RFC3339, event.Fields["since"])
	case logaudit.KindVolumeRemoved:
		subject.Kind = SubjectVolume
	case logaudit.KindContainer:
		if action := event.Fields["action"]; action != "destroy" && action != "remove" && action != "delete" {
			return Subject{}, nil, fmt.Errorf("%w: not a delete", ErrInvalid)
		}
		subject.Kind = SubjectContainer
	default:
		return Subject{}, nil, fmt.Errorf("%w: not a delete", ErrInvalid)
	}
	return subject, &event, nil
}

// window is the time the delete happened in: since the previous check for
// a bulk delete, a few minutes before otherwise.
func window(subject Subject) (time.Time, time.Time) {
	from := subject.At.Add(-15 * time.Minute)
	if !subject.Since.IsZero() && subject.Since.Before(subject.At) {
		from = subject.Since.Add(-10 * time.Minute)
	}
	return from, subject.At.Add(time.Minute)
}

func attribute(ctx context.Context, deps Deps, subject Subject, event *logaudit.Event, request Request) ([]Clue, []Missing) {
	clues, missing := []Clue{}, []Missing{}
	// Certain: what recorded the delete itself.
	switch subject.Kind {
	case SubjectPanel:
		clues = append(clues, Clue{Strength: Certain, Source: "panel", Who: request.Actor, At: subject.At, Params: map[string]string{"action": request.Action}})
	case SubjectBulk:
		var actors []guard.Actor
		_ = json.Unmarshal([]byte(event.Fields["actors"]), &actors)
		for _, actor := range actors {
			clues = append(clues, Clue{Strength: Certain, Source: "auditd", Who: actor.Auid, At: subject.At, Params: map[string]string{"uid": actor.UID, "comm": actor.Comm, "exe": actor.Exe, "count": strconv.Itoa(actor.Count)}})
		}
		host, found := guard.Host{}, false
		if deps.GuardHost != nil {
			host, found = deps.GuardHost(ctx, subject.HostID)
		}
		switch {
		case !found || !host.Auditd:
			missing = append(missing, Missing{Code: "auditd_off"})
		case host.AuditdError != "":
			missing = append(missing, Missing{Code: "auditd_failed", Detail: host.AuditdError})
		}
	case SubjectK8s:
		params := map[string]string{"verb": event.Fields["verb"], "via": event.Fields["via"], "origin": event.Origin}
		source := "k8s_audit"
		if event.Fields["via"] == "panel" {
			source = "panel"
		}
		clues = append(clues, Clue{Strength: Certain, Source: source, Who: event.Actor, At: event.At, Params: params})
	case SubjectDB:
		params := map[string]string{"client": event.Fields["client"], "statement": subject.Statement, "thread": event.Fields["thread"]}
		switch {
		case event.Actor != "" && event.Fields["session"] != "true":
			clues = append(clues, Clue{Strength: Certain, Source: "db_log", Who: event.Actor, At: event.At, Params: params})
		case event.Actor != "":
			clues = append(clues, Clue{Strength: Likely, Source: "db_session", Who: event.Actor, At: event.At, Params: params})
		}
		if event.Actor == "" || event.Fields["session"] == "true" {
			missing = append(missing, Missing{Code: "db_no_account", Detail: subject.Engine})
		}
	case SubjectContainer, SubjectVolume:
		if deps.Attributions != nil {
			if items, err := deps.Attributions(ctx, []string{event.ID}); err == nil {
				if item, ok := items[event.ID]; ok && item.Kind != logaudit.AttrOutside {
					clues = append(clues, attributionClue(Certain, item, *event))
				}
			}
		}
	}
	if subject.HostID == "" {
		return clues, missing
	}
	if deps.LogAudit != nil && !deps.LogAudit(ctx, subject.HostID) {
		missing = append(missing, Missing{Code: "no_log_audit"})
	}
	from, to := window(subject)
	// Likely: who was on the host then.
	if deps.Evidence != nil {
		events, attributions, err := deps.Evidence(ctx, subject.HostID, from, to)
		if err == nil {
			seen := map[string]bool{}
			for _, item := range events {
				if event != nil && item.ID == event.ID {
					continue
				}
				var clue Clue
				switch item.Kind {
				case logaudit.KindLoginSuccess:
					clue = Clue{Strength: Likely, Source: "login", Who: item.Actor, At: item.At, Params: map[string]string{"origin": item.Origin}}
				case logaudit.KindPrivilege:
					clue = Clue{Strength: Likely, Source: "privilege", Who: item.Actor, At: item.At, Params: map[string]string{"target": item.Target}}
				case logaudit.KindTaskCreated, logaudit.KindServiceInstalled:
					clue = Clue{Strength: Likely, Source: "task", Who: item.Actor, At: item.At, Params: map[string]string{"target": item.Target}}
				default:
					continue
				}
				if attribution, ok := attributions[item.ID]; ok && attribution.Kind == logaudit.AttrSession {
					clue = attributionClue(Likely, attribution, item)
				}
				key := clue.Source + "|" + clue.Who + "|" + clue.Params["origin"] + clue.Link
				if seen[key] {
					continue
				}
				seen[key] = true
				clues = append(clues, clue)
			}
		}
	}
	if deps.PanelAudit != nil {
		if events, err := deps.PanelAudit(ctx, subject.HostID, from, to); err == nil {
			seen := map[string]bool{}
			for _, item := range events {
				if item.Username == "" || item.Username == "system" || seen[item.Username+"|"+item.Action] {
					continue
				}
				seen[item.Username+"|"+item.Action] = true
				clues = append(clues, Clue{Strength: Likely, Source: "panel_activity", Who: item.Username, At: item.CreatedAt, Params: map[string]string{"action": item.Action, "target": item.Target}})
				if len(seen) >= 10 {
					break
				}
			}
		}
	}
	// Clue: shell history naming the target.
	if deps.History != nil && (subject.Kind == SubjectBulk || subject.Kind == SubjectPanel) {
		for _, line := range deps.History(ctx, subject.HostID, subject.Target) {
			clues = append(clues, Clue{Strength: Weak, Source: "history", Who: line.User, Params: map[string]string{"line": audit.Redact(line.Line)}})
		}
	}
	rank := map[string]int{Certain: 0, Likely: 1, Weak: 2}
	sort.SliceStable(clues, func(i, j int) bool { return rank[clues[i].Strength] < rank[clues[j].Strength] })
	return clues, missing
}

func attributionClue(strength string, item logaudit.Attribution, event logaudit.Event) Clue {
	clue := Clue{Strength: strength, Source: item.Kind, Who: firstNonEmpty(item.UserID, event.Actor), At: event.At, Params: map[string]string{"actor": event.Actor}}
	if item.Kind == logaudit.AttrPanel {
		clue.Source = "panel"
	}
	return clue
}

// Throughputs for the estimates (conservative).
const (
	hostCopyRate = 80 << 20
	backupRate   = 30 << 20
)

func candidates(ctx context.Context, deps Deps, subject Subject) []Candidate {
	out := []Candidate{}
	pinned := map[string]bool{}
	if deps.Points != nil {
		points, err := deps.Points(ctx, subject.HostID)
		if err == nil {
			for _, point := range points {
				if point.State != recovery.StateKept || !relates(point, subject) {
					continue
				}
				candidate := Candidate{ID: "point:" + point.ID, Kind: FromRecycle, Label: point.Label, At: point.CreatedAt, Size: point.Size, Files: int64(point.Manifest.Files), PointID: point.ID, EstimateSeconds: estimate(point.Size, hostCopyRate, 5)}
				if point.Kind == recovery.KindGuard {
					candidate.Kind = FromGuard
					if at, ok := guard.ParseStamp(point.Meta["stamp"]); ok {
						candidate.At = at
						candidate.LossSeconds = loss(at, subject.At)
					}
					pinned[point.Meta["dir"]+"|"+point.Meta["stamp"]] = true
				}
				if point.Kind == recovery.KindK8s {
					candidate.EstimateSeconds = 10 + int64(point.Manifest.Items)/2
				}
				out = append(out, candidate)
			}
		}
	}
	if subject.Kind == SubjectBulk && deps.Snapshots != nil {
		if snapshots, err := deps.Snapshots(ctx, subject.HostID, subject.Target); err == nil {
			added := 0
			for _, snapshot := range snapshots { // newest first
				if !snapshot.At.Before(subject.At) || pinned[snapshot.Path+"|"+snapshot.Stamp] {
					continue
				}
				out = append(out, Candidate{ID: "guard:" + snapshot.Stamp, Kind: FromGuard, Label: snapshot.Path, At: snapshot.At, LossSeconds: loss(snapshot.At, subject.At), Size: snapshot.Bytes, Files: snapshot.Files, Keep: true, EstimateSeconds: estimate(snapshot.Bytes, hostCopyRate, 5)})
				if added++; added >= 3 {
					break
				}
			}
		}
	}
	if subject.Kind == SubjectK8s && subject.Namespace != "" && deps.ExportBefore != nil {
		if export, ok := deps.ExportBefore(ctx, subject.HostID, subject.Namespace, subject.At); ok {
			out = append(out, Candidate{ID: "export:" + export.ID, Kind: FromExport, Label: export.Namespace, At: export.At, LossSeconds: loss(export.At, subject.At), Size: export.Size, Files: int64(export.Objects), Keep: true, EstimateSeconds: 10 + int64(export.Objects)/2})
		}
	}
	if subject.Kind == SubjectDB && subject.Database != "" && deps.PITR != nil {
		at := subject.At.Add(-time.Second)
		if !subject.Since.IsZero() && subject.Since.Before(subject.At) {
			at = subject.Since.Add(-time.Second)
		}
		if deps.PITR(ctx, subject.HostID, subject.Engine, subject.Database, at) {
			out = append(out, Candidate{ID: "pitr:" + subject.Engine + ":" + subject.Database, Kind: FromPITR, Label: subject.Database, At: at, EstimateSeconds: 120, Engine: subject.Engine, Database: subject.Database})
		}
	}
	if deps.Backups != nil && subject.HostID != "" {
		for i, backup := range deps.Backups(ctx, subject.HostID, subject.At) {
			if i >= 2 {
				break
			}
			out = append(out, Candidate{ID: "backup:" + backup.ID, Kind: FromBackup, Label: backup.Label, At: backup.At, LossSeconds: loss(backup.At, subject.At), Size: backup.Size, EstimateSeconds: estimate(backup.Size, backupRate, 30), Link: "/backups/artifacts"})
		}
	}
	sort.SliceStable(out, func(i, j int) bool {
		if out[i].LossSeconds != out[j].LossSeconds {
			return out[i].LossSeconds < out[j].LossSeconds
		}
		return out[i].EstimateSeconds < out[j].EstimateSeconds
	})
	return out
}

// relates reports whether a recycle bin point holds what the delete took:
// the same path, one inside it or around it, kept near the time.
func relates(point recovery.Point, subject Subject) bool {
	near := point.CreatedAt.After(subject.At.Add(-6*time.Hour)) && point.CreatedAt.Before(subject.At.Add(6*time.Hour))
	if point.Kind == recovery.KindGuard {
		return subject.Kind == SubjectBulk && point.Meta["dir"] == subject.Target
	}
	if !near {
		return false
	}
	object, target := point.Object, subject.Target
	switch subject.Kind {
	case SubjectK8s:
		return point.Kind == recovery.KindK8s && subject.Name != "" && strings.Contains(object, subject.Name)
	case SubjectVolume:
		return point.Kind == recovery.KindVolume && object == target
	case SubjectDB:
		return point.Kind == recovery.KindDatabase && object == subject.Database
	case SubjectContainer:
		return (point.Kind == recovery.KindContainer || point.Kind == recovery.KindCompose) && (object == target || strings.TrimPrefix(target, "/") == object)
	}
	if object == "" || target == "" {
		return false
	}
	if object == target || strings.HasPrefix(object, strings.TrimRight(target, "/")+"/") || strings.HasPrefix(target, strings.TrimRight(object, "/")+"/") {
		return true
	}
	return path.Base(object) == path.Base(target) && point.Kind != recovery.KindFile
}

func loss(from, to time.Time) int64 {
	if !to.After(from) {
		return 0
	}
	return int64(to.Sub(from) / time.Second)
}

func estimate(size int64, rate int64, base int64) int64 {
	if size <= 0 {
		return base
	}
	return base + size/rate
}

func firstNonEmpty(values ...string) string {
	for _, value := range values {
		if value != "" {
			return value
		}
	}
	return ""
}

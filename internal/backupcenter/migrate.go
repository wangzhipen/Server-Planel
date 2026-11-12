package backupcenter

import (
	"context"
	"fmt"
	"io"
	"os"
	"path"
	"path/filepath"
	"sort"
	"strconv"
	"strings"

	"github.com/dapenginfo/server-panel-v4/internal/audit"
	"github.com/dapenginfo/server-panel-v4/internal/hosts"
	"github.com/google/uuid"
)

// Moving a whole host: the newest backup of everything a host had (its
// configuration, databases, site and app directories) restored onto another
// host, in an order that makes sense. Each backup is re-pointed at the new
// host as a separate archive record that shares the file through a hard
// link, so restoring or deleting it never touches the original backup.

// HostFacts is what the wizard needs to know about a host before moving
// anything onto it.
type HostFacts struct {
	Name      string   `json:"name"`
	OS        string   `json:"os"`
	Family    string   `json:"family,omitempty"` // debian | rhel | suse | alpine | arch | windows
	Online    bool     `json:"online"`
	FreeBytes int64    `json:"freeBytes"`
	Tools     []string `json:"tools"` // of tar, mysql, psql, pg_restore
	Error     string   `json:"error,omitempty"`
}

// MigrationCheck is one precondition of a move.
type MigrationCheck struct {
	Name   string `json:"name"`
	OK     bool   `json:"ok"`
	Block  bool   `json:"block"` // failing it stops the move
	Detail string `json:"detail,omitempty"`
}

// MigrationItem is one backup to bring over.
type MigrationItem struct {
	Step       int       `json:"step"`
	Kind       string    `json:"kind"` // application | config | database | files
	ArtifactID string    `json:"artifactId"`
	Name       string    `json:"name"`
	Source     Source    `json:"source"`
	Size       int64     `json:"size"`
	CreatedAt  string    `json:"createdAt"`
	Verified   bool      `json:"verified"`
	Action     string    `json:"action"` // restore | stage | manual
	TargetPath string    `json:"targetPath,omitempty"`
	Database   string    `json:"database,omitempty"`
	Problems   []string  `json:"problems"`
	Ready      bool      `json:"ready"`
	Migrated   *Artifact `json:"migrated,omitempty"`
}

// MigrationPlan lists what moving a host would do.
type MigrationPlan struct {
	SourceHostID string           `json:"sourceHostId"`
	TargetHostID string           `json:"targetHostId"`
	Source       HostFacts        `json:"source"`
	Target       HostFacts        `json:"target"`
	Checks       []MigrationCheck `json:"checks"`
	Items        []MigrationItem  `json:"items"`
	TotalBytes   int64            `json:"totalBytes"`
	StageDir     string           `json:"stageDir"`
	CanStart     bool             `json:"canStart"`
	FollowUp     []string         `json:"followUp"`
}

const (
	metaMigratedFrom = "migratedFrom"
	metaMigratedHost = "migratedFromHost"
	metaMigratedTo   = "migratedTo"
)

// migrationKey groups the backups of one resource: the newest one wins.
func migrationKey(source Source) string {
	switch source.Kind {
	case SourceDatabase:
		return "db\x00" + source.Engine + "\x00" + source.Database
	case SourceApplication:
		return "app\x00" + source.ApplicationInstanceID
	}
	return "files\x00" + path.Clean(source.Path)
}

func isConfigSource(source Source) bool {
	return source.Kind == SourceFiles && (strings.HasPrefix(source.ID, "host-config-") || path.Clean(source.Path) == "/etc")
}

func artifactHost(item Artifact) string {
	if host := strings.TrimSpace(item.Source.HostID); host != "" {
		return host
	}
	return strings.TrimSpace(item.HostID)
}

// MigrationPlanForActor lists the newest backup of every resource on the
// source host and checks the target can take them.
func (s *Service) MigrationPlanForActor(ctx context.Context, actor hosts.User, sourceHostID, targetHostID string) (MigrationPlan, error) {
	sourceHostID, targetHostID = strings.TrimSpace(sourceHostID), strings.TrimSpace(targetHostID)
	if !actorCanWrite(actor) {
		return MigrationPlan{}, ErrRestoreNotAllowed
	}
	if sourceHostID == "" || targetHostID == "" {
		return MigrationPlan{}, fmt.Errorf("%w: choose the old and the new host", ErrInvalid)
	}
	if sourceHostID == targetHostID {
		return MigrationPlan{}, fmt.Errorf("%w: the new host must be a different host", ErrInvalid)
	}
	for _, id := range []string{sourceHostID, targetHostID} {
		if err := s.authorizeSource(actor, Source{HostID: id}); err != nil {
			return MigrationPlan{}, err
		}
	}
	artifacts, err := s.ListArtifactsForActor(ctx, actor, ArtifactFilter{Limit: 5000})
	if err != nil {
		return MigrationPlan{}, err
	}
	plan := MigrationPlan{SourceHostID: sourceHostID, TargetHostID: targetHostID, Checks: []MigrationCheck{}, Items: []MigrationItem{}, FollowUp: []string{}}
	plan.StageDir = "/root/sp-migrate-" + s.now().Format("20060102")
	newest := map[string]Artifact{}
	for _, item := range artifacts {
		if item.State != ArtifactSucceeded || artifactHost(item) != sourceHostID || item.Metadata[metaMigratedFrom] != "" {
			continue
		}
		if item.Source.Kind != SourceFiles && item.Source.Kind != SourceDatabase && item.Source.Kind != SourceApplication {
			continue
		}
		key := migrationKey(item.Source)
		if current, ok := newest[key]; !ok || item.CreatedAt.After(current.CreatedAt) {
			newest[key] = item
		}
	}
	// Existing moves of these backups to this host are picked up again.
	migrated := map[string]Artifact{}
	for _, item := range artifacts {
		if item.Metadata[metaMigratedTo] == targetHostID && item.Metadata[metaMigratedFrom] != "" {
			migrated[item.Metadata[metaMigratedFrom]] = item
		}
	}
	if s.ProbeHost != nil {
		plan.Source, _ = s.ProbeHost(ctx, actor, sourceHostID, false)
		plan.Target, err = s.ProbeHost(ctx, actor, targetHostID, true)
		if err != nil && plan.Target.Error == "" {
			plan.Target.Error = safeError(err)
		}
	}
	needsDatabase := map[string]bool{}
	for _, item := range newest {
		entry := MigrationItem{ArtifactID: item.ID, Name: item.Name, Source: item.Source, Size: item.Size, CreatedAt: item.CreatedAt.UTC().Format("2006-01-02T15:04:05Z"), Verified: item.Verification == VerificationVerified, Problems: []string{}}
		if clone, ok := migrated[item.ID]; ok {
			value := clone
			entry.Migrated = &value
		}
		switch {
		case item.Source.Kind == SourceApplication:
			entry.Step, entry.Kind, entry.Action = 1, "application", "manual"
			entry.Problems = append(entry.Problems, "reinstall_app")
		case isConfigSource(item.Source):
			entry.Step, entry.Kind, entry.Action = 2, "config", "stage"
			entry.TargetPath = plan.StageDir
		case item.Source.Kind == SourceDatabase:
			entry.Step, entry.Kind, entry.Action = 3, "database", "restore"
			entry.Database = item.Source.Database
			needsDatabase[item.Source.Engine] = true
			if s.DatabaseConnection == nil {
				entry.Problems = append(entry.Problems, "connections_unavailable")
			} else if _, _, ok := s.DatabaseConnection(ctx, actor, targetHostID, item.Source.Engine); !ok && entry.Migrated == nil {
				entry.Problems = append(entry.Problems, "no_connection")
			}
		default:
			entry.Step, entry.Kind, entry.Action = 4, "files", "restore"
			entry.TargetPath = path.Dir(path.Clean(item.Source.Path))
		}
		if !entry.Verified {
			entry.Problems = append(entry.Problems, "unverified")
		}
		entry.Ready = entry.Action != "manual" && (len(entry.Problems) == 0 || (len(entry.Problems) == 1 && !entry.Verified))
		if entry.Action != "manual" {
			plan.TotalBytes += item.Size
		}
		plan.Items = append(plan.Items, entry)
	}
	sort.SliceStable(plan.Items, func(i, j int) bool {
		if plan.Items[i].Step != plan.Items[j].Step {
			return plan.Items[i].Step < plan.Items[j].Step
		}
		return plan.Items[i].Name < plan.Items[j].Name
	})

	// Preconditions.
	add := func(name string, ok, block bool, detail string) {
		plan.Checks = append(plan.Checks, MigrationCheck{Name: name, OK: ok, Block: block && !ok, Detail: detail})
	}
	add("has_backups", len(plan.Items) > 0, true, "")
	if s.ProbeHost == nil {
		add("target_online", false, true, "probe_unavailable")
	} else {
		add("target_online", plan.Target.Online, true, plan.Target.Error)
		if plan.Target.Online {
			windows := plan.Target.Family == "windows" || strings.Contains(strings.ToLower(plan.Target.OS), "windows")
			add("target_linux", !windows, true, plan.Target.OS)
			same := plan.Source.Family == "" || plan.Target.Family == "" || plan.Source.Family == plan.Target.Family
			add("same_family", same, false, strings.TrimSpace(plan.Source.Family+" → "+plan.Target.Family))
			// Archives expand; ask for twice their size.
			enough := plan.Target.FreeBytes == 0 || plan.Target.FreeBytes >= plan.TotalBytes*2
			add("disk_space", enough, false, strconv.FormatInt(plan.Target.FreeBytes, 10)+"/"+strconv.FormatInt(plan.TotalBytes*2, 10))
			tools := map[string]bool{}
			for _, tool := range plan.Target.Tools {
				tools[tool] = true
			}
			add("tar", tools["tar"], true, "")
			if needsDatabase["mysql"] {
				add("mysql_client", tools["mysql"], false, "")
			}
			if needsDatabase["postgresql"] {
				add("postgres_client", tools["psql"] || tools["pg_restore"], false, "")
			}
		}
	}
	plan.CanStart = len(plan.Items) > 0
	for _, check := range plan.Checks {
		if check.Block {
			plan.CanStart = false
		}
	}
	// What the wizard leaves to the user, shown after the restores.
	plan.FollowUp = append(plan.FollowUp, "config", "sites", "cron", "retire")
	return plan, nil
}

// MigrateArtifact re-points one backup at the new host. The new record
// shares the archive through a hard link (a copy when linking is not
// possible), so the original backup is never changed or deleted with it.
// Databases take the connection saved for the new host.
func (s *Service) MigrateArtifact(ctx context.Context, actor hosts.User, artifactID, targetHostID string) (Artifact, error) {
	targetHostID = strings.TrimSpace(targetHostID)
	if !actorCanWrite(actor) {
		return Artifact{}, ErrRestoreNotAllowed
	}
	item, err := s.Repository.GetArtifact(ctx, artifactID)
	if err != nil {
		return Artifact{}, err
	}
	if err := s.authorizeArtifact(actor, item); err != nil {
		return Artifact{}, err
	}
	if err := s.authorizeSource(actor, Source{HostID: targetHostID}); err != nil || targetHostID == "" {
		return Artifact{}, ErrRestoreNotAllowed
	}
	if item.State != ArtifactSucceeded || item.Metadata[metaMigratedFrom] != "" {
		return Artifact{}, fmt.Errorf("%w: only a finished original backup can be moved", ErrInvalid)
	}
	if artifactHost(item) == "" || artifactHost(item) == targetHostID {
		return Artifact{}, fmt.Errorf("%w: the backup must come from another host", ErrInvalid)
	}
	if item.Source.Kind != SourceFiles && item.Source.Kind != SourceDatabase {
		return Artifact{}, fmt.Errorf("%w: applications are reinstalled on the new host first", ErrInvalid)
	}
	existing, err := s.ListArtifactsForActor(ctx, actor, ArtifactFilter{Limit: 5000})
	if err != nil {
		return Artifact{}, err
	}
	for _, other := range existing {
		if other.Metadata[metaMigratedFrom] == item.ID && other.Metadata[metaMigratedTo] == targetHostID {
			return other, nil
		}
	}
	source := item.Source
	source.HostID = targetHostID
	source.ID = "migrated-" + item.ID
	if source.Kind == SourceDatabase {
		if s.DatabaseConnection == nil {
			return Artifact{}, ErrUnavailable
		}
		credential, port, ok := s.DatabaseConnection(ctx, actor, targetHostID, source.Engine)
		if !ok {
			return Artifact{}, fmt.Errorf("%w: save the %s connection of the new host on the Databases page first", ErrInvalid, source.Engine)
		}
		source.CredentialID = credential
		if port > 0 {
			source.Port = port
		}
	}
	storage, err := s.storage(ctx, item.StorageID)
	if err != nil {
		return Artifact{}, err
	}
	original := filepath.Clean(item.Path)
	if !withinPath(filepath.Clean(storage.Root), original) {
		return Artifact{}, ErrUnsafePath
	}
	if err := rejectSymlinkAncestors(original); err != nil {
		return Artifact{}, err
	}
	id := uuid.NewString()
	linked := filepath.Join(filepath.Dir(original), "migrate-"+id[:8]+"-"+filepath.Base(original))
	if err := linkOrCopy(original, linked); err != nil {
		return Artifact{}, err
	}
	clone := item
	clone.ID = id
	clone.Source = source
	clone.HostID = targetHostID
	clone.PolicyID = ""
	clone.Path = linked
	clone.ExpiresAt = nil
	clone.Locked, clone.LockOwner, clone.LockAcquiredAt = false, "", nil
	clone.Metadata = map[string]string{}
	for key, value := range item.Metadata {
		clone.Metadata[key] = value
	}
	clone.Metadata[metaMigratedFrom] = item.ID
	clone.Metadata[metaMigratedHost] = artifactHost(item)
	clone.Metadata[metaMigratedTo] = targetHostID
	if err := s.Repository.SaveArtifact(ctx, clone); err != nil {
		_ = os.Remove(linked)
		return Artifact{}, err
	}
	audit.RecordBestEffort(ctx, s.Audit, audit.Event{UserID: actor.ID, Role: actor.Role, Action: "backups.migrate", HostID: targetHostID, Target: clone.ID, Outcome: "success", Message: "from " + item.ID + " on " + artifactHost(item)})
	return clone, nil
}

func linkOrCopy(from, to string) error {
	if err := os.Link(from, to); err == nil {
		return nil
	}
	in, err := os.Open(from)
	if err != nil {
		return err
	}
	defer in.Close()
	out, err := os.OpenFile(to, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0o600)
	if err != nil {
		return err
	}
	if _, err := io.Copy(out, in); err != nil {
		out.Close()
		_ = os.Remove(to)
		return err
	}
	return out.Close()
}

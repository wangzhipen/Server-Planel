package web

import (
	"context"
	"encoding/json"
	"fmt"
	"log"
	"path"
	"sort"
	"strconv"
	"strings"
	"time"

	"github.com/dapenginfo/server-panel-v4/internal/audit"
	"github.com/dapenginfo/server-panel-v4/internal/backupcenter"
	"github.com/dapenginfo/server-panel-v4/internal/deletion"
	"github.com/dapenginfo/server-panel-v4/internal/guard"
	"github.com/dapenginfo/server-panel-v4/internal/hosts"
	"github.com/dapenginfo/server-panel-v4/internal/k8s"
	"github.com/dapenginfo/server-panel-v4/internal/logaudit"
	"github.com/dapenginfo/server-panel-v4/internal/market"
	"github.com/dapenginfo/server-panel-v4/internal/recovery"
	"github.com/dapenginfo/server-panel-v4/internal/shellquote"
)

// wireGuard builds the directory guard (log audit LA8): hourly snapshots
// of guarded directories on Agent hosts, a five-minute count that reports
// bulk deletes as host events, and a recycle bin point for the snapshot
// before each one.
func wireGuard(services *Services) {
	if services.Guard != nil || services.Database == nil || services.HostExec == nil || services.Hosts == nil {
		return
	}
	svc := &guard.Service{Store: &guard.Store{DB: services.Database}, Exec: services.HostExec.RunRoot, DataRoot: market.DataRoot}
	svc.Hosts = func(context.Context) []hosts.Host {
		list, err := services.Hosts.AccessibleHosts(guard.System)
		if err != nil {
			return nil
		}
		return list
	}
	agents := services.Agents
	svc.Online = func(ctx context.Context, hostID string) bool {
		if agents == nil {
			return false
		}
		record, err := agents.ByHost(ctx, hostID)
		return err == nil && record.Status == "online" && time.Since(record.LastHeartbeat) < 3*time.Minute
	}
	svc.Found = func(ctx context.Context, found guard.BulkDelete) { guardFound(ctx, services, found) }
	svc.Pinned = func(ctx context.Context, hostID string) map[string]bool {
		out := map[string]bool{}
		if services.Recovery == nil || services.Recovery.Store == nil {
			return out
		}
		points, err := services.Recovery.Store.List(ctx, recovery.Filter{HostID: hostID, Kind: recovery.KindGuard, States: []string{recovery.StateKept, recovery.StateRestored}})
		if err != nil {
			// Unknown: keep everything rather than prune a pinned snapshot.
			out["*"] = true
			return out
		}
		for _, point := range points {
			out[point.Meta["dir"]+"|"+point.Meta["stamp"]] = true
		}
		return out
	}
	services.Guard = svc
}

func (s *Server) startGuard() {
	if s.services.Guard != nil {
		go s.services.Guard.Run(context.Background())
	}
	if s.services.K8s != nil {
		go s.services.K8s.RunExports(context.Background())
	}
	if s.services.PITR != nil {
		go s.services.PITR.Loop(context.Background())
	}
}

// guardFound keeps the snapshot before a bulk delete as a recycle bin point
// and records the delete on the host's audit chain.
func guardFound(ctx context.Context, services *Services, found guard.BulkDelete) {
	fields := map[string]string{"files": strconv.FormatInt(found.Files, 10), "bytes": strconv.FormatInt(found.Bytes, 10), "size": humanBytes(found.Bytes), "since": found.Since.UTC().Format(time.RFC3339)}
	if len(found.Sample) > 0 {
		sample := found.Sample
		if len(sample) > 20 {
			sample = sample[:20]
		}
		fields["sample"] = strings.Join(sample, "\n")
	}
	actor := ""
	if len(found.Actors) > 0 {
		if data, err := json.Marshal(found.Actors); err == nil {
			fields["actors"] = string(data)
		}
		actor = found.Actors[0].Auid
		if actor == "" || actor == "unset" || actor == "-" {
			actor = found.Actors[0].UID
		}
	}
	if found.Snapshot != "" && services.Recovery != nil && services.Guard != nil {
		fields["snapshot"] = found.Snapshot
		if point, err := keepGuardSnapshot(ctx, services, guard.System, "system", found.HostID, found.Path, found.Snapshot); err == nil {
			fields["point"] = point.ID
		} else {
			log.Printf("guard: keeping the snapshot of %s on %s: %v", found.Path, found.HostID, err)
		}
	}
	minutes := int(found.At.Sub(found.Since).Round(time.Minute) / time.Minute)
	if minutes < 1 {
		minutes = 1
	}
	event := logaudit.Event{Kind: logaudit.KindBulkDelete, Severity: logaudit.SeverityWarning, Actor: actor, Target: found.Path, Outcome: "success", At: found.At, Fields: fields,
		Message: fmt.Sprintf("%s 在 %d 分钟内少了 %d 个文件（%s）。 %d files (%s) gone from %s within %d min", found.Path, minutes, found.Files, humanBytes(found.Bytes), found.Files, humanBytes(found.Bytes), found.Path, minutes)}
	if services.LogAudit == nil {
		return
	}
	if _, err := services.LogAudit.RecordPanel(ctx, found.HostID, []logaudit.Event{event}); err != nil {
		log.Printf("guard: recording the bulk delete on %s: %v", found.HostID, err)
	}
}

func humanBytes(n int64) string {
	switch {
	case n >= 1<<30:
		return fmt.Sprintf("%.1f GB", float64(n)/(1<<30))
	case n >= 1<<20:
		return fmt.Sprintf("%.1f MB", float64(n)/(1<<20))
	case n >= 1<<10:
		return fmt.Sprintf("%.1f KB", float64(n)/(1<<10))
	}
	return fmt.Sprintf("%d B", n)
}

// keepGuardSnapshot makes a guard snapshot a recycle bin point (once).
func keepGuardSnapshot(ctx context.Context, services *Services, user hosts.User, username, hostID, dir, stamp string) (recovery.Point, error) {
	if services.Recovery == nil || services.Recovery.Store == nil || services.Guard == nil {
		return recovery.Point{}, recovery.ErrUnavailable
	}
	existing, err := services.Recovery.Store.List(ctx, recovery.Filter{HostID: hostID, Kind: recovery.KindGuard, States: []string{recovery.StateKept}})
	if err == nil {
		for _, point := range existing {
			if point.Meta["dir"] == dir && point.Meta["stamp"] == stamp {
				return point, nil
			}
		}
	}
	snapshots, err := services.Guard.Store.Snapshots(ctx, hostID, dir)
	if err != nil {
		return recovery.Point{}, err
	}
	for _, snapshot := range snapshots {
		if snapshot.Stamp != stamp {
			continue
		}
		point := recovery.Point{HostID: hostID, Kind: recovery.KindGuard, Object: dir, Label: dir + " @ " + snapshot.At.Local().Format("2006-01-02 15:04"), Storage: recovery.StorageHost,
			Size: snapshot.Bytes, Manifest: recovery.Manifest{Files: int(snapshot.Files), Bytes: snapshot.Bytes}, Meta: map[string]string{"dir": dir, "store": guard.StoreDir(dir), "stamp": stamp}}
		return services.Recovery.Keep(ctx, user, username, point)
	}
	return recovery.Point{}, fmt.Errorf("%w: the snapshot is no longer kept", recovery.ErrGone)
}

// deletionDeps is what the deletion card reads for user.
func deletionDeps(services *Services, user hosts.User, history bool) deletion.Deps {
	deps := deletion.Deps{HostName: func(_ context.Context, id string) string { return serviceHostName(services, id) }}
	if logs := services.LogAudit; logs != nil && logs.Store != nil {
		deps.Event = logs.Store.Event
		deps.Attributions = logs.Store.Attributions
		deps.Evidence = logs.Evidence
	}
	if records := services.Audit; records != nil {
		deps.PanelAudit = func(ctx context.Context, hostID string, from, to time.Time) ([]audit.Event, error) {
			return records.List(ctx, audit.Filter{HostID: hostID, Since: from, Until: to, Limit: 200})
		}
	}
	if bin := services.Recovery; bin != nil {
		deps.Points = func(ctx context.Context, hostID string) ([]recovery.Point, error) {
			points, _, err := bin.List(ctx, user, hostID, "")
			return points, err
		}
	}
	if keeper := services.Guard; keeper != nil {
		deps.GuardHost = func(ctx context.Context, hostID string) (guard.Host, bool) {
			host, found, err := keeper.Store.Host(ctx, hostID)
			return host, err == nil && found
		}
		deps.Snapshots = keeper.Store.Snapshots
	}
	if history && services.HostExec != nil && hosts.SeesAudit(user.Role) {
		deps.History = func(ctx context.Context, hostID, target string) []deletion.HistoryLine {
			return shellHistory(ctx, services, user, hostID, target)
		}
	}
	if cluster := services.K8s; cluster != nil {
		deps.ExportBefore = func(ctx context.Context, hostID, namespace string, at time.Time) (deletion.Export, bool) {
			found, ok := cluster.ClusterOnHost(ctx, hostID)
			if !ok {
				return deletion.Export{}, false
			}
			export, ok := cluster.ExportBefore(ctx, found.ID, namespace, at)
			return deletion.Export{ID: export.ID, ClusterID: export.ClusterID, Namespace: export.Namespace, At: export.At, Objects: export.Objects, Size: export.Size}, ok
		}
	}
	deps.PITR = pitrCovers(services)
	if backups := services.BackupCenter; backups != nil {
		deps.Backups = func(ctx context.Context, hostID string, before time.Time) []deletion.Backup {
			items, err := backups.ListArtifacts(ctx, backupcenter.ArtifactFilter{HostID: hostID, State: backupcenter.ArtifactSucceeded, Limit: 100})
			if err != nil {
				return nil
			}
			sort.Slice(items, func(i, j int) bool { return items[i].CreatedAt.After(items[j].CreatedAt) })
			out := []deletion.Backup{}
			for _, item := range items {
				if item.CreatedAt.Before(before) {
					out = append(out, deletion.Backup{ID: item.ID, Label: item.Name, At: item.CreatedAt, Size: item.Size})
				}
			}
			return out
		}
	}
	return deps
}

// shellHistory reads the shell history lines that delete, move or sync
// under target (a clue: history has no times and can be edited).
func shellHistory(ctx context.Context, services *Services, user hosts.User, hostID, target string) []deletion.HistoryLine {
	if target == "" || !strings.HasPrefix(target, "/") {
		return nil
	}
	ctx, cancel := context.WithTimeout(ctx, 20*time.Second)
	defer cancel()
	script := `t=` + shellquote.Quote(target) + `; for f in /root/.bash_history /root/.zsh_history /home/*/.bash_history /home/*/.zsh_history; do [ -f "$f" ] || continue; ` +
		`u=$(stat -c %U -- "$f" 2>/dev/null); grep -F -- "$t" "$f" 2>/dev/null | grep -E '(^|[;&| ])(rm|unlink|shred|find|rsync|mv)( |$)' | tail -n 5 | while IFS= read -r l; do printf '@@H %s %s\n' "$u" "$l"; done; done; exit 0`
	result, err := services.HostExec.RunRoot(ctx, user, hostID, script, 20*time.Second)
	if err != nil {
		return nil
	}
	out := []deletion.HistoryLine{}
	for _, line := range strings.Split(result.Output, "\n") {
		rest, ok := strings.CutPrefix(strings.TrimSpace(line), "@@H ")
		if !ok {
			continue
		}
		who, text, _ := strings.Cut(rest, " ")
		if len(text) > 300 {
			text = text[:300]
		}
		out = append(out, deletion.HistoryLine{User: who, Line: text})
		if len(out) >= 10 {
			break
		}
	}
	return out
}

// deletionVisible checks the caller may see the delete's host before the
// card reads anything on it.
func deletionVisible(ctx context.Context, services *Services, user hosts.User, request deletion.Request) error {
	hostID := request.HostID
	if request.EventID != "" {
		if services.LogAudit == nil || services.LogAudit.Store == nil {
			return deletion.ErrNotFound
		}
		event, found, err := services.LogAudit.Store.Event(ctx, request.EventID)
		if err != nil {
			return err
		}
		if !found {
			return deletion.ErrNotFound
		}
		hostID = event.HostID
	}
	if hostID == "" {
		return deletion.ErrInvalid
	}
	if hosts.SeesAudit(user.Role) || services.Hosts == nil {
		return nil
	}
	if _, err := services.Hosts.AuthorizeHost(user, hostID); err != nil {
		return deletion.ErrNotFound
	}
	return nil
}

func deletionCard(services *Services) func(ctx context.Context, user hosts.User, request deletion.Request) (deletion.Card, error) {
	return func(ctx context.Context, user hosts.User, request deletion.Request) (deletion.Card, error) {
		if err := deletionVisible(ctx, services, user, request); err != nil {
			return deletion.Card{}, err
		}
		return deletion.Build(ctx, deletionDeps(services, user, true), request)
	}
}

// deletionKeep turns a card's guard snapshot or K8s export into a recycle
// bin point the caller then restores.
func deletionKeep(services *Services) func(ctx context.Context, user hosts.User, username string, request deletion.Request, candidateID string) (recovery.Point, error) {
	return func(ctx context.Context, user hosts.User, username string, request deletion.Request, candidateID string) (recovery.Point, error) {
		if err := deletionVisible(ctx, services, user, request); err != nil {
			return recovery.Point{}, err
		}
		card, err := deletion.Build(ctx, deletionDeps(services, user, false), request)
		if err != nil {
			return recovery.Point{}, err
		}
		var candidate *deletion.Candidate
		for i := range card.Candidates {
			if card.Candidates[i].ID == candidateID && card.Candidates[i].Keep {
				candidate = &card.Candidates[i]
			}
		}
		if candidate == nil {
			return recovery.Point{}, fmt.Errorf("%w: no such candidate", deletion.ErrInvalid)
		}
		subject := card.Subject
		switch candidate.Kind {
		case deletion.FromGuard:
			if services.Hosts == nil {
				return recovery.Point{}, recovery.ErrUnavailable
			}
			if _, err := services.Hosts.AuthorizeLevel(user, subject.HostID, hosts.LevelOperate); err != nil {
				return recovery.Point{}, recovery.ErrDenied
			}
			return keepGuardSnapshot(ctx, services, user, username, subject.HostID, subject.Target, strings.TrimPrefix(candidate.ID, "guard:"))
		case deletion.FromExport:
			if services.K8s == nil || services.Recovery == nil {
				return recovery.Point{}, recovery.ErrUnavailable
			}
			if !strings.EqualFold(user.Role, "admin") {
				return recovery.Point{}, recovery.ErrDenied
			}
			export, objects, err := services.K8s.ExportObjects(ctx, user, strings.TrimPrefix(candidate.ID, "export:"))
			if err != nil {
				return recovery.Point{}, err
			}
			objects, label := exportSelection(objects, subject)
			data, err := json.Marshal(objects)
			if err != nil {
				return recovery.Point{}, err
			}
			clusterName := export.ClusterID
			if cluster, err := services.K8s.Cluster(ctx, user, export.ClusterID); err == nil {
				clusterName = cluster.Name
			}
			point := recovery.Point{ClusterID: export.ClusterID, Kind: recovery.KindK8s, Object: label, Label: clusterName + ": " + label + " @ " + export.At.Local().Format("2006-01-02 15:04"),
				Manifest: recovery.Manifest{Items: len(objects)}, Meta: map[string]string{"cluster": clusterName, "export": export.ID}}
			return services.Recovery.KeepData(ctx, user, username, point, data)
		}
		return recovery.Point{}, fmt.Errorf("%w: this candidate is restored elsewhere", deletion.ErrInvalid)
	}
}

// exportSelection keeps the deleted object from a namespace export (all of
// it when the namespace itself was deleted or the object is not there).
func exportSelection(objects []map[string]any, subject deletion.Subject) ([]map[string]any, string) {
	if subject.Resource == "namespaces" || subject.Name == "" {
		return objects, "Namespace " + subject.Namespace
	}
	kind := ""
	if resource, ok := k8s.LookupResource(path.Base(subject.Resource)); ok {
		kind = resource.Kind
	}
	selected := []map[string]any{}
	for _, object := range objects {
		metadata, _ := object["metadata"].(map[string]any)
		name, _ := metadata["name"].(string)
		objectKind, _ := object["kind"].(string)
		if name == subject.Name && (kind == "" || objectKind == kind) {
			selected = append(selected, object)
		}
	}
	if len(selected) == 0 {
		return objects, "Namespace " + subject.Namespace
	}
	return selected, strings.TrimSpace(kind + " " + subject.Namespace + "/" + subject.Name)
}

// k8sExportKeep makes a whole namespace export a recycle bin point (admin).
func k8sExportKeep(services *Services) func(ctx context.Context, user hosts.User, username, exportID string) (recovery.Point, error) {
	return func(ctx context.Context, user hosts.User, username, exportID string) (recovery.Point, error) {
		if services.K8s == nil || services.Recovery == nil {
			return recovery.Point{}, recovery.ErrUnavailable
		}
		if !strings.EqualFold(user.Role, "admin") {
			return recovery.Point{}, recovery.ErrDenied
		}
		export, objects, err := services.K8s.ExportObjects(ctx, user, exportID)
		if err != nil {
			return recovery.Point{}, err
		}
		data, err := json.Marshal(objects)
		if err != nil {
			return recovery.Point{}, err
		}
		clusterName := export.ClusterID
		if cluster, err := services.K8s.Cluster(ctx, user, export.ClusterID); err == nil {
			clusterName = cluster.Name
		}
		label := "Namespace " + export.Namespace
		point := recovery.Point{ClusterID: export.ClusterID, Kind: recovery.KindK8s, Object: label, Label: clusterName + ": " + label + " @ " + export.At.Local().Format("2006-01-02 15:04"),
			Manifest: recovery.Manifest{Items: len(objects)}, Meta: map[string]string{"cluster": clusterName, "export": export.ID}}
		return services.Recovery.KeepData(ctx, user, username, point, data)
	}
}

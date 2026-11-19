package web

import (
	"context"
	"fmt"
	"log"
	"strconv"
	"strings"
	"time"

	"github.com/dapenginfo/server-panel-v4/internal/api"
	"github.com/dapenginfo/server-panel-v4/internal/audit"
	"github.com/dapenginfo/server-panel-v4/internal/dbpitr"
	"github.com/dapenginfo/server-panel-v4/internal/hosts"
	"github.com/dapenginfo/server-panel-v4/internal/logaudit"
)

// wirePITR builds database point-in-time recovery (log audit LA8b): off
// by default; once on, a daily base backup, a five-minute scan for DROP,
// TRUNCATE and mass DELETE, and restores into a new database.
func wirePITR(services *Services) {
	if services.PITR != nil || services.Database == nil || services.HostExec == nil {
		return
	}
	exec := services.HostExec
	svc := &dbpitr.Service{Store: &dbpitr.Store{DB: services.Database}, Trials: services.Trials}
	svc.Run = func(ctx context.Context, user hosts.User, hostID, script string, timeout time.Duration) (string, error) {
		result, err := exec.RunRoot(ctx, user, hostID, script, timeout)
		return result.Output, err
	}
	if credentials := services.Credentials; credentials != nil {
		svc.Resolve = func(_ context.Context, config dbpitr.Config) (dbpitr.Conn, error) {
			secret, err := credentials.ResolveForUser(config.CredentialID, config.OwnerID, config.OwnerRole)
			if err != nil {
				return dbpitr.Conn{}, err
			}
			return dbpitr.Conn{Engine: config.Engine, Port: config.Port, User: secret.Username, Password: secret.Password}, nil
		}
	}
	if agents := services.Agents; agents != nil {
		svc.Online = func(ctx context.Context, hostID string) bool {
			record, err := agents.ByHost(ctx, hostID)
			return err == nil && record.Status == "online" && time.Since(record.LastHeartbeat) < 3*time.Minute
		}
	}
	svc.Found = func(ctx context.Context, finding dbpitr.Finding) { pitrFound(ctx, services, finding) }
	if trials := services.Trials; trials != nil && trials.Registry != nil {
		trials.Registry.Register(dbpitr.Trialable{Service: svc})
	}
	services.PITR = svc
}

func newPITR(services Services) *api.PITRHandler {
	handler := &api.PITRHandler{Service: services.PITR, Credentials: services.Credentials, Hosts: services.Hosts, Audit: services.Audit}
	if services.Settings != nil && services.Settings.Store != nil {
		handler.Connections = services.Settings.Store
	}
	return handler
}

// pitrFound records a delete the scan found on the host's audit chain.
func pitrFound(ctx context.Context, services *Services, finding dbpitr.Finding) {
	if services.LogAudit == nil {
		return
	}
	kind := logaudit.KindDBDrop
	if finding.Kind == dbpitr.FindBulkDelete {
		kind = logaudit.KindDBBulkDelete
	}
	target := finding.Database
	if finding.Table != "" {
		target += "." + finding.Table
	}
	statement := audit.Redact(finding.Statement)
	fields := map[string]string{"engine": finding.Engine, "database": finding.Database, "table": finding.Table, "statement": statement, "source": finding.Source}
	if finding.Rows > 0 {
		fields["rows"] = strconv.FormatInt(finding.Rows, 10)
	}
	if finding.Thread != "" {
		fields["thread"] = finding.Thread
	}
	if finding.Client != "" {
		fields["client"] = finding.Client
	}
	if finding.Session {
		fields["session"] = "true"
	}
	if finding.Source == "stats" {
		// Counted between two scans: it happened in the last few minutes.
		fields["since"] = finding.At.Add(-dbpitr.ScanEvery).UTC().Format(time.RFC3339)
	}
	var message string
	switch {
	case kind == logaudit.KindDBDrop:
		message = fmt.Sprintf("数据库 %s 执行了：%s。 Database %s ran: %s", finding.Database, statement, finding.Database, statement)
	case finding.Statement != "":
		message = fmt.Sprintf("%s 一次删除了 %d 行：%s。 %d rows deleted from %s at once: %s", target, finding.Rows, statement, finding.Rows, target, statement)
	default:
		message = fmt.Sprintf("%s 在几分钟内被删除了 %d 行。 %d rows deleted from %s within minutes", target, finding.Rows, finding.Rows, target)
	}
	event := logaudit.Event{Kind: kind, Severity: logaudit.SeverityWarning, Actor: finding.User, Origin: finding.Client, Target: target, Outcome: "success", At: finding.At, Fields: fields, Message: message}
	if _, err := services.LogAudit.RecordPanel(ctx, finding.HostID, []logaudit.Event{event}); err != nil {
		log.Printf("pitr: recording a delete on %s: %v", finding.HostID, err)
	}
}

// pitrCovers reports whether a database on a host can be restored to at.
func pitrCovers(services *Services) func(ctx context.Context, hostID, engine, database string, at time.Time) bool {
	return func(ctx context.Context, hostID, engine, database string, at time.Time) bool {
		svc := services.PITR
		if svc == nil || svc.Store == nil {
			return false
		}
		engine, ok := dbpitr.Engine(strings.TrimSpace(engine))
		if !ok {
			return false
		}
		config, found, err := svc.Store.Config(ctx, hostID, engine)
		if err != nil || !found || !config.Enabled {
			return false
		}
		bases, err := svc.Store.Bases(ctx, hostID, engine)
		if err != nil {
			return false
		}
		_, ok = dbpitr.BaseFor(bases, engine, database, at)
		return ok
	}
}

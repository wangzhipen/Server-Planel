package web

import (
	"context"
	"time"

	"github.com/dapenginfo/server-panel-v4/internal/alerthub"
	"github.com/dapenginfo/server-panel-v4/internal/api"
	"github.com/dapenginfo/server-panel-v4/internal/dbreplica"
	"github.com/dapenginfo/server-panel-v4/internal/hosts"
)

// newReplication builds the database replication routes and, with a real
// database behind the panel, starts the watcher that checks watched
// replicas every minute and reports to the alert center.
func newReplication(services Services) *api.ReplicationHandler {
	handler := &api.ReplicationHandler{Credentials: services.Credentials, Hosts: services.Hosts, Audit: services.Audit}
	if exec := services.HostExec; exec != nil {
		handler.Service = &dbreplica.Service{Run: func(ctx context.Context, user hosts.User, hostID, script string, timeout time.Duration) (string, int, error) {
			result, err := exec.RunRoot(ctx, user, hostID, script, timeout)
			return result.Output, result.ExitCode, err
		}}
	}
	if services.Settings != nil && services.Settings.Store != nil {
		handler.Connections = services.Settings.Store
		handler.Watches = &dbreplica.Watches{Store: services.Settings.Store}
	}
	if hub := services.AlertHub; hub != nil {
		handler.Fire = func(alert dbreplica.Alert) {
			hub.Fire(context.Background(), replicationSignal(alert))
		}
	}
	if handler.Service != nil && handler.Watches != nil && handler.Fire != nil && services.Database != nil && services.Credentials != nil {
		resolve := func(watch dbreplica.Watch) (dbreplica.Conn, error) {
			secret, err := services.Credentials.ResolveForUser(watch.CredentialID, watch.OwnerID, watch.OwnerRole)
			if err != nil {
				return dbreplica.Conn{}, err
			}
			return dbreplica.Conn{Engine: watch.Engine, Port: watch.Port, User: secret.Username, Password: secret.Password}, nil
		}
		go handler.Service.Watcher(context.Background(), handler.Watches, resolve, handler.Fire, time.Minute)
	}
	return handler
}

func replicationSignal(alert dbreplica.Alert) alerthub.Signal {
	level := alert.Level
	if level == "" {
		level = "warning"
	}
	return alerthub.Signal{
		Source: "database", Key: alert.Key, Level: level, HostID: alert.HostID, Resolved: alert.Resolved,
		Title: "数据库复制异常 / Database replication problem",
		Text:  alert.Text + "\n在主机的数据库页「复制」中查看状态和最近的错误。",
	}
}

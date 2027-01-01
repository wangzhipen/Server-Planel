package aitools

import (
	"context"
	"encoding/json"
	"fmt"
	"github.com/dapenginfo/server-panel-v4/internal/ai"
	"net/url"
	"regexp"
	"strings"
	"time"
)

// Never return the read-back payload to the model. In particular, grant
// lists and Docker snapshots can contain unrelated resources.
func (d *Deps) readPanelState(ctx context.Context, user, path string, q url.Values) map[string]any {
	status, raw, err := d.PanelAPI(ctx, user, "GET", path, q, nil)
	var state map[string]any
	if err != nil || status != 200 || json.Unmarshal(raw, &state) != nil || state["success"] != true || state["ok"] == false {
		return nil
	}
	return state
}

var taskRef = regexp.MustCompile("^[A-Za-z0-9_-]{1,128}$")

// Only follow an unambiguous Task Center ID, never a URL or a job ID.
func (d *Deps) followTask(ctx context.Context, user string, r resolvedCall, payload map[string]any) string {
	id := arg(payload, "taskId")
	task := asMap(payload["task"])
	if nested := arg(task, "id"); nested != "" {
		if id != "" && id != nested {
			return ""
		}
		id = nested
	}
	for _, k := range []string{"job", "deployment", "restore", "transfer", "run", "drill", "upgrade", "jobId", "runId", "deploymentId", "restoreId"} {
		if payload[k] != nil {
			return ""
		}
	}
	if task["success"] == false || task["failed"] == true || task["error"] != nil || payload["verified"] == false {
		return ""
	}
	if !taskRef.MatchString(id) || payload["items"] != nil || payload["results"] != nil || payload["jobId"] != nil {
		return ""
	}
	ctx, cancel := context.WithTimeout(ctx, 4*time.Second)
	defer cancel()
	for _, delay := range []time.Duration{0, 250 * time.Millisecond, 750 * time.Millisecond, 1500 * time.Millisecond} {
		select {
		case <-ctx.Done():
			return ""
		case <-time.After(delay):
		}
		row := asMap(d.readPanelState(ctx, user, "/api/v8/tasks/"+id, nil)["task"])
		if arg(row, "id") != id || arg(row, "userId") != user || r.hostID != "" && r.hostID != arg(row, "hostId") {
			return ""
		}
		switch status := arg(row, "status"); status {
		case "success", "failed", "cancelled", "interrupted":
			return status
		case "running", "queued":
		default:
			return ""
		}
	}
	return ""
}

func grantSet(rows any) (map[string][2]string, bool) {
	list, ok := rows.([]any)
	out := map[string][2]string{}
	for _, v := range list {
		g := asMap(v)
		id := arg(g, "groupId")
		level := arg(g, "level")
		if id == "" || g["expired"] == true {
			return nil, false
		}
		if level == "" {
			level = "operate"
		}
		out[id] = [2]string{level, arg(g, "expiresAt")}
	}
	return out, ok && len(out) == len(list)
}

func (d *Deps) checkPanelState(ctx context.Context, user string, r resolvedCall, payload map[string]any) (string, bool) {
	ctx, cancel := context.WithTimeout(ctx, 6*time.Second)
	defer cancel()
	get := func(path string) map[string]any { return d.readPanelState(ctx, user, path, nil) }
	list := func(state map[string]any, key string) []any { rows, _ := state[key].([]any); return rows }
	switch r.operation.Name {
	case "users.groups.set":
		wanted := r.body["grants"]
		if wanted == nil {
			ids, ok := r.body["groupIds"].([]any)
			if !ok {
				return "授权范围", false
			}
			grants := []any{}
			for _, id := range ids {
				grants = append(grants, map[string]any{"groupId": id})
			}
			wanted = grants
		}
		w, valid := grantSet(wanted)
		state := get(r.path)
		grants := state["grants"]
		if ids, ok := state["groupIds"].([]any); grants == nil && ok && len(ids) == 0 {
			grants = []any{}
		}
		got, ok := grantSet(grants)
		if !valid || !ok || len(w) != len(got) {
			return "授权范围", false
		}
		for k, v := range w {
			if got[k] != v {
				return "授权范围", false
			}
		}
		return "授权范围", true
	case "database.create", "database.restore":
		q := url.Values{}
		for _, k := range []string{"engine", "credentialId", "port"} {
			if v := r.body[k]; v != nil {
				q.Set(k, fmt.Sprint(v))
			}
		}
		db := arg(r.body, "database")
		data := asMap(d.readPanelState(ctx, user, r.path[:strings.LastIndex(r.path, "/")]+"/databases", q)["response"])
		for _, entry := range list(data, "databases") {
			if db != "" && data["success"] == true && arg(asMap(entry), "name") == db {
				return "数据库可见性（未校验表内容）", true
			}
		}
		return "数据库可见性", false
	case "database.backup.create":
		backup := asMap(payload["backup"])
		field := func(m map[string]any, key string) string {
			if s := arg(m, key); s != "" {
				return s
			}
			return arg(m, strings.ToUpper(key))
		}
		for _, raw := range list(get(r.path+"s"), "backups") {
			row := asMap(raw)
			if field(row, "id") != "" && field(row, "id") == field(backup, "id") && len(field(row, "sha256")) == 64 && field(row, "sha256") == field(backup, "sha256") {
				return "备份记录与摘要（未演练恢复）", true
			}
		}
		return "备份记录与摘要", false
	case "docker.action":
		action := arg(r.body, "action")
		if action != "start" && action != "stop" && action != "restart" {
			return "", false
		}
		id := arg(r.body, "containerId")
		for _, raw := range list(get(r.path), "containers") {
			row := asMap(raw)
			if id == "" || arg(row, "containerId") != id {
				continue
			}
			status := strings.ToLower(arg(row, "status"))
			if action == "stop" {
				return "容器停止状态", status == "exited" || strings.HasPrefix(status, "exited ")
			}
			return "容器运行状态", status == "running" || strings.HasPrefix(status, "up ") && !strings.Contains(status, "paused") && !strings.Contains(status, "unhealthy")
		}
		return "容器状态", false
	case "siteSsl.request", "siteSsl.renew", "siteSsl.upload":
		cert := asMap(payload["cert"])
		for _, raw := range list(get("/api/v8/site-ssl/certs"), "certs") {
			row := asMap(raw)
			if arg(cert, "id") != "" && arg(cert, "id") == arg(row, "id") && arg(row, "hostId") == arg(cert, "hostId") && arg(row, "domain") == arg(cert, "domain") && arg(row, "state") == "active" && arg(row, "notAfter") != "" && arg(row, "notAfter") == arg(cert, "notAfter") {
				return "站点证书记录与有效期", true
			}
		}
		return "站点证书记录与有效期", false
	}
	return "", false
}

const processStartedKey = "_approvedProcessStarted"

// Bind the preview to the instance, including when a PID is recycled by a
// process of the same name. Never put process environment data on the card.
func (d *Deps) checkProcessIdentity(ctx context.Context, call ai.LocalCall, r resolvedCall) (string, error) {
	if d.PanelAPI == nil || r.hostID == "" {
		return "", ai.ErrActionDenied
	}
	pid := fmt.Sprint(r.body["pid"])
	target := "/api/v8/hosts/" + url.PathEscape(r.hostID) + "/processes/" + pid
	row := asMap(d.readPanelState(ctx, call.UserID, target, nil)["process"])
	started := arg(row, "started")
	if started == "" || len(started) > 128 || strings.ContainsAny(started, "\r\n") || fmt.Sprint(row["pid"]) != pid || arg(row, "name") != arg(r.body, "name") {
		return "", ai.ErrActionDenied
	}
	if prior, ok := call.Arguments[processStartedKey]; ok && prior != started {
		return "", ai.ErrActionDenied
	}
	return started, nil
}

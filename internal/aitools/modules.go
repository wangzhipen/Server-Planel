package aitools

import (
	"bytes"
	"context"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"net/url"
	"strconv"
	"strings"
	"time"

	"github.com/dapenginfo/server-panel-v4/internal/ai"
)

// Module tool packs (plan A5). The general panel_api tools stay as the
// fallback; the everyday tasks of the busiest modules get tools of their
// own with plain parameters, safe defaults and a preview of what a change
// will do: websites, databases, cron, firewall, storage, certificates,
// backup restores, VMs and (read-only) users. Each one runs the panel's own
// route as the calling user through PanelAPI, or the host operations the
// pages use, so roles, host permissions, the host's AI access level and the
// audit trail apply exactly as in the browser. They are loaded on demand
// through find_tools, grouped by their prefix.

// moduleCall runs one contract route as the user. Reads are allowed on a
// host whose AI access is read-only (a read-only SQL query is a POST);
// changes are not.
func (d *Deps) moduleCall(ctx context.Context, call ai.LocalCall, name string, params map[string]string, query url.Values, body map[string]any, changes bool) (map[string]any, error) {
	if d.PanelAPI == nil {
		return nil, errors.New("panel API is unavailable")
	}
	operation, ok := panelCatalog().operations[name]
	if !ok {
		return nil, fmt.Errorf("%s 不可用", name)
	}
	path := operation.Path
	for _, param := range operation.Params {
		value := strings.TrimSpace(params[param])
		if value == "" {
			return nil, fmt.Errorf("缺少 %s", param)
		}
		path = strings.Replace(path, "{"+param+"}", url.PathEscape(value), 1)
	}
	hostID := params["hostId"]
	if hostID == "" {
		if value, ok := body["hostId"].(string); ok {
			hostID = value
		}
	}
	if hostID != "" {
		switch d.hostAccess(ctx, hostID) {
		case ai.HostAIOff:
			return nil, errors.New("这台主机已关闭 AI 访问")
		case ai.HostAIReadOnly:
			if changes {
				return nil, errors.New("这台主机的 AI 访问为只读，不能执行修改操作")
			}
		}
	}
	var payload []byte
	if body != nil {
		payload, _ = json.Marshal(body)
	}
	status, response, err := d.PanelAPI(ctx, call.UserID, operation.Method, path, query, payload)
	if err != nil {
		return nil, err
	}
	var decoded any
	if json.Unmarshal(response, &decoded) != nil {
		decoded = truncate(string(bytes.TrimSpace(response)), 4000)
	}
	if status >= 400 {
		message := field(asMap(decoded), "message")
		if message == "" {
			message = truncate(fmt.Sprint(decoded), 300)
		}
		return nil, fmt.Errorf("面板返回 %d：%s", status, message)
	}
	result := map[string]any{"status": status, "ok": true, "result": maskAPIValue(decoded)}
	if data, _ := json.Marshal(result); len(data) > apiResponseLimit {
		return map[string]any{"status": status, "ok": true, "truncated": true, "complete": false, "result": truncate(string(data), apiResponseLimit), "hint": "结果过大已截断，内容不完整，不能据此判断某项不存在；请缩小范围"}, nil
	}
	return result, nil
}

// apiResponseLimit bounds what a dedicated module tool keeps of one route's
// answer before it picks out what it shows.
const apiResponseLimit = 48 << 10

func idempotencyKey() string {
	buffer := make([]byte, 12)
	_, _ = rand.Read(buffer)
	return "ai-" + hex.EncodeToString(buffer)
}

// hostOp runs a fixed host operation (the same as the Websites, Cron and
// Firewall pages) with the call's other arguments.
func (d *Deps) hostOp(area, action string, change bool) func(context.Context, ai.LocalCall) (any, error) {
	return func(ctx context.Context, call ai.LocalCall) (any, error) {
		arguments := map[string]any{}
		for key, value := range call.Arguments {
			arguments[key] = value
		}
		arguments["area"], arguments["action"] = area, action
		call.Arguments = arguments
		if change {
			return d.hostChange(ctx, call)
		}
		return d.hostQuery(ctx, call)
	}
}

// asHostChange maps a module change onto host_change's arguments, so the
// check and the undo made for host_change apply to it.
func asHostChange(call ai.LocalCall, area, action string, rename map[string]string) ai.LocalCall {
	arguments := map[string]any{"area": area, "action": action}
	for key, value := range call.Arguments {
		if target, ok := rename[key]; ok {
			key = target
		}
		arguments[key] = value
	}
	call.Arguments = arguments
	return call
}

// ---- databases ----

var dbEngine = enum("数据库类型", "mysql", "postgresql")

// dbConnection is the connection the user saved on the database page for
// this host and engine; the tools never take a password.
func (d *Deps) dbConnection(ctx context.Context, call ai.LocalCall, hostID, engine string) (map[string]any, error) {
	result, err := d.moduleCall(ctx, call, "database.connection", map[string]string{"hostId": hostID}, url.Values{"engine": {engine}}, nil, false)
	if err != nil {
		return nil, err
	}
	connection := asMap(asMap(result["result"])["connection"])
	if field(connection, "credentialId") == "" {
		return nil, fmt.Errorf("这台主机还没有保存 %s 连接；请先在数据库页填好连接并保存", engine)
	}
	return connection, nil
}

func dbEngineArg(arguments map[string]any) (string, error) {
	engine := strings.ToLower(arg(arguments, "engine"))
	switch engine {
	case "", "mysql", "mariadb":
		return "mysql", nil
	case "postgresql", "postgres", "pg":
		return "postgresql", nil
	}
	return "", fmt.Errorf("不支持的数据库类型 %q", engine)
}

func (d *Deps) dbRequest(ctx context.Context, call ai.LocalCall) (hostID, engine string, request map[string]any, err error) {
	if hostID, err = hostArg(call); err != nil {
		return
	}
	if engine, err = dbEngineArg(call.Arguments); err != nil {
		return
	}
	connection, err := d.dbConnection(ctx, call, hostID, engine)
	if err != nil {
		return
	}
	request = map[string]any{"engine": engine, "credentialId": field(connection, "credentialId")}
	if port, convErr := strconv.Atoi(field(connection, "port")); convErr == nil && port > 0 {
		request["port"] = port
	}
	if database := arg(call.Arguments, "database"); database != "" {
		request["database"] = database
	}
	return
}

func (d *Deps) dbList(ctx context.Context, call ai.LocalCall) (any, error) {
	hostID, _, request, err := d.dbRequest(ctx, call)
	if err != nil {
		return nil, err
	}
	query := url.Values{}
	for key, value := range request {
		query.Set(key, fmt.Sprint(value))
	}
	return d.moduleCall(ctx, call, "database.databases", map[string]string{"hostId": hostID}, query, nil, false)
}

// sqlQuery runs one statement in the panel's read-only session: the
// server refuses anything but a read, caps the rows and stops it after 25
// seconds.
func (d *Deps) sqlQuery(ctx context.Context, call ai.LocalCall, sql string) (any, error) {
	hostID, _, request, err := d.dbRequest(ctx, call)
	if err != nil {
		return nil, err
	}
	sql = strings.TrimSpace(strings.TrimSuffix(strings.TrimSpace(sql), ";"))
	if sql == "" {
		return nil, errors.New("sql is required")
	}
	request["sql"], request["readOnly"] = sql, true
	return d.moduleCall(ctx, call, "database.sql", map[string]string{"hostId": hostID}, nil, request, false)
}

func (d *Deps) dbQuery(ctx context.Context, call ai.LocalCall) (any, error) {
	return d.sqlQuery(ctx, call, arg(call.Arguments, "sql"))
}

func (d *Deps) dbExplain(ctx context.Context, call ai.LocalCall) (any, error) {
	sql := strings.TrimSpace(arg(call.Arguments, "sql"))
	if strings.HasPrefix(strings.ToLower(sql), "explain") {
		return d.sqlQuery(ctx, call, sql)
	}
	return d.sqlQuery(ctx, call, "EXPLAIN "+sql)
}

const (
	mysqlSlowQueries = `SELECT DIGEST_TEXT AS query, COUNT_STAR AS calls, ROUND(SUM_TIMER_WAIT/1e12, 3) AS total_seconds, ROUND(AVG_TIMER_WAIT/1e12, 4) AS avg_seconds, SUM_ROWS_EXAMINED AS rows_examined, SUM_NO_INDEX_USED AS no_index FROM performance_schema.events_statements_summary_by_digest WHERE SCHEMA_NAME IS NOT NULL ORDER BY SUM_TIMER_WAIT DESC LIMIT 20`
	pgSlowQueries    = `SELECT query, calls, round(total_exec_time::numeric/1000, 3) AS total_seconds, round(mean_exec_time::numeric/1000, 4) AS avg_seconds, rows FROM pg_stat_statements ORDER BY total_exec_time DESC LIMIT 20`
	pgLongRunning    = `SELECT pid, datname, usename, state, now() - query_start AS running_for, left(query, 300) AS query FROM pg_stat_activity WHERE state <> 'idle' AND query_start IS NOT NULL ORDER BY query_start LIMIT 20`
)

func (d *Deps) dbSlowQueries(ctx context.Context, call ai.LocalCall) (any, error) {
	engine, err := dbEngineArg(call.Arguments)
	if err != nil {
		return nil, err
	}
	if engine == "mysql" {
		return d.sqlQuery(ctx, call, mysqlSlowQueries)
	}
	result, err := d.sqlQuery(ctx, call, pgSlowQueries)
	if err == nil {
		return result, nil
	}
	// pg_stat_statements is an extension; without it, what runs long now.
	fallback, fallbackErr := d.sqlQuery(ctx, call, pgLongRunning)
	if fallbackErr != nil {
		return nil, err
	}
	return map[string]any{"note": "没有安装 pg_stat_statements 扩展，只能列出当前正在执行的慢语句", "running": fallback}, nil
}

func (d *Deps) dbBackupNow(ctx context.Context, call ai.LocalCall) (any, error) {
	hostID, _, request, err := d.dbRequest(ctx, call)
	if err != nil {
		return nil, err
	}
	if field(request, "database") == "" {
		return nil, errors.New("database is required")
	}
	return d.moduleCall(ctx, call, "database.backup.create", map[string]string{"hostId": hostID}, nil, request, true)
}

func (d *Deps) dbReplicationStatus(ctx context.Context, call ai.LocalCall) (any, error) {
	hostID, err := hostArg(call)
	if err != nil {
		return nil, err
	}
	// The page names the engine; without one the panel refuses the request,
	// so every call failed (found in acceptance, r424). MariaDB is its own
	// engine here, sharing the saved MySQL connection.
	engine := strings.ToLower(strings.TrimSpace(arg(call.Arguments, "engine")))
	switch engine {
	case "", "mysql":
		engine = "mysql"
	case "mariadb":
	case "postgresql", "postgres", "pg":
		engine = "postgresql"
	default:
		return nil, fmt.Errorf("不支持的数据库类型 %q", engine)
	}
	return d.moduleCall(ctx, call, "dbreplica.status", map[string]string{"hostId": hostID}, url.Values{"engine": {engine}}, nil, false)
}

// ---- websites and certificates ----

// siteConfigDiff compares a proposed Nginx configuration with the site's
// current one, so the change is reviewed as a diff before config_edit
// writes it.
func (d *Deps) siteConfigDiff(ctx context.Context, call ai.LocalCall) (any, error) {
	proposed := arg(call.Arguments, "config")
	if proposed == "" {
		return nil, errors.New("config is required")
	}
	current, err := d.hostOp("website", "config", false)(ctx, call)
	if err != nil {
		return nil, err
	}
	value := asMap(current)
	if code := field(value, "exitCode"); code != "" && code != "0" {
		return nil, fmt.Errorf("读不到这个网站的配置：%s", cut(field(value, "output"), 300))
	}
	before := field(value, "output")
	diff, added, removed := unifiedDiff(before, proposed)
	out := map[string]any{"domain": arg(call.Arguments, "domain"), "added": added, "removed": removed, "diff": truncate(diff, 12000)}
	if added == 0 && removed == 0 {
		out["note"] = "与当前配置相同"
	} else {
		out["next"] = "确认无误后用 config_edit 写入这个网站的配置文件（会先备份并执行 nginx -t），再用 host_service_action reload nginx"
	}
	return out, nil
}

func (d *Deps) certList(ctx context.Context, call ai.LocalCall) (any, error) {
	return d.moduleCall(ctx, call, "siteSsl.certs", nil, nil, nil, false)
}

func (d *Deps) certIssue(ctx context.Context, call ai.LocalCall) (any, error) {
	hostID, err := hostArg(call)
	if err != nil {
		return nil, err
	}
	domain := arg(call.Arguments, "domain")
	if domain == "" {
		return nil, errors.New("domain is required")
	}
	body := map[string]any{"hostId": hostID, "domain": domain, "autoRenew": true}
	for _, key := range []string{"forceHttps", "hsts", "wildcard"} {
		if value, ok := call.Arguments[key].(bool); ok {
			body[key] = value
		}
	}
	if account := arg(call.Arguments, "dnsAccount"); account != "" {
		body["dnsAccount"] = account
	}
	return d.moduleCall(ctx, call, "siteSsl.request", nil, nil, body, true)
}

func (d *Deps) certRenew(ctx context.Context, call ai.LocalCall) (any, error) {
	id := arg(call.Arguments, "certId")
	if id == "" {
		return nil, errors.New("certId is required; use cert_list")
	}
	return d.moduleCall(ctx, call, "siteSsl.renew", nil, nil, map[string]any{"id": id}, true)
}

// ---- cron ----

func cronRunsText(expression string, now time.Time) (string, error) {
	runs, err := cronNextRuns(expression, now, 5)
	if err != nil {
		return "", err
	}
	parts := make([]string, len(runs))
	for index, run := range runs {
		parts[index] = run.Format("2006-01-02 15:04 Mon")
	}
	return strings.Join(parts, "\n"), nil
}

func cronNextRunsTool(_ context.Context, call ai.LocalCall) (any, error) {
	expression := arg(call.Arguments, "schedule")
	runs, err := cronNextRuns(expression, time.Now(), intArg(call.Arguments, "count", 5, 1, 20))
	if err != nil {
		return nil, err
	}
	out := make([]string, len(runs))
	for index, run := range runs {
		out[index] = run.Format("2006-01-02 15:04 Mon")
	}
	return map[string]any{"schedule": expression, "timezone": time.Now().Location().String(), "nextRuns": out, "note": "按面板所在时区计算；主机时区不同时以主机为准"}, nil
}

func (d *Deps) cronHistory(ctx context.Context, call ai.LocalCall) (any, error) {
	hostID, err := hostArg(call)
	if err != nil {
		return nil, err
	}
	name := arg(call.Arguments, "name")
	if name == "" {
		return nil, errors.New("name is required; use cron_list")
	}
	scope := arg(call.Arguments, "scope")
	if scope == "" {
		scope = "panel"
	}
	return d.moduleCall(ctx, call, "cron.history", nil, nil, map[string]any{"hostId": hostID, "scope": scope, "name": name, "lines": intArg(call.Arguments, "lines", 50, 1, 500)}, false)
}

func cronSaveCall(call ai.LocalCall) ai.LocalCall {
	action := "create"
	if value, ok := call.Arguments["update"].(bool); ok && value {
		action = "update"
	}
	return asHostChange(call, "cron", action, nil)
}

func (d *Deps) prepareCronSave(_ context.Context, call ai.LocalCall) (string, map[string]any, error) {
	schedule := arg(call.Arguments, "schedule")
	runs, err := cronRunsText(schedule, time.Now())
	if err != nil {
		return "", nil, err
	}
	if arg(call.Arguments, "name") == "" || arg(call.Arguments, "command") == "" {
		return "", nil, errors.New("name and command are required")
	}
	verb := "新建"
	if update, _ := call.Arguments["update"].(bool); update {
		verb = "修改"
	}
	return fmt.Sprintf("%s计划任务 %s\n计划：%s\n命令：%s\n接下来 5 次运行（面板时区）：\n%s", verb, arg(call.Arguments, "name"), schedule, arg(call.Arguments, "command"), runs), nil, nil
}

func (d *Deps) cronSave(ctx context.Context, call ai.LocalCall) (any, error) {
	return d.hostChange(ctx, cronSaveCall(call))
}

// ---- firewall ----

// Ports whose closing would cut the operator or the panel off.
var lockoutPorts = map[int]string{22: "SSH", 8443: "面板 HTTPS", 8080: "面板与 Agent"}

func firewallPort(name string) (int, string, error) {
	text := strings.ToLower(strings.TrimSpace(name))
	protocol := "tcp"
	if index := strings.Index(text, "/"); index >= 0 {
		text, protocol = text[:index], text[index+1:]
	}
	port, err := strconv.Atoi(text)
	if err != nil || port < 1 || port > 65535 || (protocol != "tcp" && protocol != "udp") {
		return 0, "", fmt.Errorf("端口写成 443/tcp 这样的格式（1–65535，tcp 或 udp），现在是 %q", name)
	}
	return port, protocol, nil
}

// fwCall maps fw_change onto host_change's firewall action. The tool speaks
// "8081/tcp"; the firewall operation takes "8081:tcp" and refuses a slash, so
// without the conversion every AI firewall change failed on the host.
func fwCall(call ai.LocalCall) ai.LocalCall {
	mapped := asHostChange(call, "firewall", strings.ToLower(arg(call.Arguments, "action")), map[string]string{"port": "name", "action": "_action"})
	if name, ok := mapped.Arguments["name"].(string); ok {
		mapped.Arguments["name"] = strings.Replace(strings.TrimSpace(name), "/", ":", 1)
	}
	return mapped
}

func (d *Deps) prepareFirewall(ctx context.Context, call ai.LocalCall) (string, map[string]any, error) {
	action := strings.ToLower(arg(call.Arguments, "action"))
	if action != "open" && action != "close" {
		return "", nil, errors.New("action must be open or close")
	}
	port, protocol, err := firewallPort(arg(call.Arguments, "port"))
	if err != nil {
		return "", nil, err
	}
	// Closing the port someone is connected through is the classic way to
	// lock yourself out; it is refused here, not left to the confirmation.
	if what, ok := lockoutPorts[port]; ok && action == "close" && protocol == "tcp" {
		return "", nil, fmt.Errorf("不能关闭 %d/tcp（%s）：关闭后可能再也连不上这台主机。确实需要时请在主机上手动操作", port, what)
	}
	verb := map[string]string{"open": "开放", "close": "关闭"}[action]
	summary := fmt.Sprintf("防火墙：%s %d/%s", verb, port, protocol)
	if reason := arg(call.Arguments, "reason"); reason != "" {
		summary += "\n原因：" + reason
	}
	if status, err := d.hostOp("firewall", "status", false)(ctx, call); err == nil {
		summary += "\n当前规则：\n" + cut(field(asMap(status), "output"), 1200)
	}
	arguments := map[string]any{}
	for key, value := range call.Arguments {
		arguments[key] = value
	}
	arguments["port"] = fmt.Sprintf("%d/%s", port, protocol)
	return summary, arguments, nil
}

func (d *Deps) fwChange(ctx context.Context, call ai.LocalCall) (any, error) {
	return d.hostChange(ctx, fwCall(call))
}

// ---- storage ----

func (d *Deps) storageOverview(ctx context.Context, call ai.LocalCall) (any, error) {
	hostID, err := hostArg(call)
	if err != nil {
		return nil, err
	}
	return d.moduleCall(ctx, call, "storage.overview", map[string]string{"hostId": hostID}, nil, nil, false)
}

func (d *Deps) storageGrow(ctx context.Context, call ai.LocalCall) (any, error) {
	hostID, err := hostArg(call)
	if err != nil {
		return nil, err
	}
	mountpoint := arg(call.Arguments, "mountpoint")
	if !strings.HasPrefix(mountpoint, "/") {
		return nil, errors.New("mountpoint must be an absolute path")
	}
	return d.moduleCall(ctx, call, "storage.grow", map[string]string{"hostId": hostID}, nil, map[string]any{"mountpoint": mountpoint}, true)
}

func (d *Deps) storageMount(ctx context.Context, call ai.LocalCall) (any, error) {
	hostID, err := hostArg(call)
	if err != nil {
		return nil, err
	}
	device, mountpoint := arg(call.Arguments, "device"), arg(call.Arguments, "mountpoint")
	if !strings.HasPrefix(device, "/dev/") || !strings.HasPrefix(mountpoint, "/") {
		return nil, errors.New("device must be /dev/… and mountpoint an absolute path")
	}
	body := map[string]any{"device": device, "mountpoint": mountpoint, "persist": true}
	if options := arg(call.Arguments, "options"); options != "" {
		body["options"] = options
	}
	if persist, ok := call.Arguments["persist"].(bool); ok {
		body["persist"] = persist
	}
	return d.moduleCall(ctx, call, "storage.mount", map[string]string{"hostId": hostID}, nil, body, true)
}

// ---- backup restores ----

func restoreTarget(arguments map[string]any) map[string]any {
	return map[string]any{"targetPath": arg(arguments, "targetPath"), "targetDatabase": arg(arguments, "targetDatabase")}
}

func (d *Deps) backupRestorePlan(ctx context.Context, call ai.LocalCall) (any, error) {
	body := restoreTarget(call.Arguments)
	body["artifactId"] = arg(call.Arguments, "artifactId")
	if body["artifactId"] == "" {
		return nil, errors.New("artifactId is required; list artifacts with panel_api_read backups.artifacts")
	}
	return d.moduleCall(ctx, call, "backups.restore.plan", nil, nil, body, false)
}

func (d *Deps) prepareBackupRestore(ctx context.Context, call ai.LocalCall) (string, map[string]any, error) {
	plan, err := d.backupRestorePlan(ctx, call)
	if err != nil {
		return "", nil, err
	}
	data, _ := json.MarshalIndent(asMap(plan)["result"], "", "  ")
	target := firstNonEmpty(arg(call.Arguments, "targetDatabase"), arg(call.Arguments, "targetPath"))
	return fmt.Sprintf("从备份 %s 恢复到 %s（会覆盖目标现有内容）\n恢复前会先做一次安全备份。\n恢复计划：\n%s", arg(call.Arguments, "artifactId"), target, truncate(string(data), 3000)), nil, nil
}

func (d *Deps) backupRestore(ctx context.Context, call ai.LocalCall) (any, error) {
	id := arg(call.Arguments, "artifactId")
	if id == "" {
		return nil, errors.New("artifactId is required")
	}
	body := restoreTarget(call.Arguments)
	body["confirm"], body["force"], body["safetyBackupReady"], body["idempotencyKey"] = true, false, true, idempotencyKey()
	return d.moduleCall(ctx, call, "backups.restore.execute", map[string]string{"artifactId": id}, nil, body, true)
}

// ---- VMs ----

func (d *Deps) vmList(ctx context.Context, call ai.LocalCall) (any, error) {
	return d.moduleCall(ctx, call, "vmlab.instances", nil, nil, nil, false)
}

func (d *Deps) vmPower(ctx context.Context, call ai.LocalCall) (any, error) {
	id, action := arg(call.Arguments, "instanceId"), strings.ToLower(arg(call.Arguments, "action"))
	if id == "" {
		return nil, errors.New("instanceId is required; use vm_list")
	}
	switch action {
	case "start", "stop", "restart":
	default:
		return nil, errors.New("action must be start, stop or restart")
	}
	return d.moduleCall(ctx, call, "vmlab.instance."+action, map[string]string{"instanceId": id}, nil, map[string]any{"idempotencyKey": idempotencyKey()}, true)
}

// ---- users ----

func (d *Deps) userList(ctx context.Context, call ai.LocalCall) (any, error) {
	return d.moduleCall(ctx, call, "users.list", nil, nil, nil, false)
}

// moduleTools are offered by role: host changes to those who may operate a
// host, panel-wide reads and changes (certificates, storage, restores,
// users) to administrators. The gateway checks again on every call.
func (d *Deps) moduleTools(operator, admin bool) []ai.LocalTool {
	host := str(hostIDHelp)
	tools := []ai.LocalTool{
		{Name: "site_list", ReadOnly: true, Description: "列出主机上的网站（域名、根目录或反向代理、是否启用、证书）。", Parameters: object(map[string]any{"hostId": host}), Run: d.hostOp("website", "list", false)},
		{Name: "site_logs", ReadOnly: true, Description: "读取一个网站最近的访问日志或错误日志。", Parameters: object(map[string]any{"hostId": host, "domain": str("网站域名"), "kind": enum("日志类型，默认 error", "access", "error")}, "domain"), Run: func(ctx context.Context, call ai.LocalCall) (any, error) {
			action := "error_logs"
			if arg(call.Arguments, "kind") == "access" {
				action = "access_logs"
			}
			return d.hostOp("website", action, false)(ctx, call)
		}},
		{Name: "site_config_diff", ReadOnly: true, Description: "改网站的 Nginx 配置前先调用：给出新的完整配置，返回与当前配置的差异，供用户审阅。确认后再用 config_edit 写入。", Parameters: object(map[string]any{"hostId": host, "domain": str("网站域名"), "config": str("新的完整配置文本")}, "domain", "config"), Run: d.siteConfigDiff},
		{Name: "db_list", ReadOnly: true, Description: "列出数据库（使用用户在数据库页保存的连接，不需要密码）。", Parameters: object(map[string]any{"hostId": host, "engine": dbEngine}), Run: d.dbList},
		{Name: "db_query", ReadOnly: true, Description: "在只读会话里执行一条 SQL 查询（SELECT/SHOW/EXPLAIN/DESCRIBE）。服务端强制只读，最多返回 1000 行，25 秒超时。修改数据不要用它。", Parameters: object(map[string]any{"hostId": host, "engine": dbEngine, "database": str("数据库名"), "sql": str("一条只读 SQL")}, "sql"), Run: d.dbQuery},
		{Name: "db_explain", ReadOnly: true, Description: "查看一条查询的执行计划（自动加 EXPLAIN，只读会话）。排查慢查询时用。", Parameters: object(map[string]any{"hostId": host, "engine": dbEngine, "database": str("数据库名"), "sql": str("要分析的查询")}, "sql"), Run: d.dbExplain},
		{Name: "db_slow_queries", ReadOnly: true, Description: "列出最耗时的语句：MySQL 读 performance_schema，PostgreSQL 读 pg_stat_statements（没有时列出正在执行的长语句）。", Parameters: object(map[string]any{"hostId": host, "engine": dbEngine}), Run: d.dbSlowQueries},
		{Name: "cron_list", ReadOnly: true, Description: "列出主机的计划任务（面板管理的和系统 crontab 里的）。", Parameters: object(map[string]any{"hostId": host}), Run: d.hostOp("cron", "list", false)},
		{Name: "cron_next_runs", ReadOnly: true, Description: "解释一个 5 段 cron 表达式：列出接下来几次运行时间。保存计划任务前用它确认时间对不对。", Parameters: object(map[string]any{"schedule": str("cron 表达式，如 30 2 * * 1-5 或 @daily"), "count": integer("列出几次，默认 5")}, "schedule"), Run: cronNextRunsTool},
		{Name: "cron_history", ReadOnly: true, Description: "读取一个计划任务最近的运行记录和输出。", Parameters: object(map[string]any{"hostId": host, "name": str("任务名（cron_list 返回）"), "scope": enum("任务来源，默认 panel", "panel", "system", "user"), "lines": integer("行数，默认 50")}, "name"), Run: d.cronHistory},
		{Name: "fw_rules", ReadOnly: true, Description: "读取主机防火墙的状态和规则。", Parameters: object(map[string]any{"hostId": host}), Run: d.hostOp("firewall", "status", false)},
		{Name: "port_reach", ReadOnly: true, Description: "从主机测试能否连到某个地址的端口（TCP）。判断端口是否对外可达、服务是否在听时用。", Parameters: object(map[string]any{"hostId": host, "domain": str("目标地址或域名"), "port": integer("端口")}, "domain", "port"), Run: d.hostOp("network", "tcp_check", false)},
		{Name: "vm_list", ReadOnly: true, Description: "列出虚拟机实验室里的虚拟机（状态、规格、所在主机）。", Parameters: object(map[string]any{}), Run: d.vmList},
	}
	if operator {
		tools = append(tools,
			ai.LocalTool{Name: "cron_save", Risk: "L2", Description: "新建或修改一个计划任务。确认卡片会列出接下来 5 次运行时间；表达式无效会直接报错。", Parameters: object(map[string]any{"hostId": host, "name": str("任务名"), "schedule": str("5 段 cron 表达式"), "command": str("要执行的命令"), "user": str("以哪个用户运行，默认 root"), "update": map[string]any{"type": "boolean", "description": "true=修改已有任务，默认新建"}}, "name", "schedule", "command"), Prepare: d.prepareCronSave, Run: d.cronSave},
			ai.LocalTool{Name: "fw_change", Risk: "L2", Description: "开放或关闭一个端口。不会关闭 SSH(22) 和面板端口，避免把自己锁在外面；关闭端口为 L3。确认卡片附当前规则。", Parameters: object(map[string]any{"hostId": host, "action": enum("操作", "open", "close"), "port": str("端口和协议，如 443/tcp"), "reason": str("原因，展示给用户")}, "action", "port"), RiskFor: func(arguments map[string]any) string {
				if strings.EqualFold(arg(arguments, "action"), "close") {
					return "L3"
				}
				return "L2"
			}, Prepare: d.prepareFirewall, Run: d.fwChange},
			ai.LocalTool{Name: "vm_power", Risk: "L2", Description: "启动、关机或重启一台实验室虚拟机。", Parameters: object(map[string]any{"instanceId": str("虚拟机 ID（vm_list 返回）"), "action": enum("操作", "start", "stop", "restart")}, "instanceId", "action"), Summary: func(arguments map[string]any) string {
				return "虚拟机 " + arg(arguments, "instanceId") + "：" + arg(arguments, "action")
			}, Run: d.vmPower},
		)
	}
	if admin {
		tools = append(tools,
			ai.LocalTool{Name: "db_backup_now", Risk: "L2", Description: "立即备份一个数据库（备份文件保存在主机上，可在数据库页下载或恢复）。", Parameters: object(map[string]any{"hostId": host, "engine": dbEngine, "database": str("数据库名")}, "database"), Summary: func(arguments map[string]any) string {
				return "立即备份数据库 " + arg(arguments, "database")
			}, Run: d.dbBackupNow},
			ai.LocalTool{Name: "db_replication_status", ReadOnly: true, Description: "读取数据库主从复制状态（角色、延迟、错误）。", Parameters: object(map[string]any{"hostId": host, "engine": str("mysql（默认）、mariadb 或 postgresql")}), Run: d.dbReplicationStatus},
			ai.LocalTool{Name: "storage_overview", ReadOnly: true, Description: "读取主机的磁盘、分区、挂载和 LVM 情况。", Parameters: object(map[string]any{"hostId": host}), Run: d.storageOverview},
			ai.LocalTool{Name: "cert_list", ReadOnly: true, Description: "列出面板管理的网站证书（域名、到期时间、自动续期）。", Parameters: object(map[string]any{}), Run: d.certList},
			ai.LocalTool{Name: "backup_restore_plan", ReadOnly: true, Description: "生成一次恢复的计划（会覆盖什么、需要多少空间、是否先做安全备份），不执行。恢复前必须先调用。", Parameters: object(map[string]any{"artifactId": str("备份 ID"), "targetPath": str("恢复到的目录（文件备份）"), "targetDatabase": str("恢复到的数据库（数据库备份）")}, "artifactId"), Run: d.backupRestorePlan},
			ai.LocalTool{Name: "user_list", ReadOnly: true, Description: "列出面板用户（用户名、角色、状态、最近登录）。只读；AI 没有修改用户的工具。", Parameters: object(map[string]any{}), Run: d.userList},
			ai.LocalTool{Name: "site_cert_issue", Risk: "L2", Description: "为网站申请 Let's Encrypt 证书并开启自动续期。", Parameters: object(map[string]any{"hostId": host, "domain": str("网站域名"), "forceHttps": map[string]any{"type": "boolean", "description": "是否强制跳转 HTTPS"}, "hsts": map[string]any{"type": "boolean", "description": "是否开启 HSTS"}, "wildcard": map[string]any{"type": "boolean", "description": "是否申请通配符证书（需要 DNS 账号）"}, "dnsAccount": str("DNS 验证账号（通配符时必填）")}, "domain"), Summary: func(arguments map[string]any) string {
				return "为 " + arg(arguments, "domain") + " 申请证书"
			}, Run: d.certIssue},
			ai.LocalTool{Name: "cert_renew", Risk: "L2", Description: "立即续期一张证书。", Parameters: object(map[string]any{"certId": str("证书 ID（cert_list 返回）")}, "certId"), Summary: func(arguments map[string]any) string {
				return "续期证书 " + arg(arguments, "certId")
			}, Run: d.certRenew},
			ai.LocalTool{Name: "storage_grow", Risk: "L2", Description: "把一个挂载点的文件系统扩展到所在分区或逻辑卷的全部空间（不能缩回）。", Parameters: object(map[string]any{"hostId": host, "mountpoint": str("挂载点，如 /data")}, "mountpoint"), Summary: func(arguments map[string]any) string {
				return "扩展文件系统 " + arg(arguments, "mountpoint") + " 到全部可用空间"
			}, Run: d.storageGrow},
			ai.LocalTool{Name: "storage_mount", Risk: "L2", Description: "挂载一个已格式化的分区（默认写入 fstab，写入前备份并检查）。不格式化磁盘；格式化只能在存储页手动做。", Parameters: object(map[string]any{"hostId": host, "device": str("设备，如 /dev/vdb1"), "mountpoint": str("挂载点"), "options": str("挂载选项，可选"), "persist": map[string]any{"type": "boolean", "description": "是否写入 fstab，默认是"}}, "device", "mountpoint"), Summary: func(arguments map[string]any) string {
				return "挂载 " + arg(arguments, "device") + " 到 " + arg(arguments, "mountpoint")
			}, Run: d.storageMount},
			ai.LocalTool{Name: "backup_restore", Risk: "L3", Description: "从备份恢复（覆盖目标现有内容，L3）。先用 backup_restore_plan 看计划；恢复前面板会先做安全备份。", Parameters: object(map[string]any{"artifactId": str("备份 ID"), "targetPath": str("恢复到的目录"), "targetDatabase": str("恢复到的数据库")}, "artifactId"), Prepare: d.prepareBackupRestore, Run: d.backupRestore},
		)
	}
	return tools
}

// moduleNeeds names what each module tool runs on.
func (d *Deps) moduleSupported(name string) (bool, bool) {
	switch name {
	case "site_list", "site_logs", "site_config_diff", "cron_list", "fw_rules", "port_reach", "cron_save", "fw_change":
		return d.Operations != nil, true
	case "cron_next_runs":
		return true, true
	case "db_list", "db_query", "db_explain", "db_slow_queries", "db_backup_now", "db_replication_status", "cron_history",
		"storage_overview", "storage_grow", "storage_mount", "cert_list", "site_cert_issue", "cert_renew",
		"backup_restore_plan", "backup_restore", "vm_list", "vm_power", "user_list":
		return d.PanelAPI != nil, true
	}
	return false, false
}

// ---- checks and undo for the module changes (A6) ----

func (d *Deps) moduleChangeContracts() map[string]changeContract {
	return map[string]changeContract{
		"cron_save": {
			verify: func(ctx context.Context, call ai.LocalCall, result any) ai.Verification {
				return d.verifyHostChange(ctx, cronSaveCall(call), result)
			},
			undo: func(call ai.LocalCall, result any) ai.UndoPlan { return undoHostChange(cronSaveCall(call), result) },
		},
		"fw_change": {
			verify: func(ctx context.Context, call ai.LocalCall, result any) ai.Verification {
				return d.verifyHostChange(ctx, fwCall(call), result)
			},
			undo: func(call ai.LocalCall, result any) ai.UndoPlan {
				action := strings.ToLower(arg(call.Arguments, "action"))
				if action != "open" && action != "close" {
					return ai.UndoPlan{}
				}
				inverse := map[string]string{"open": "close", "close": "open"}[action]
				if port, protocol, err := firewallPort(arg(call.Arguments, "port")); err == nil && inverse == "close" && protocol == "tcp" && lockoutPorts[port] != "" {
					return ai.UndoPlan{Reason: "这个端口关闭后可能连不上主机，不能一键关闭"}
				}
				verb := map[string]string{"open": "重新打开端口 ", "close": "关闭端口 "}[inverse]
				return ai.UndoPlan{Tool: "fw_change", Arguments: map[string]any{"hostId": firstNonEmpty(arg(call.Arguments, "hostId"), call.HostID), "action": inverse, "port": arg(call.Arguments, "port")}, Summary: verb + arg(call.Arguments, "port")}
			},
		},
		"db_backup_now":   {verify: verifyDatabaseBackup, noUndo: "新建的备份不改动现有数据，无需撤销；不需要时在数据库页删除"},
		"vm_power":        {verify: apiCallVerified, undo: undoVMPower},
		"site_cert_issue": {verify: apiCallVerified, noUndo: "签发的证书不能撤回；不需要时在网站的 SSL 设置里移除"},
		"cert_renew":      {verify: apiCallVerified, noUndo: "续期后的证书替换了旧证书，不能恢复旧证书"},
		"storage_grow":    {verify: apiCallVerified, noUndo: "文件系统扩容后不能缩回"},
		"storage_mount":   {verify: apiCallVerified, noUndo: "需要时在存储页卸载（fstab 在修改前已备份）"},
		"backup_restore":  {verify: apiCallVerified, noUndo: "恢复覆盖了目标；可以用恢复前自动做的安全备份回滚（备份中心 › 恢复记录 › 回滚）"},
	}
}

func undoVMPower(call ai.LocalCall, _ any) ai.UndoPlan {
	id := arg(call.Arguments, "instanceId")
	switch strings.ToLower(arg(call.Arguments, "action")) {
	case "start":
		return ai.UndoPlan{Tool: "vm_power", Arguments: map[string]any{"instanceId": id, "action": "stop"}, Summary: "关闭虚拟机 " + id}
	case "stop":
		return ai.UndoPlan{Tool: "vm_power", Arguments: map[string]any{"instanceId": id, "action": "start"}, Summary: "启动虚拟机 " + id}
	}
	return ai.UndoPlan{Reason: "重启不能撤销"}
}

package aitools

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/url"
	"regexp"
	"sort"
	"strings"
	"sync"

	"github.com/dapenginfo/server-panel-v4/contracts"
	"github.com/dapenginfo/server-panel-v4/internal/ai"
	"github.com/goccy/go-yaml"
)

// PanelAPI performs one panel API request as the given user through the
// panel's own gateway, so authentication, host permissions, read-only
// accounts, rate limits and auditing apply exactly as for the browser.
type PanelAPI func(ctx context.Context, userID, method, path string, query url.Values, body []byte) (status int, response []byte, err error)

// The panel_api tools turn the V8 contract into AI capabilities: every
// module the browser can use (files, databases, websites, cron, firewall,
// Docker, backups, software, deployments, …) is reachable without a
// hand-written tool per feature, and new routes become available as soon as
// they are added to the contract.

type apiOperation struct {
	Name    string
	Module  string
	Method  string
	Path    string
	Params  []string
	Request string
	Fields  map[string]string
}

type apiCatalog struct {
	modules    map[string][]apiOperation
	operations map[string]apiOperation
}

var (
	catalogOnce   sync.Once
	catalogValue  apiCatalog
	pathParameter = regexp.MustCompile(`\{([A-Za-z0-9_]+)\}`)
)

// Modules that manage the user's own identity, stored secrets or the AI
// itself stay out of the AI's reach.
var excludedModules = map[string]bool{"account": true, "session": true, "credential": true, "mcp": true, "ai": true, "runtime": true}

// Routes that move binary payloads, stream, mint tokens, set passwords or
// manage panel users.
var excludedPath = regexp.MustCompile(`(?i)(/download|/upload|/stream|^/ws/|/password|/mfa|enrollment-token|/tokens|/settings/export|/settings/import|/settings/ai|/auth/|/desktop/accounts/(create|password|test)|/site-ssl/upload|/https/certificate)`)

// Routes that reveal or take credentials: Secret values, kubeconfigs,
// registry passwords and S3 keys. The watch stream is excluded too; the K8s
// tools cover reads with redaction.
var excludedRoutes = map[string]bool{
	"k8s.secret.reveal": true, "k8s.clusters.create": true, "k8s.clusters.reconnect": true, "k8s.watch": true, "k8s.clusters.certificates.renew": true,
	// Blueprints have their own tools; a run always shows its plan card.
	"blueprints.list": true, "blueprints.runs": true, "blueprints.run.detail": true, "blueprints.run.retry": true, "blueprints.run.undo": true, "blueprints.plan": true, "blueprints.run": true,
	// Restore drills have their own tools; a drill always shows its card.
	"backups.policy.drills.run": true, "backups.policy.drills": true, "backups.drill.detail": true, "backups.drill.cancel": true, "backups.drill.cleanup": true, "backups.drill.sandboxes": true,
	"k8s.registries.plan": true, "k8s.registries.apply": true, "k8s.backups.target": true, "k8s.backups.target.delete": true,
}

func panelCatalog() apiCatalog {
	catalogOnce.Do(func() {
		catalogValue = apiCatalog{modules: map[string][]apiOperation{}, operations: map[string]apiOperation{}}
		type source struct {
			Name   string `yaml:"name"`
			Routes []struct {
				Name    string `yaml:"name"`
				Method  string `yaml:"method"`
				Path    string `yaml:"path"`
				Request string `yaml:"request"`
			} `yaml:"routes"`
			Schema map[string]struct {
				Fields map[string]string `yaml:"fields"`
			} `yaml:"schema"`
		}
		parsed := []source{}
		schema := map[string]map[string]string{}
		for _, data := range contracts.Sources() {
			var item source
			if yaml.Unmarshal(data, &item) != nil {
				continue
			}
			parsed = append(parsed, item)
			for name, definition := range item.Schema {
				schema[name] = definition.Fields
			}
		}
		for _, item := range parsed {
			module := strings.TrimSpace(item.Name)
			if module == "" {
				continue
			}
			for _, route := range item.Routes {
				method := strings.ToUpper(strings.TrimSpace(route.Method))
				if route.Name == "" || route.Path == "" || excludedPath.MatchString(route.Path) || excludedRoutes[route.Name] {
					continue
				}
				// Users, host groups and the security policy live in
				// modules (account, workflows) or under paths that are
				// otherwise closed; reopen them by name.
				if excludedModules[module] && !allowedRoute(route.Name) || strings.HasPrefix(route.Path, "/api/v8/users") && !allowedRoute(route.Name) {
					continue
				}
				module := routeModule(route.Name, module)
				switch method {
				case "GET", "POST", "PUT", "PATCH", "DELETE":
				default:
					continue
				}
				operation := apiOperation{Name: route.Name, Module: module, Method: method, Path: route.Path, Request: route.Request, Fields: schema[route.Request]}
				for _, match := range pathParameter.FindAllStringSubmatch(route.Path, -1) {
					operation.Params = append(operation.Params, match[1])
				}
				catalogValue.modules[module] = append(catalogValue.modules[module], operation)
				catalogValue.operations[route.Name] = operation
			}
		}
		for module := range catalogValue.modules {
			operations := catalogValue.modules[module]
			sort.Slice(operations, func(i, j int) bool { return operations[i].Name < operations[j].Name })
		}
	})
	return catalogValue
}

var destructiveOperation = regexp.MustCompile(`(?i)(delete|remove|uninstall|restore|reset|drop|kill|purge|destroy|wipe|format|revoke|rollback)`)

// operationRisk grades a call: reads are L1, changes L2, and anything that
// deletes, restores over or tears down state L3.
func operationRisk(operation apiOperation, body map[string]any) string {
	if operation.Method == "GET" {
		return "L1"
	}
	if operation.Method == "DELETE" || destructiveOperation.MatchString(operation.Name) {
		return "L3"
	}
	if action, _ := body["action"].(string); destructiveOperation.MatchString(action) {
		return "L3"
	}
	// A role change or the panel login policy can lock people out.
	if operation.Name == "users.update" || operation.Name == "settings.security.update" {
		return "L3"
	}
	return "L2"
}

func (d *Deps) panelAPITools(readOnlyRole bool) []ai.LocalTool {
	tools := []ai.LocalTool{
		{
			Name:     "panel_api_catalog",
			ReadOnly: true,
			Description: "查询面板全部功能接口目录。不带参数时列出所有模块（文件、数据库、网站/SSL、计划任务、安全/防火墙、Docker/Compose、备份、软件、部署、应用、监控、探针、端口映射、远程桌面、虚拟机等）；" +
				"带 module 或 query 时返回操作名、方法、路径参数和请求字段。网站、数据库、计划任务、防火墙、存储、证书、备份恢复、虚拟机和用户已有专用工具（site_*、db_*、cron_*、fw_*、storage_*、cert_*、backup_restore*、vm_*、user_list，用 find_tools 加载），优先用它们；没有专用工具的功能先用它找到操作，再用 panel_api_read 读取或 panel_api_call 执行。",
			Parameters: object(map[string]any{
				"module": str("可选，模块名，例如 hosts（文件、服务、进程、防火墙等主机功能）、database、sitessl、cron、docker、backup、software、security"),
				"query":  str("可选，按操作名或路径关键字过滤，例如 firewall、cron、ssl、file"),
			}),
			Run: d.apiCatalog,
		},
		{
			Name:        "panel_api_read",
			ReadOnly:    true,
			Description: "以当前用户身份调用一个只读（GET）面板接口并返回结果，例如列出文件、数据库、网站、计划任务、防火墙规则、备份记录。操作名来自 panel_api_catalog。",
			Parameters:  apiCallParameters(),
			Run: func(ctx context.Context, call ai.LocalCall) (any, error) {
				return d.apiCall(ctx, call, true)
			},
		},
	}
	if readOnlyRole {
		return tools
	}
	return append(tools, ai.LocalTool{
		Name:     "panel_api_call",
		ReadOnly: false,
		Risk:     "L2",
		Description: "以当前用户身份调用一个会修改状态的面板接口（POST/PUT/PATCH/DELETE），例如创建网站、申请 SSL、新建数据库或数据库用户、增删计划任务、修改防火墙规则、启停容器、执行备份、安装软件。" +
			"每次调用都需要用户确认；删除、卸载、恢复等为 L3 高危。先用 panel_api_catalog 确认操作名和字段，参数不确定时先用 panel_api_read 读取现状。",
		Parameters: apiCallParameters(),
		RiskFor: func(arguments map[string]any) string {
			operation, ok := panelCatalog().operations[arg(arguments, "operation")]
			if !ok {
				return "L2"
			}
			return operationRisk(operation, objectArg(arguments, "body"))
		},
		Prepare: d.prepareAPICall,
		Run: func(ctx context.Context, call ai.LocalCall) (any, error) {
			return d.apiCall(ctx, call, false)
		},
	})
}

func apiCallParameters() map[string]any {
	return object(map[string]any{
		"operation":  str("操作名，例如 database.databases（来自 panel_api_catalog）"),
		"pathParams": map[string]any{"type": "object", "description": "路径参数，例如 {\"hostId\":\"host-…\",\"database\":\"app\"}；已在界面选择主机时 hostId 可省略", "additionalProperties": map[string]any{"type": "string"}},
		"query":      map[string]any{"type": "object", "description": "可选，URL 查询参数", "additionalProperties": map[string]any{"type": "string"}},
		"body":       map[string]any{"type": "object", "description": "可选，请求体（JSON 对象），字段见 panel_api_catalog"},
		"reason":     str("为什么要做这个操作（显示在确认卡片上）"),
	}, "operation")
}

func (d *Deps) apiCatalog(_ context.Context, call ai.LocalCall) (any, error) {
	catalog := panelCatalog()
	module := strings.ToLower(arg(call.Arguments, "module"))
	query := strings.ToLower(arg(call.Arguments, "query"))
	if module == "" && query == "" {
		names := make([]string, 0, len(catalog.modules))
		for name := range catalog.modules {
			names = append(names, name)
		}
		sort.Strings(names)
		modules := make([]map[string]any, 0, len(names))
		for _, name := range names {
			sample := []string{}
			for i, operation := range catalog.modules[name] {
				if i == 6 {
					break
				}
				sample = append(sample, operation.Name)
			}
			modules = append(modules, map[string]any{"module": name, "operations": len(catalog.modules[name]), "examples": sample})
		}
		return map[string]any{"modules": modules, "next": "用 module 或 query 参数查看具体操作"}, nil
	}
	// Models name modules loosely ("database" for "databases", "host" for
	// "hosts") and search in several words or in Chinese; every word that
	// matches an operation's name, path or fields counts, and the best
	// matches come first.
	words := catalogWords(query)
	type scored struct {
		entry map[string]any
		score int
	}
	matches := []scored{}
	for name, operations := range catalog.modules {
		if module != "" && !moduleMatches(name, module) {
			continue
		}
		for _, operation := range operations {
			score := 1
			if len(words) > 0 {
				fields := make([]string, 0, len(operation.Fields))
				for field := range operation.Fields {
					fields = append(fields, field)
				}
				haystack := strings.ToLower(name + " " + operation.Name + " " + operation.Path + " " + strings.Join(fields, " "))
				score = 0
				for _, word := range words {
					if strings.Contains(haystack, word) {
						score++
					}
				}
				if score == 0 {
					continue
				}
			}
			entry := map[string]any{"operation": operation.Name, "method": operation.Method, "path": operation.Path, "risk": operationRisk(operation, nil)}
			if len(operation.Params) > 0 {
				entry["pathParams"] = operation.Params
			}
			if len(operation.Fields) > 0 {
				entry["body"] = operation.Fields
			}
			matches = append(matches, scored{entry, score})
		}
	}
	if len(matches) == 0 {
		// Not a failure: tell the model what exists so its next call lands.
		names := make([]string, 0, len(catalog.modules))
		for name := range catalog.modules {
			names = append(names, name)
		}
		sort.Strings(names)
		return map[string]any{"operations": []any{}, "modules": names, "hint": "没有匹配的操作。可用的 module 见 modules；query 用英文关键词（如 backup、user、firewall），多个词用空格分隔"}, nil
	}
	sort.SliceStable(matches, func(i, j int) bool {
		if matches[i].score != matches[j].score {
			return matches[i].score > matches[j].score
		}
		return matches[i].entry["operation"].(string) < matches[j].entry["operation"].(string)
	})
	entries := make([]map[string]any, len(matches))
	for i := range matches {
		entries[i] = matches[i].entry
	}
	return catalogPage(entries), nil
}

func catalogPage(matches []map[string]any) map[string]any {
	if len(matches) > 80 {
		return map[string]any{"operations": matches[:80], "total": len(matches), "hint": "结果太多，请加 query 缩小范围"}
	}
	return map[string]any{"operations": matches, "note": "字段类型后的 ? 表示可选"}
}

func moduleMatches(name, module string) bool {
	trim := func(value string) string { return strings.TrimSuffix(strings.TrimSpace(value), "s") }
	return name == module || trim(name) == trim(module) || strings.Contains(name, module) || strings.Contains(module, name)
}

// Chinese words models search with, mapped to the English the contracts use.
var catalogSynonyms = map[string][]string{
	"数据库": {"database"}, "用户": {"user"}, "备份": {"backup"}, "恢复": {"restore"}, "防火墙": {"firewall"},
	"网站": {"website", "site"}, "证书": {"ssl", "cert"}, "容器": {"docker", "container"}, "镜像": {"image"},
	"服务": {"service"}, "日志": {"log"}, "进程": {"process"}, "定时": {"cron"}, "计划任务": {"cron"},
	"文件": {"file"}, "磁盘": {"disk"}, "软件": {"software"}, "监控": {"monitor"}, "告警": {"alert"},
	"安全": {"security"}, "端口": {"port"}, "主机": {"host"}, "权限": {"permission"}, "密码": {"password"},
	"重启": {"restart"}, "启动": {"start"}, "停止": {"stop"}, "删除": {"delete"}, "创建": {"create"},
	"列表": {"list"}, "状态": {"status"}, "网络": {"network"}, "配置": {"config"}, "插件": {"plugin"},
}

func catalogWords(query string) []string {
	words := []string{}
	for _, word := range strings.FieldsFunc(strings.ToLower(query), func(r rune) bool {
		return r == ' ' || r == ',' || r == '，' || r == '.' || r == '/' || r == '_' || r == '-' || r == '|' || r == '、'
	}) {
		matched := false
		for chinese, english := range catalogSynonyms {
			if strings.Contains(word, chinese) {
				words = append(words, english...)
				matched = true
			}
		}
		if !matched {
			words = append(words, word)
		}
	}
	return words
}

type resolvedCall struct {
	operation apiOperation
	path      string
	hostID    string
	query     url.Values
	body      map[string]any
}

func (d *Deps) resolveAPICall(ctx context.Context, call ai.LocalCall, readOnly bool) (resolvedCall, error) {
	name := arg(call.Arguments, "operation")
	operation, ok := panelCatalog().operations[name]
	if !ok {
		return resolvedCall{}, fmt.Errorf("未知操作 %q；用 panel_api_catalog 查找正确的操作名", name)
	}
	if readOnly && operation.Method != "GET" {
		return resolvedCall{}, fmt.Errorf("%s 是 %s 操作，会修改状态，请改用 panel_api_call", name, operation.Method)
	}
	if !readOnly && operation.Method == "GET" {
		return resolvedCall{}, fmt.Errorf("%s 是只读操作，请改用 panel_api_read", name)
	}
	params := stringMapArg(call.Arguments, "pathParams")
	if params["hostId"] == "" && strings.TrimSpace(call.HostID) != "" {
		params["hostId"] = strings.TrimSpace(call.HostID)
	}
	path := operation.Path
	for _, param := range operation.Params {
		value := strings.TrimSpace(params[param])
		if value == "" {
			return resolvedCall{}, fmt.Errorf("缺少路径参数 %s（%s）", param, operation.Path)
		}
		path = strings.Replace(path, "{"+param+"}", url.PathEscape(value), 1)
	}
	resolved := resolvedCall{operation: operation, path: path, body: objectArg(call.Arguments, "body"), query: url.Values{}}
	for key, value := range stringMapArg(call.Arguments, "query") {
		resolved.query.Set(key, value)
	}
	// Host routes carry the host in the path; others (Docker stats, cron)
	// name it in the body or query.
	resolved.hostID = params["hostId"]
	if resolved.hostID == "" {
		if value, ok := resolved.body["hostId"].(string); ok {
			resolved.hostID = strings.TrimSpace(value)
		} else {
			resolved.hostID = strings.TrimSpace(resolved.query.Get("hostId"))
		}
	}
	if resolved.hostID != "" {
		switch d.hostAccess(ctx, resolved.hostID) {
		case ai.HostAIOff:
			return resolvedCall{}, errors.New("这台主机已关闭 AI 访问")
		case ai.HostAIReadOnly:
			if operation.Method != "GET" {
				return resolvedCall{}, errors.New("这台主机的 AI 访问为只读，不能执行修改操作")
			}
		}
	}
	return resolved, nil
}

func (d *Deps) prepareAPICall(ctx context.Context, call ai.LocalCall) (string, map[string]any, error) {
	resolved, err := d.resolveAPICall(ctx, call, false)
	if err != nil {
		return "", nil, err
	}
	summary := fmt.Sprintf("面板操作：%s\n%s %s", resolved.operation.Name, resolved.operation.Method, resolved.path)
	if len(resolved.query) > 0 {
		summary += "?" + resolved.query.Encode()
	}
	if len(resolved.body) > 0 {
		data, _ := json.MarshalIndent(maskAPIValue(resolved.body), "", "  ")
		summary += "\n请求内容：\n" + truncate(string(data), 2000)
	}
	if operationRisk(resolved.operation, resolved.body) == "L3" {
		summary += "\n风险：L3 高危（删除、卸载或覆盖数据，执行后难以恢复）"
	}
	if reason := arg(call.Arguments, "reason"); reason != "" {
		summary += "\n原因：" + reason
	}
	return summary, nil, nil
}

const apiResponseLimit = 48 << 10

func (d *Deps) apiCall(ctx context.Context, call ai.LocalCall, readOnly bool) (any, error) {
	if d.PanelAPI == nil {
		return nil, errors.New("panel API is unavailable")
	}
	resolved, err := d.resolveAPICall(ctx, call, readOnly)
	if err != nil {
		return nil, err
	}
	var body []byte
	if len(resolved.body) > 0 {
		body, _ = json.Marshal(resolved.body)
	}
	status, response, err := d.PanelAPI(ctx, call.UserID, resolved.operation.Method, resolved.path, resolved.query, body)
	if err != nil {
		return nil, err
	}
	var decoded any
	if json.Unmarshal(response, &decoded) != nil {
		decoded = truncate(string(bytes.TrimSpace(response)), 4000)
	}
	result := map[string]any{"status": status, "ok": status < 400, "result": maskAPIValue(decoded)}
	if status >= 400 {
		result["hint"] = "接口返回错误；根据 message 调整参数，或用 panel_api_catalog 核对字段"
	}
	if data, _ := json.Marshal(result); len(data) > apiResponseLimit {
		return map[string]any{"status": status, "ok": status < 400, "truncated": true, "result": truncate(string(data), apiResponseLimit), "hint": "结果过大已截断；请用 query 参数分页或过滤"}, nil
	}
	return result, nil
}

var secretKeys = map[string]bool{"password": true, "passwd": true, "newpassword": true, "oldpassword": true, "secret": true, "clientsecret": true, "secretkey": true, "token": true, "accesstoken": true, "refreshtoken": true, "sessiontoken": true, "privatekey": true, "keypem": true, "apikey": true, "authorization": true, "cookie": true, "passphrase": true}

var secretValue = regexp.MustCompile(`(?i)(-----BEGIN [A-Z ]*PRIVATE KEY-----|(^|[^a-z0-9])sk-[a-z0-9_-]{16,})`)

// maskAPIValue hides secret values from the model while keeping identifiers
// (credentialId, tokenId) it needs to pass back.
func maskAPIValue(value any) any {
	switch current := value.(type) {
	case map[string]any:
		out := make(map[string]any, len(current))
		for key, item := range current {
			normalized := strings.ToLower(strings.NewReplacer("_", "", "-", "").Replace(key))
			if secretKeys[normalized] {
				if text, ok := item.(string); ok && text == "" {
					out[key] = ""
				} else {
					out[key] = "[已隐藏]"
				}
				continue
			}
			out[key] = maskAPIValue(item)
		}
		return out
	case []any:
		out := make([]any, len(current))
		for i, item := range current {
			out[i] = maskAPIValue(item)
		}
		return out
	case string:
		if secretValue.MatchString(current) {
			return "[已隐藏]"
		}
	}
	return value
}

func objectArg(arguments map[string]any, key string) map[string]any {
	if value, ok := arguments[key].(map[string]any); ok {
		return value
	}
	return map[string]any{}
}

func stringMapArg(arguments map[string]any, key string) map[string]string {
	out := map[string]string{}
	for name, value := range objectArg(arguments, key) {
		switch typed := value.(type) {
		case string:
			out[name] = typed
		case float64, bool:
			out[name] = fmt.Sprint(typed)
		}
	}
	return out
}

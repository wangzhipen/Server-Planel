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
	"strconv"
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
	Name       string
	Module     string
	Method     string
	Path       string
	Params     []string
	Request    string
	Permission string
	Fields     map[string]string
	// Named nested definitions supplied directly by the same contracts.
	objects map[string]map[string]string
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
	// Rotation and raw key handling stay with the dedicated settings pages.
	"gitdeploy.secret": true, "k8s.builds.source.secret": true,
	"notifications.push.devices.add": true, "notifications.push.devices.remove": true,
	"settings.license.install": true,
	"hosts.asset-changes.ack":  true, // Only the actor may attest who made a change.
	"k8s.secret.reveal":        true, "k8s.clusters.create": true, "k8s.clusters.reconnect": true, "k8s.watch": true, "k8s.clusters.certificates.renew": true,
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
				Name       string `yaml:"name"`
				Method     string `yaml:"method"`
				Path       string `yaml:"path"`
				Request    string `yaml:"request"`
				Permission string `yaml:"permission"`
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
				operation := apiOperation{Name: route.Name, Module: module, Method: method, Path: route.Path, Request: route.Request, Permission: route.Permission, Fields: schema[route.Request]}
				switch operation.Name {
				case "settings.panel.update":
					operation.Fields = panelSettingsFields()
				case "aiops.settings.save":
					operation.Request = "AutopilotSettings"
					operation.Fields = autopilotFields()
				}
				for field, typ := range operation.Fields {
					base := strings.TrimSuffix(strings.TrimSuffix(typ, "?"), "[]")
					if fields := schema[base]; len(fields) > 0 && nestedRequestTypes[operation.Request][field] == nil {
						if operation.objects == nil {
							operation.objects = map[string]map[string]string{}
						}
						operation.objects[field] = fields
					}
				}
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

// Changes may contain an array of actions rather than a single verb.
func destructivePanelValue(v any) bool {
	switch x := v.(type) {
	case []any:
		for _, row := range x {
			if destructivePanelValue(row) {
				return true
			}
		}
	case map[string]any:
		for k, field := range x {
			switch strings.ToLower(k) {
			case "action", "operation", "method", "verb", "mode":
				if str, ok := field.(string); ok && destructiveOperation.MatchString(str) {
					return true
				}
			case "overwrite", "force", "purge", "delete", "remove", "reset", "drop":
				if field == true {
					return true
				}
			}
			if destructivePanelValue(field) {
				return true
			}
		}
	}
	return false
}

// operationRisk grades a call: reads are L1, changes L2, and anything that
// deletes, restores over or tears down state L3.
func operationRisk(operation apiOperation, body map[string]any) string {
	if readOperation(operation) {
		return "L1"
	}
	if operation.Method == "DELETE" || destructiveOperation.MatchString(operation.Name) {
		return "L3"
	}
	if operation.Name == "gitdeploy.deploy" && arg(body, "release") != "" {
		return "L3"
	}
	if destructivePanelValue(body) {
		return "L3"
	}
	// A role change or the panel login policy can lock people out.
	if operation.Name == "aiops.settings.save" || operation.Name == "notifications.channels.update" || operation.Name == "users.groups.set" || operation.Name == "users.host.grant" || operation.Name == "settings.panel.update" || operation.Name == "settings.modules.update" || operation.Name == "settings.system.update" || operation.Name == "settings.system.login.update" || operation.Name == "users.update" || operation.Name == "settings.security.update" || operation.Name == "settings.heartbeat.update" {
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
				"module": str("可选，模块名，例如 hosts（文件、终端、服务、进程等主机功能）、database、sitessl（网站与证书）、cron、docker、backup、software、security、workflows（审计与任务）、monitoring（监控与告警）。也接受 panel_module_map 的板块名（websites、files_terminal、audit、alerts_users 等）、常用别名（terminal、files、audit、alerts、网站、终端）和操作名前缀（terminal、files、audit）"),
				"query":  str("可选，按操作名、路径或字段关键字过滤，例如 firewall、cron、ssl、snippet；中文关键词（终端、收藏、审计等）会自动换成英文。完整操作名或带点的前缀（terminal.snippets）只返回这些操作"),
				"access": enum("按权限筛选，read 仅读取，write 仅变更", "read", "write"),
				"method": enum("按 HTTP 方法筛选", "GET", "POST", "PUT", "PATCH", "DELETE"),
				"page":   str("可选，结果带 hasMore=true 时用 page=2、3… 读后面的页"),
			}),
			Run: d.apiCatalog,
		},
		{
			Name:     "panel_api_read",
			ReadOnly: true,
			Description: "以当前用户身份调用一个只读面板接口并返回结果，例如列出文件、数据库、网站、计划任务、防火墙规则、备份记录。操作名来自 panel_api_catalog（readOnly 为 true 的操作；少数经审查无副作用的 POST 查询也在其中）。" +
				"列表较大时用 page/pageSize 分页；结果带 page.hasMore 时继续读下一页，带 truncated=true 时说明内容不完整，不能据此判断某项不存在。",
			Parameters: apiReadParameters(),
			Summary:    func(a map[string]any) string { return arg(a, "operation") },
			Validate:   func(ctx context.Context, c ai.LocalCall) error { _, e := d.resolveAPICall(ctx, c, true); return e },
			Run: func(ctx context.Context, call ai.LocalCall) (any, error) {
				return d.apiCall(ctx, call, true)
			},
		},
	}
	if readOnlyRole {
		return tools
	}
	return append(tools, ai.LocalTool{
		Name:      "panel_api_call",
		AlwaysAsk: true,
		Summary:   func(a map[string]any) string { return arg(a, "operation") },
		ReadOnly:  false,
		Risk:      "L2",
		Description: "以当前用户身份调用一个会修改状态的面板接口（POST/PUT/PATCH/DELETE），例如创建网站、申请 SSL、新建数据库或数据库用户、增删计划任务、修改防火墙规则、启停容器、执行备份、安装软件。" +
			"管理员自动模式下允许低风险的分组、标签和备份操作，其余需确认。批量增删改可用 panel_api_batch，items 填各次调用参数；删除、卸载、恢复等为 L3 高危。先用 panel_api_catalog 确认操作名和字段，参数不确定时先用 panel_api_read 读取现状。",
		Parameters: apiCallParameters(),
		RiskFor: func(arguments map[string]any) string {
			operation, ok := panelCatalog().operations[arg(arguments, "operation")]
			if !ok {
				return "L2"
			}
			return operationRisk(operation, objectArg(arguments, "body"))
		},
		Validate: func(ctx context.Context, c ai.LocalCall) error { _, err := d.resolveAPICall(ctx, c, false); return err },
		Prepare:  d.prepareAPICall,
		Run: func(ctx context.Context, call ai.LocalCall) (any, error) {
			return d.apiCall(ctx, call, false)
		},
	})
}

func apiCallParameters() map[string]any {
	return object(apiCallProperties(), "operation")
}

func apiCallProperties() map[string]any {
	return map[string]any{
		"operation":  str("操作名，例如 database.databases（来自 panel_api_catalog）"),
		"pathParams": map[string]any{"type": "object", "description": "路径参数，例如 {\"hostId\":\"host-…\",\"database\":\"app\"}；已在界面选择主机时 hostId 可省略", "additionalProperties": map[string]any{"type": "string"}},
		"query":      map[string]any{"type": "object", "description": "可选，URL 查询参数；接口认识哪些参数见 panel_api_catalog 的 query 字段，不认识的参数不会生效", "additionalProperties": map[string]any{"type": "string"}},
		"body":       map[string]any{"type": "object", "description": "可选，请求体（JSON 对象），字段见 panel_api_catalog"},
		"reason":     str("为什么要做这个操作（显示在确认卡片上）"),
	}
}

func apiReadParameters() map[string]any {
	properties := apiCallProperties()
	delete(properties, "reason")
	properties["page"] = integer("可选，第几页（从 1 开始）；结果里的列表按页返回，配合 pageSize")
	properties["pageSize"] = integer("可选，每页条数，默认 50，最大 200")
	properties["listField"] = str("可选，要分页的列表字段名，例如 checks、users；默认取结果里最长的列表")
	return object(properties, "operation")
}

func (d *Deps) apiCatalog(ctx context.Context, call ai.LocalCall) (any, error) {
	scope, err := d.controlScope(ctx, call, false)
	if err != nil {
		return nil, err
	}
	catalog := scope.routes(panelCatalog())
	access := strings.ToLower(arg(call.Arguments, "access"))
	method := strings.ToUpper(arg(call.Arguments, "method"))
	if access != "" || method != "" {
		if access != "" && access != "read" && access != "write" {
			return nil, errors.New("access 必须是 read 或 write")
		}
		switch method {
		case "", "GET", "POST", "PUT", "PATCH", "DELETE":
		default:
			return nil, errors.New("未知请求方法")
		}
		filtered := apiCatalog{modules: map[string][]apiOperation{}, operations: map[string]apiOperation{}}
		for m, ops := range catalog.modules {
			for _, op := range ops {
				if method != "" && op.Method != method || access == "read" && !readOperation(op) || access == "write" && readOperation(op) {
					continue
				}
				filtered.operations[op.Name] = op
				filtered.modules[m] = append(filtered.modules[m], op)
			}
		}
		catalog = filtered
	}
	module := strings.ToLower(strings.TrimSpace(arg(call.Arguments, "module")))
	if prefixes := pageOperationPrefixes[module]; len(prefixes) > 0 {
		catalog = filterPageOperations(catalog, prefixes)
		module = ""
		if arg(call.Arguments, "query") == "" {
			entries := make([]map[string]any, 0, len(catalog.operations))
			for _, op := range catalog.operations {
				entries = append(entries, catalogEntry(op))
			}
			sort.Slice(entries, func(i, j int) bool { return entries[i]["operation"].(string) < entries[j]["operation"].(string) })
			return catalogPage(entries, catalogPageArg(call)), nil
		}
	}
	query := strings.ToLower(arg(call.Arguments, "query"))
	if module == "设置" || module == "系统设置" || module == "面板设置" || module == "偏好设置" {
		module = "settings"
	}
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
			writes := 0
			for _, op := range catalog.modules[name] {
				if !readOperation(op) {
					writes++
				}
			}
			entry := map[string]any{"module": name, "operations": len(catalog.modules[name]), "readRoutes": len(catalog.modules[name]) - writes, "changeRoutes": writes, "examples": sample}
			if aliases := moduleAliasesOf(name); len(aliases) > 0 {
				entry["aliases"] = aliases
			}
			if prefixes := modulePrefixes(catalog.modules[name]); len(prefixes) > 0 {
				entry["prefixes"] = prefixes
			}
			modules = append(modules, entry)
		}
		return map[string]any{"modules": modules, "next": "用 module 或 query 参数查看具体操作；module 也接受别名和操作名前缀（例如 terminal、files、audit）"}, nil
	}
	// Models name modules loosely ("database" for "databases", "host" for
	// "hosts", the module map's "websites" for "sitessl", "terminal" for the
	// terminal.* operations under hosts) and search in several words or in
	// Chinese; every word that matches an operation's name, path or fields
	// counts, and the best matches come first.
	resolved := resolveCatalogModules(module)
	// Operations whose name starts with the module word (terminal.* for
	// module=terminal or 终端) come first inside a large module like hosts.
	prefixWords := []string{}
	if module != "" {
		prefixWords = append([]string{module}, catalogWords(module)...)
	}
	// An operation name or a dotted prefix of one ("terminal.snippets",
	// "terminal.snippets.list") means exactly those operations: splitting it
	// into words used to pull in every hosts operation, because "terminal" is
	// an alias of the hosts module.
	if exact := exactCatalogMatches(catalog, strings.TrimSpace(query)); len(exact) > 0 {
		if module != "" {
			kept := exact[:0]
			for _, item := range exact {
				name, _ := item["operation"].(string)
				op := catalog.operations[name]
				if resolved[op.Module] || operationPrefixMatches(name, module) {
					kept = append(kept, item)
				}
			}
			exact = kept
		}
		return catalogPage(exact, catalogPageArg(call)), nil
	}
	if _, exists := panelCatalog().operations[strings.TrimSpace(query)]; exists {
		return catalogPage(nil, 1), nil
	}
	words := catalogWords(query)
	type scored struct {
		entry  map[string]any
		score  int
		direct bool
		hits   int
	}
	matches := []scored{}
	// allHits: some operation names every word itself; then the search
	// reads as AND and the partial matches are dropped.
	anyDirect, allHits := false, false
	for name, operations := range catalog.modules {
		for _, operation := range operations {
			prefixed := false
			for _, word := range prefixWords {
				if operationPrefixMatches(operation.Name, word) {
					prefixed = true
				}
			}
			if module != "" && !resolved[name] && !prefixed {
				continue
			}
			score := 1
			if len(words) > 0 {
				fields := make([]string, 0, len(operation.Fields))
				for field := range operation.Fields {
					fields = append(fields, field)
				}
				for _, param := range routeQueryParams[operation.Name] {
					fields = append(fields, param.Name)
				}
				// A word that names the operation itself (its name, path or
				// fields) counts double; one that only names its module
				// counts once and never alone when other operations match
				// directly, so "terminal snippets" lists the snippet
				// operations and not the whole hosts module.
				own := strings.ToLower(operation.Name + " " + operation.Path + " " + strings.Join(fields, " "))
				owner := strings.ToLower(name + " " + strings.Join(moduleAliasesOf(name), " "))
				score = 0
				direct, hits := false, 0
				for _, word := range words {
					switch {
					case strings.Contains(own, word):
						score += 2
						direct = true
						hits++
					case strings.Contains(owner, word):
						score++
					}
				}
				if score == 0 {
					continue
				}
				if prefixed {
					score += 2
				}
				anyDirect = anyDirect || direct
				allHits = allHits || (len(words) > 1 && hits == len(words))
				matches = append(matches, scored{catalogEntry(operation), score, direct, hits})
				continue
			}
			if prefixed {
				score += 2
			}
			matches = append(matches, scored{catalogEntry(operation), score, true, 0})
		}
	}
	if anyDirect {
		kept := matches[:0]
		for _, match := range matches {
			if match.direct && (!allHits || match.hits == len(words)) {
				kept = append(kept, match)
			}
		}
		matches = kept
	}
	if len(matches) == 0 {
		// Not a failure: tell the model what exists so its next call lands.
		names := make([]string, 0, len(catalog.modules))
		for name := range catalog.modules {
			names = append(names, name)
		}
		sort.Strings(names)
		return map[string]any{"operations": []any{}, "modules": names, "aliases": catalogModuleAliases, "hint": "没有匹配的操作。可用的 module 见 modules，别名见 aliases；query 用英文关键词（如 backup、user、firewall），多个词用空格分隔"}, nil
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
	page := catalogPage(entries, catalogPageArg(call))
	if module != "" && len(resolved) > 0 {
		names := make([]string, 0, len(resolved))
		for name := range resolved {
			names = append(names, name)
		}
		sort.Strings(names)
		if len(names) > 1 || names[0] != module {
			page["resolvedModules"] = names
		}
	}
	return page, nil
}

// catalogEntry is how one operation is shown: which module holds it, how to
// call it, the query parameters its handler reads and the request fields.
func catalogEntry(operation apiOperation) map[string]any {
	entry := map[string]any{"operation": operation.Name, "module": operation.Module, "method": operation.Method, "path": operation.Path, "risk": operationRisk(operation, nil)}
	if readOperation(operation) {
		entry["readOnly"], entry["tool"] = true, "panel_api_read"
		if operation.Method != "GET" {
			entry["note"] = reviewedReadPosts[operation.Name]
		}
	} else {
		entry["readOnly"], entry["tool"] = false, "panel_api_call"
		entry["approval"] = "admin"
	}
	if len(operation.Params) > 0 {
		entry["pathParams"] = operation.Params
	}
	if query := queryContract(operation.Name); query != nil {
		entry["query"] = query
	}
	if len(operation.Fields) > 0 {
		entry["body"] = operation.Fields
		nested := nestedBody(operation.Request)
		for name, fields := range operation.objects {
			if nested == nil {
				nested = map[string]any{}
			}
			nested[name] = fields
		}
		if len(nested) > 0 {
			entry["bodyObjects"] = nested
		}
	}
	if operation.Name == "settings.system.update" || operation.Name == "settings.system.login.update" || operation.Name == "settings.security.update" || operation.Name == "settings.modules.update" {
		entry["note"] = "先读取 " + strings.TrimSuffix(operation.Name, ".update") + " 并保留未变字段，整份保存。"
	}
	switch operation.Name {
	case "wireguard":
		entry["note"] = "生成一次性客户端配置的 addPeer 仅在专用页面操作。"
	case "notifications.channels.update":
		entry["note"] = "会替换整张渠道表，先读取并保留其他渠道。已有渠道按原 ID 匹配，保留地址和密钥时留空，勿复制脱敏文本或运行统计。"
	case "settings.security.update":
		entry["note"] = "先读 settings.security 并保留各字段。已设置隐藏入口时请在安全设置页操作。"
	case "aiops.settings.save":
		entry["note"] = "先读取 aiops.settings，完整提交简报、交接、周报、静默、升级和自治设置。请保留未修改的字段。"
	case "hosts.operations":
		entry["note"] = "pathParams.area 必须与 body.area 一致。计划任务可用 cron_save，防火墙用 fw_change；终止进程（area=processes, action=terminate）必须同时提供 pid、进程名 name 和 confirm=true，防止审批期间进程号复用。"
	case "settings.panel.update":
		entry["note"] = "此接口整份替换。先读取 settings.panel，保留未改字段，按完整字段提交。缩短留存期可能清除历史。"
	case "settings.heartbeat.update":
		entry["note"] = "启用后会向目标地址发起请求。请先核对地址，带密钥的回调在设置页配置。"
	}
	if meaning := responseNotes[operation.Name]; meaning != "" {
		entry["responseNote"] = meaning
	}
	return entry
}

// responseNotes explain response fields whose meaning is easy to misread.
var responseNotes = map[string]string{
	"hostgroups.list": "groups 是分组定义，tags 是标签定义；hosts 只列出至少绑定了一个分组或标签的可见主机（每项是主机 ID 和它的分组、标签），不是全量主机，也不是某个分组里的主机。hosts 为空只说明还没有主机绑定分组或标签，全量主机用 hosts.list 读取",
	"backups.drills":  "带 policyId 时列出该策略的演练记录；不带时列出所有可见策略最近的演练（最多 200 条，新的在前）",
}

// queryContract describes the URL query parameters of an operation: the
// names its handler reads, their defaults and, where it matters, what they
// accept. An empty object means the handler reads none, so a "limit" or
// "page" sent to it does nothing. nil means the route could not be scanned.
func queryContract(name string) map[string]string {
	params, scanned := routeQueryParams[name]
	if !scanned {
		return nil
	}
	out := map[string]string{}
	for _, param := range params {
		text := "string?"
		if note := queryNotes[name+"."+param.Name]; note != "" {
			text = note
		} else if param.Default != "" {
			text = "string?，默认 " + param.Default
		}
		out[param.Name] = text
	}
	return out
}

// queryNotes spell out the query parameters a call cannot be built without.
var queryNotes = map[string]string{
	"database.connection.engine": "string，必填：mysql 或 postgresql",
	"dbpitr.settings.engine":     "string，必填：mysql 或 postgresql",
}

// catalogPage returns one page of matches that fits the response budget.
// Pages are cut by size, so page N starts where page N-1 stopped; a page
// past the end says so instead of repeating the last one.
func catalogPage(matches []map[string]any, page int) map[string]any {
	const note = "字段类型后的 ? 表示可选；query 列出接口认识的查询参数，空对象表示不接受查询参数；readOnly 为 true 的用 panel_api_read"
	if page < 1 {
		page = 1
	}
	start := 0
	for current := 1; ; current++ {
		end := catalogPageEnd(matches, start)
		if current == page {
			out := map[string]any{"operations": matches[start:end], "total": len(matches), "returned": end - start, "page": page, "note": note}
			if end < len(matches) {
				out["hasMore"], out["complete"], out["truncated"] = true, false, true
				out["hint"] = fmt.Sprintf("按相关度排序，这一页列出第 %d 到 %d 个（共 %d 个）；用 page=%d 读下一页，或加 query 缩小范围，没列出的操作不代表不存在", start+1, end, len(matches), page+1)
			} else {
				out["hasMore"], out["complete"] = false, page == 1
			}
			return out
		}
		if end >= len(matches) {
			return map[string]any{"operations": []map[string]any{}, "total": len(matches), "returned": 0, "page": page, "hasMore": false, "complete": false, "note": note, "hint": fmt.Sprintf("只有 %d 页", current)}
		}
		start = end
	}
}

func catalogPageEnd(matches []map[string]any, start int) int {
	size, end := 0, start
	for end < len(matches) {
		data, _ := json.Marshal(matches[end])
		if end-start == 80 || (end > start && size+len(data) > apiResponseBudget-2048) {
			break
		}
		size += len(data)
		end++
	}
	return end
}

func catalogPageArg(call ai.LocalCall) int {
	page, _ := strconv.Atoi(strings.TrimSpace(arg(call.Arguments, "page")))
	return page
}

// exactCatalogMatches lists the operations a dotted operation name or name
// prefix refers to. A single word can also be a complete operation name.
func exactCatalogMatches(catalog apiCatalog, query string) []map[string]any {
	query = strings.ToLower(query)
	if strings.ContainsAny(query, " ,，") {
		return nil
	}
	if !strings.Contains(query, ".") {
		for name, op := range catalog.operations {
			if strings.EqualFold(name, query) {
				return []map[string]any{catalogEntry(op)}
			}
		}
		return nil
	}
	query = strings.TrimSuffix(strings.TrimSuffix(query, "*"), ".")
	names := []string{}
	byName := map[string]apiOperation{}
	for _, operations := range catalog.modules {
		for _, operation := range operations {
			name := strings.ToLower(operation.Name)
			if name == query || strings.HasPrefix(name, query+".") {
				names = append(names, operation.Name)
				byName[operation.Name] = operation
			}
		}
	}
	sort.Strings(names)
	out := make([]map[string]any, 0, len(names))
	for _, name := range names {
		out = append(out, catalogEntry(byName[name]))
	}
	return out
}

func moduleMatches(name, module string) bool {
	trim := func(value string) string { return strings.TrimSuffix(strings.TrimSpace(value), "s") }
	return name == module || trim(name) == trim(module) || strings.Contains(name, module) || strings.Contains(module, name)
}

// catalogModuleAliases map the names people and the module map use to the
// catalog modules that hold those operations (audit F-01, F-02).
var catalogModuleAliases = map[string][]string{
	"设置": {"settings"}, "系统设置": {"settings"}, "面板设置": {"settings"}, "偏好设置": {"settings"}, "主机标签": {"hostgroups"}, "标签": {"hostgroups"}, "通知": {"system", "workflows", "monitoring"}, "notifications": {"system", "workflows"}, "通知渠道": {"system"}, "通知设置": {"system"}, "主机分组": {"hostgroups"}, "分组": {"hostgroups"}, "主机账户": {"host_accounts"}, "端口": {"hosts", "portmap"}, "进程": {"hosts"}, "服务": {"hosts"}, "传输": {"hosts"}, "容器编排": {"docker"}, "探针": {"probe"}, "部署": {"deployment"}, "插件": {"plugin"}, "存储": {"storage"},
	"websites": {"sitessl"}, "website": {"sitessl"}, "site": {"sitessl"}, "sites": {"sitessl"}, "ssl": {"sitessl"}, "cert": {"sitessl"}, "certs": {"sitessl"}, "certificates": {"sitessl"}, "网站": {"sitessl"}, "证书": {"sitessl"},
	"files": {"hosts"}, "file": {"hosts"}, "terminal": {"hosts"}, "term": {"hosts"}, "files_terminal": {"hosts"}, "文件": {"hosts"}, "终端": {"hosts"}, "命令": {"hosts"},
	"audit": {"workflows"}, "audits": {"workflows"}, "logs": {"workflows"}, "tasks": {"workflows"}, "审计": {"workflows"}, "日志": {"workflows"}, "任务": {"workflows"},
	"alerts": {"monitoring"}, "alert": {"monitoring"}, "告警": {"monitoring"}, "监控": {"monitoring"},
	"alerts_users": {"monitoring", "users", "hostgroups", "settings"},
	"network":      {"probe", "portmap"}, "probes": {"probe"}, "拨测": {"probe"}, "端口映射": {"portmap"},
	"databases": {"database", "dbreplica"}, "db": {"database", "dbreplica"}, "数据库": {"database", "dbreplica"},
	"backups": {"backup"}, "备份": {"backup"},
	"vm": {"vmlab"}, "vms": {"vmlab"}, "虚拟机": {"vmlab"},
	"desktop": {"remote_desktop"}, "远程桌面": {"remote_desktop"},
	"vm_desktop": {"vmlab", "remote_desktop"},
	"apps":       {"appcenter", "hostapps"}, "应用": {"appcenter", "hostapps"},
	"firewall": {"security"}, "防火墙": {"security"}, "安全": {"security"},
	"cluster": {"k8s"}, "kubernetes": {"k8s"}, "集群": {"k8s"},
	"容器": {"docker"}, "compose": {"docker"},
	"计划任务": {"cron"}, "定时": {"cron"},
	"accounts": {"host_accounts", "users"}, "用户": {"users", "host_accounts"},
	"groups": {"hostgroups"}, "plugins": {"plugin"}, "软件": {"software", "market"}, "市场": {"market"}, "磁盘": {"storage"},
	"deploy": {"deployment"}, "deployments": {"deployment"}, "operations": {"sitessl", "database", "cron"},
}

// resolveCatalogModules turns a module argument into the catalog modules it
// names: the module itself, a loose spelling of it, or an alias.
func resolveCatalogModules(module string) map[string]bool {
	out := map[string]bool{}
	if module == "" {
		return out
	}
	for name := range panelCatalog().modules {
		if moduleMatches(name, module) {
			out[name] = true
		}
	}
	for _, name := range catalogModuleAliases[module] {
		out[name] = true
	}
	// The module map's own board names resolve to the modules it points at.
	for _, board := range allPanelModules() {
		if board.Module == module {
			for _, name := range board.APIModules() {
				out[name] = true
			}
		}
	}
	return out
}

func moduleAliasesOf(module string) []string {
	out := []string{}
	for alias, targets := range catalogModuleAliases {
		for _, target := range targets {
			if target == module && alias != module {
				out = append(out, alias)
			}
		}
	}
	sort.Strings(out)
	return out
}

// modulePrefixes are the operation-name prefixes inside a module that are
// not the module's own name (terminal.*, files.* under hosts), so the
// overview shows where they live.
func modulePrefixes(operations []apiOperation) []string {
	seen := map[string]bool{}
	for _, operation := range operations {
		prefix, _, _ := strings.Cut(operation.Name, ".")
		if prefix != "" && prefix != operation.Module && !moduleMatches(operation.Module, prefix) {
			seen[prefix] = true
		}
	}
	out := make([]string, 0, len(seen))
	for prefix := range seen {
		out = append(out, prefix)
	}
	sort.Strings(out)
	return out
}

// operationPrefixMatches lets module=terminal find terminal.snippets.* in
// the hosts module.
func operationPrefixMatches(operation, module string) bool {
	operation, module = strings.ToLower(operation), strings.ToLower(module)
	if strings.Contains(module, ".") {
		return operation == module || strings.HasPrefix(operation, module+".")
	}
	prefix, _, _ := strings.Cut(operation, ".")
	trim := func(value string) string { return strings.TrimSuffix(value, "s") }
	return prefix != "" && (prefix == module || trim(prefix) == trim(module))
}

// Chinese words models search with, mapped to the English the contracts use.
var catalogSynonyms = map[string][]string{
	"设置": {"settings"}, "心跳": {"heartbeat"}, "修改": {"update"}, "标签": {"hosttag"}, "通知": {"notification"}, "登录页": {"login"}, "模块": {"modules"},
	"数据库": {"database"}, "用户": {"user"}, "备份": {"backup"}, "恢复": {"restore"}, "防火墙": {"firewall"},
	"网站": {"website", "site"}, "证书": {"ssl", "cert"}, "容器": {"docker", "container"}, "镜像": {"image"},
	"服务": {"service"}, "日志": {"log"}, "进程": {"process"}, "定时": {"cron"}, "计划任务": {"cron"},
	"文件": {"file"}, "磁盘": {"disk"}, "软件": {"software"}, "监控": {"monitor"}, "告警": {"alert"},
	"安全": {"security"}, "端口": {"port"}, "主机": {"host"}, "权限": {"permission"}, "密码": {"password"},
	"重启": {"restart"}, "启动": {"start"}, "停止": {"stop"}, "删除": {"delete"}, "创建": {"create"},
	"列表": {"list"}, "状态": {"status"}, "网络": {"network"}, "配置": {"config"}, "插件": {"plugin"},
	"终端": {"terminal"}, "收藏": {"snippet"}, "命令": {"terminal", "snippet", "script"}, "脚本": {"script"},
	"审计": {"audit"}, "虚拟机": {"vmlab"}, "远程桌面": {"desktop"}, "拨测": {"probe"}, "映射": {"portmap"},
	"分组": {"hostgroup"}, "集群": {"k8s"}, "部署": {"deploy"}, "录像": {"recording"}, "回收站": {"trash"},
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

// reviewedReadPosts are POST routes whose handlers were read and found to
// only read (audit F-05): their request carries the host and filters in a
// body, nothing is written, so they go through panel_api_read without a
// change confirmation. Anything not listed keeps its POST grading.
var reviewedReadPosts = map[string]string{
	"cron.status":           "POST 只因参数在请求体里；只读取主机上的计划任务运行记录（已审查无副作用）",
	"cron.log":              "POST 只因参数在请求体里；只读取一个任务日志的末尾若干行（已审查无副作用）",
	"cron.history":          "POST 只因参数在请求体里；只读取一个任务的运行历史（已审查无副作用）",
	"docker.stats":          "POST 只因参数在请求体里；只采样容器的资源占用（已审查无副作用）",
	"desktop.accounts":      "POST 只因参数在请求体里；只列出主机上的桌面登录账号（已审查无副作用）",
	"services.unit.preview": "POST 只因参数在请求体里；只在面板内生成 systemd 单元文件预览，不碰主机（已审查无副作用）",
	"database.sql.inspect":  "POST 只因参数在请求体里；只在面板内分析 SQL 的风险，不执行（已审查无副作用）",
}

// readOperation is true for GET routes and the reviewed read-only POSTs.
func readOperation(operation apiOperation) bool {
	if operation.Method == "GET" {
		return true
	}
	_, reviewed := reviewedReadPosts[operation.Name]
	return reviewed && operation.Method == "POST"
}

type resolvedCall struct {
	operation       apiOperation
	path            string
	hostID          string
	query           url.Values
	body            map[string]any
	settingsVersion string
	processStarted  string
}

func (d *Deps) resolveAPICall(ctx context.Context, call ai.LocalCall, readOnly bool) (resolvedCall, error) {
	name := arg(call.Arguments, "operation")
	operation, ok := panelCatalog().operations[name]
	if !ok {
		return resolvedCall{}, fmt.Errorf("未知操作 %q；用 panel_api_catalog 查找正确的操作名", name)
	}
	if readOnly && !readOperation(operation) {
		return resolvedCall{}, fmt.Errorf("%s 是 %s 操作，会修改状态，请改用 panel_api_call", name, operation.Method)
	}
	if !readOnly && readOperation(operation) {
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
		if value == "." || value == ".." || strings.ContainsAny(value, "/\\\r\n") {
			return resolvedCall{}, fmt.Errorf("无效路径参数 %s", param)
		}
		path = strings.Replace(path, "{"+param+"}", url.PathEscape(value), 1)
	}
	resolved := resolvedCall{operation: operation, path: path, body: objectArg(call.Arguments, "body"), query: url.Values{}}
	if !readOnly {
		if operation.Name == "hosts.operations" && (arg(resolved.body, "area") != params["area"] || arg(resolved.body, "action") == "") {
			return resolvedCall{}, errors.New("参数名或值无效")
		}
		for key := range call.Arguments {
			switch key {
			case "operation", "body", "query", "pathParams", "reason", "hostId", settingsVersionKey, processStartedKey:
			default:
				return resolvedCall{}, fmt.Errorf("未知变更参数 %s", key)
			}
		}
		if _, guarded := settingsSnapshotKeys[name]; guarded && d.PanelAPI != nil {
			if call.Role != "admin" || call.UserID == "" {
				return resolvedCall{}, ai.ErrActionDenied
			}
			version, err := d.currentSettingsVersion(ctx, call.UserID, operation)
			if err != nil {
				return resolvedCall{}, err
			}
			resolved.settingsVersion = version
			if prior, present := call.Arguments[settingsVersionKey]; present && prior != version {
				return resolvedCall{}, errSettingsChanged
			}
		}
		if operation.Name == "settings.heartbeat.update" {
			if endpoint := arg(resolved.body, "url"); endpoint != "" {
				u, err := url.Parse(endpoint)
				if err != nil || u.Host == "" || u.User != nil || u.RawQuery != "" || u.Fragment != "" || (u.Scheme != "https" && u.Scheme != "http") {
					return resolvedCall{}, errors.New("包含凭据或查询参数的心跳地址请在设置页配置")
				}
			}
		}
	}
	if operation.Name == "settings.heartbeat.update" {
		if enabled, ok := resolved.body["enabled"].(bool); enabled && arg(resolved.body, "url") == "" {
			return resolvedCall{}, errors.New("启用心跳需要 URL")
		} else if !ok {
			return resolvedCall{}, errors.New("心跳设置需要 enabled 布尔值")
		}
		if _, ok := resolved.body["url"].(string); !ok {
			return resolvedCall{}, errors.New("请明确提供心跳 URL 或关闭时传入空字符串")
		}
	}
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
	if err := d.checkAPITargets(ctx, call, resolved); err != nil {
		return resolvedCall{}, err
	}
	if resolved.hostID != "" {
		switch d.hostAccess(ctx, resolved.hostID) {
		case ai.HostAIFull:
		case ai.HostAIOff:
			return resolvedCall{}, errors.New("这台主机已关闭 AI 访问")
		case ai.HostAIReadOnly:
			if !readOperation(operation) {
				return resolvedCall{}, errors.New("这台主机的 AI 访问为只读，不能执行修改操作")
			}
		default:
			return resolvedCall{}, ai.ErrHostAIOff
		}
	}
	if operation.Name == "hosts.operations" && strings.EqualFold(arg(resolved.body, "area"), "processes") && strings.EqualFold(arg(resolved.body, "action"), "terminate") {
		started, err := d.checkProcessIdentity(ctx, call, resolved)
		if err != nil {
			return resolvedCall{}, err
		}
		resolved.processStarted = started
	}
	return resolved, nil
}

func (d *Deps) prepareAPICall(ctx context.Context, call ai.LocalCall) (string, map[string]any, error) {
	if _, provided := call.Arguments[processStartedKey]; provided {
		return "", nil, ai.ErrActionDenied
	}
	if _, provided := call.Arguments[settingsVersionKey]; provided {
		return "", nil, ai.ErrActionDenied
	}
	resolved, err := d.resolveAPICall(ctx, call, false)
	if err != nil {
		return "", nil, err
	}
	summary := fmt.Sprintf("面板操作：%s · %s\n%s %s", resolved.operation.Name, operationRisk(resolved.operation, resolved.body), resolved.operation.Method, resolved.path)
	if len(resolved.query) > 0 {
		display := url.Values{}
		for k, values := range resolved.query {
			for _, value := range values {
				clean := maskAPIValue(map[string]any{k: value}).(map[string]any)
				display.Add(k, fmt.Sprint(clean[k]))
			}
		}
		summary += "?" + display.Encode()
	}
	if len(resolved.body) > 0 {
		body := maskAPIValue(resolved.body)
		if resolved.operation.Name == "notifications.channels.update" || resolved.operation.Name == "notifications.webhook.save" {
			body = hideNotificationEndpoints(body)
		}
		data, err := json.Marshal(body)
		if err != nil || len(data) > 6000 {
			return "", nil, errors.New("变更内容无法完整预览，请拆分或改用专用工具")
		}
		summary += "\n请求内容：" + string(data)
	}
	if resolved.processStarted != "" {
		summary += "\n进程启动时间：" + resolved.processStarted
	}
	if hazard := operationHazard(resolved.operation, resolved.body); hazard != "" {
		summary += "\n危险提示：" + hazard
	}
	if operationRisk(resolved.operation, resolved.body) == "L3" {
		summary += "\n风险：L3 高危（删除、卸载或覆盖数据，执行后难以恢复）"
	}
	if reason := arg(call.Arguments, "reason"); reason != "" {
		summary += "\n原因：" + truncate(strings.Join(strings.Fields(reason), " "), 300)
	}
	if len(summary) > 12000 {
		return "", nil, errors.New("变更超出预览上限，请拆分确认")
	}
	// Persist an immutable snapshot. A later caller cannot mutate the
	// approved body via a map shared with an in-memory action.
	raw, err := json.Marshal(call.Arguments)
	if err != nil || len(raw) > 16384 {
		return "", nil, errors.New("变更内容过长")
	}
	var frozen map[string]any
	if err = json.Unmarshal(raw, &frozen); err != nil {
		return "", nil, err
	}
	if resolved.processStarted != "" {
		frozen[processStartedKey] = resolved.processStarted
	}
	if resolved.settingsVersion != "" {
		frozen[settingsVersionKey] = resolved.settingsVersion
	}
	return summary, frozen, nil
}

// apiResponseBudget keeps one panel_api result inside what the assistant is
// shown of a tool result (see toolEvidenceLimit in internal/ai), so the
// tool pages a list itself instead of the result being cut blindly.
const apiResponseBudget = 14 << 10

// operationHazard returns a concrete domain-specific operational warning for
// high-impact panel operations so confirmation cards explicitly explain blast
// radius, full-replacement semantics, lockout risks, or PID reuse checks.
func operationHazard(op apiOperation, body map[string]any) string {
	switch op.Name {
	case "notifications.channels.update":
		return "整表替换通知渠道，未包含在列表中的现有渠道与订阅将被移除"
	case "logsearch.host.sources.update":
		return "整份替换目标主机的日志采集来源配置"
	case "auditdetect.rules.update":
		return "整份保存审计检测规则，未包含的规则可能被重置"
	case "users.groups.set":
		return "整组替换用户的主机分组授权，提交前请对照原有授权范围"
	case "users.update", "users.host.grant", "users.host.revoke":
		return "角色或主机授权变更即时生效，请核对旧角色与有效授权范围"
	case "settings.security.update":
		return "整份保存安全策略，来源网段或会话策略不当可能锁定当前管理员登录"
	case "settings.panel.update":
		return "整份保存 14 项常规设置，缩短留存期可能清理历史监控或日志数据"
	case "settings.modules.update", "settings.system.update", "settings.system.login.update", "aiops.settings.save":
		return "整份覆盖保存全站配置，请确认未改字段已按最新原值保留"
	case "security.isolate", "security.fleetban.ban", "security.fail2banBan", "security.policy.save":
		return "安全隔离、封禁或策略修改可能立即阻断当前管理端口、SSH 或 Agent 连接"
	case "portmap.disable_all":
		return "将停用全部端口映射规则，影响范围大于单条规则"
	case "wireguard":
		return "修改隧道接口或节点配置可能中断当前隧道连接"
	case "storage.format", "storage.grow":
		return "磁盘格式化或扩容不可逆且无统一撤销，请确认设备容量、挂载点与占用状态"
	case "docker.cleanup.run", "docker.volume.remove":
		return "清理容器资源或删除数据卷不可恢复，请确认受影响的卷未被业务占用"
	case "files.trash.purge", "recovery.purge":
		return "永久清理回收站数据不可恢复，与移入回收站不同"
	case "audit.retention.prune":
		return "缩短审计保留或清理历史审计证据不可逆，请确认受影响时间段"
	case "database.restore", "backups.restore.execute", "dbpitr.restore":
		return "恢复操作将覆盖目标库或目录现有数据，受理后须核实任务终态与数据可用性"
	case "compose.save", "compose.env":
		return "保存 Compose 编排或环境变量可能触发关联服务重建"
	case "hosts.operations":
		if strings.EqualFold(arg(body, "area"), "processes") && strings.EqualFold(arg(body, "action"), "terminate") {
			return "审批期间进程号（PID）可能被系统复用，执行前将核对进程名、启动时间和 PID"
		}
		if strings.EqualFold(arg(body, "area"), "firewall") {
			return "防火墙变更可能影响当前管理端口与 SSH 连接，请确认放行规则"
		}
	}
	return ""
}

func (d *Deps) apiCall(ctx context.Context, call ai.LocalCall, readOnly bool) (any, error) {
	if d.PanelAPI == nil {
		return nil, errors.New("panel API is unavailable")
	}
	resolved, err := d.resolveAPICall(ctx, call, readOnly)
	if err != nil {
		return nil, err
	}
	if !readOnly {
		if resolved.processStarted != "" && call.Arguments[processStartedKey] != resolved.processStarted {
			return nil, ai.ErrActionDenied
		}
		if _, guarded := settingsSnapshotKeys[resolved.operation.Name]; guarded {
			var unlock func()
			ctx, unlock = SettingsWriteGuard(ctx, resolved.path)
			if unlock != nil {
				defer unlock()
			}
			// Re-verify the settings snapshot inside the write lock so neither
			// a concurrent browser save nor another AI confirmation can race
			// between the last GET and the actual update.
			latestVersion, err := d.currentSettingsVersion(ctx, call.UserID, resolved.operation)
			if err != nil {
				return nil, err
			}
			if call.Arguments[settingsVersionKey] != latestVersion {
				return nil, errSettingsChanged
			}
		}
	}
	var body []byte
	if len(resolved.body) > 0 {
		body, err = json.Marshal(resolved.body)
		if err != nil {
			return nil, errors.New("无效的请求体")
		}
	}
	status, response, err := d.PanelAPI(ctx, call.UserID, resolved.operation.Method, resolved.path, resolved.query, body)
	if err != nil {
		return nil, err
	}
	var decoded any
	validJSON := json.Unmarshal(response, &decoded) == nil
	if status == 204 && len(bytes.TrimSpace(response)) == 0 {
		decoded = nil
	} else if !validJSON {
		if !readOnly || status >= 400 {
			decoded = map[string]any{"message": "接口未返回有效 JSON"}
		} else {
			decoded = truncate(string(bytes.TrimSpace(response)), 4000)
		}
	}
	if resolved.operation.Name == "notifications.webhook.get" || resolved.operation.Name == "notifications.webhook.save" || resolved.operation.Name == "notifications.channels" || resolved.operation.Name == "notifications.channels.update" {
		decoded = hideNotificationEndpoints(decoded)
	}
	if resolved.operation.Name == "settings.heartbeat" || resolved.operation.Name == "settings.heartbeat.update" {
		// An existing monitoring URL may contain a private callback identifier.
		if data, ok := decoded.(map[string]any); ok {
			problem, _ := data["error"].(string)
			decoded = map[string]any{"enabled": data["enabled"], "success": data["success"] == true && data["ok"] != false && (readOnly || problem == ""), "hasError": problem != "", "lastAt": data["lastAt"], "lastOkAt": data["lastOkAt"], "configured": data["url"] != nil && data["url"] != ""}
		} else {
			decoded = map[string]any{"success": false}
		}
	}
	ok := status >= 200 && status < 300 && (readOnly || status == 204 || validJSON && decoded != nil)
	if obj, isObject := decoded.(map[string]any); isObject && (obj["success"] == false || obj["ok"] == false || obj["passed"] == false || obj["failed"] == true) {
		ok = false
	}
	result := map[string]any{"status": status, "ok": ok, "result": maskAPIValue(decoded)}
	if !readOnly && status != 204 {
		payload, isObject := decoded.(map[string]any)
		if !isObject || len(payload) == 0 || failedAPISteps(payload) {
			result["ok"] = false
			ok = false
		}
	}
	if !readOnly && ok {
		payload := asMap(decoded)
		if status == 202 || payload["taskId"] != nil || asMap(payload["task"])["status"] == "queued" || asMap(payload["task"])["status"] == "running" {
			// Host metadata operations are synchronous and never own Task Center jobs.
			if !strings.HasPrefix(resolved.operation.Name, "hostgroups.") && !strings.HasPrefix(resolved.operation.Name, "hosttags.") {
				if terminal := d.followTask(ctx, call.UserID, resolved, payload); terminal != "" {
					result["taskStatus"] = terminal
					if terminal == "success" {
						result["originalStatus"] = status
						result["status"] = 200
						id := arg(payload, "taskId")
						if id == "" {
							id = arg(asMap(payload["task"]), "id")
						}
						result["result"] = map[string]any{"taskId": id, "status": "success", "success": true}
					} else {
						ok = false
						result["ok"] = false
					}
				}
			}
		}
		if ok && result["status"] != 202 && (payload["taskId"] == nil || result["taskStatus"] == "success") {
			if check, passed := d.checkPanelState(ctx, call.UserID, resolved, payload); check != "" {
				result["readBack"] = check
				result["verified"] = passed
			}
		}
	}
	if !ok {
		result["hint"] = "接口返回错误；根据 message 调整参数，或用 panel_api_catalog 核对字段"
	}
	if ignored := unknownQuery(resolved.operation.Name, resolved.query); len(ignored) > 0 {
		result["ignoredQuery"] = ignored
		result["queryNote"] = "接口不读取这些查询参数，结果没有按它们过滤或限制数量；分页请用 page/pageSize"
	}
	return pageAPIResult(result, call.Arguments, apiResponseBudget), nil
}

// unknownQuery lists the query parameters sent to a route whose handler does
// not read them (audit F-03). A route that could not be scanned reports none.
func unknownQuery(operation string, query url.Values) []string {
	params, scanned := routeQueryParams[operation]
	if !scanned || len(query) == 0 {
		return nil
	}
	known := map[string]bool{}
	for _, param := range params {
		known[param.Name] = true
	}
	out := []string{}
	for key := range query {
		if !known[key] {
			out = append(out, key)
		}
	}
	sort.Strings(out)
	return out
}

// pageAPIResult returns one page of the longest list in a result (or of the
// field asked for), sized to fit the budget, and marks the result complete
// or not in a way a program can read (audit F-04): page.hasMore says there
// is more to read, truncated says the content itself was cut.
func pageAPIResult(result map[string]any, arguments map[string]any, budget int) map[string]any {
	encoded, _ := json.Marshal(result)
	requested := arguments["page"] != nil || arguments["pageSize"] != nil || arg(arguments, "listField") != ""
	if !requested && len(encoded) <= budget {
		result["complete"] = true
		markServerPages(result, result["result"], nil)
		return result
	}
	field := arg(arguments, "listField")
	container, key, list := findPageList(result["result"], field)
	if list == nil {
		if field != "" {
			result["pageNote"] = fmt.Sprintf("结果里没有名为 %s 的列表", field)
		}
		// Nothing to page (an empty or absent list): a result that fits is
		// whole, however the call asked for pages. Only one too large is cut.
		if encoded, _ = json.Marshal(result); len(encoded) <= budget {
			if object := asObject(result["result"]); object != nil && field != "" {
				if value, present := object[field]; present && value == nil {
					result["pageNote"] = fmt.Sprintf("%s 为空", field)
				}
			}
			result["complete"] = true
			markServerPages(result, result["result"], nil)
			return result
		}
		return cutAPIResult(result, len(encoded), budget)
	}
	pageNumber := intArg(arguments, "page", 1, 1, 1<<20)
	size := intArg(arguments, "pageSize", 50, 1, 200)
	total := len(list)
	for {
		offset := min((pageNumber-1)*size, total)
		end := min(offset+size, total)
		shown := list[offset:end]
		setPageList(result, container, key, shown)
		path := "result"
		if key != "" {
			path = "result." + key
		}
		info := map[string]any{"field": path, "page": pageNumber, "pageSize": size, "total": total, "returned": len(shown), "hasMore": end < total}
		if end < total {
			info["next"] = map[string]any{"page": pageNumber + 1, "pageSize": size}
		}
		result["page"] = info
		encoded, _ = json.Marshal(result)
		if len(encoded) <= budget || size == 1 {
			break
		}
		// Shrink the page until it fits; keep the first item of this page.
		first := (pageNumber - 1) * size
		size = max(size/2, 1)
		pageNumber = first/size + 1
	}
	if len(encoded) > budget {
		return cutAPIResult(result, len(encoded), budget)
	}
	hasMore, _ := result["page"].(map[string]any)["hasMore"].(bool)
	result["complete"] = !hasMore && pageNumber == 1
	if hasMore {
		result["hint"] = "列表还有更多，按 page.next 继续读取；没读完之前不能断定某项不存在"
	}
	markServerPages(result, result["result"], container)
	return result
}

// markServerPages: an interface that pages on its own ("hasMore": true or a
// nextCursor) has more records than this
// response holds, whatever the local paging says. The result then says so
// in one place instead of contradicting itself (complete stays false).
func markServerPages(result map[string]any, value any, container map[string]any) {
	more := false
	for _, object := range []map[string]any{container, asObject(value)} {
		if object == nil {
			continue
		}
		if flag, _ := object["hasMore"].(bool); flag {
			more = true
		}
		if next, _ := object["nextCursor"].(string); next != "" {
			more = true
		}
	}
	if !more {
		return
	}
	result["complete"] = false
	result["serverHasMore"] = true
	if info, ok := result["page"].(map[string]any); ok {
		info["serverHasMore"] = true
	}
	result["hint"] = "接口本身还有下一页（hasMore 或 nextCursor），这次只拿到了第一页；用该接口自己的分页参数（如 before、cursor、offset、page）继续读取，没读完之前不能断定某项不存在"
}

func asObject(value any) map[string]any {
	object, _ := value.(map[string]any)
	return object
}

// cutAPIResult is the last resort when no list can be paged: the text is cut
// and the result says so.
func cutAPIResult(result map[string]any, size, budget int) map[string]any {
	data, _ := json.Marshal(result["result"])
	return map[string]any{"status": result["status"], "ok": result["ok"], "truncated": true, "complete": false, "originalBytes": size, "result": truncate(string(data), budget-1024), "hint": "结果过大已截断，内容不完整，不能据此判断某项不存在；用 listField/page/pageSize 分页读取，或用 query 过滤"}
}

// findPageList finds the list to page: the named field, else the longest
// list at the top of the response or one object below it.
func findPageList(value any, field string) (map[string]any, string, []any) {
	if list, ok := value.([]any); ok && field == "" {
		return nil, "", list
	}
	object, ok := value.(map[string]any)
	if !ok {
		return nil, "", nil
	}
	var bestContainer map[string]any
	bestKey, bestLen := "", -1
	var best []any
	consider := func(container map[string]any, prefix string) {
		for key, item := range container {
			list, ok := item.([]any)
			if !ok {
				continue
			}
			name := prefix + key
			if field != "" {
				if field == key || field == name {
					bestContainer, bestKey, best, bestLen = container, name, list, len(list)
				}
				continue
			}
			if size := len(list); size > bestLen || size == bestLen && name < bestKey {
				bestContainer, bestKey, best, bestLen = container, name, list, size
			}
		}
	}
	consider(object, "")
	if field == "" || best == nil {
		for key, item := range object {
			if inner, ok := item.(map[string]any); ok {
				consider(inner, key+".")
			}
		}
	}
	if best == nil || field == "" && bestLen <= 1 {
		return nil, "", nil
	}
	return bestContainer, bestKey, best
}

func setPageList(result map[string]any, container map[string]any, key string, list []any) {
	if container == nil {
		result["result"] = list
		return
	}
	name := key
	if index := strings.LastIndex(key, "."); index >= 0 {
		name = key[index+1:]
	}
	container[name] = list
}

var apiKeyNormalizer = strings.NewReplacer("_", "", "-", "")

var secretKeys = map[string]bool{"entrancepath": true, "secretid": true, "sealedauth": true, "webhooktoken": true, "bottoken": true, "accesskeysecret": true, "clientkey": true, "webhookurl": true, "signingkey": true, "encryptionkey": true, "registrypassword": true, "smtppassword": true, "bearertoken": true, "password": true, "passwd": true, "newpassword": true, "oldpassword": true, "secret": true, "clientsecret": true, "secretkey": true, "token": true, "accesstoken": true, "refreshtoken": true, "sessiontoken": true, "privatekey": true, "keypem": true, "apikey": true, "authorization": true, "cookie": true, "passphrase": true, "gittoken": true, "authpassword": true, "accesssecret": true, "webhooksecret": true, "p256dh": true, "auth": true, "sshkey": true, "keypassword": true, "kubeconfig": true}

var secretValue = regexp.MustCompile(`(?i)(-----BEGIN [A-Z ]*PRIVATE KEY-----|(^|[^a-z0-9])sk-[a-z0-9_-]{16,})`)

// maskAPIValue hides secret values from the model while keeping identifiers
// (credentialId, tokenId) it needs to pass back.
func maskAPIValue(value any) any {
	switch current := value.(type) {
	case map[string]any:
		out := make(map[string]any, len(current))
		for key, item := range current {
			normalized := strings.ToLower(apiKeyNormalizer.Replace(key))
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

// Several bulk handlers return an HTTP success and individual failures.
// Keep the detailed response visible, but stop dependent calls.
func failedAPISteps(payload map[string]any) bool {
	if field := payload["error"]; field != nil && field != "" && field != false {
		return true
	}
	for _, key := range []string{"success", "ok"} {
		if field, present := payload[key]; present && field != true {
			return true
		}
	}
	for _, key := range []string{"failed", "failedCount", "failureCount", "errors"} {
		switch v := payload[key].(type) {
		case float64:
			if v > 0 {
				return true
			}
		case []any:
			if len(v) > 0 {
				return true
			}
		}
	}
	for _, key := range []string{"results", "items"} {
		rows, _ := payload[key].([]any)
		for _, row := range rows {
			r, _ := row.(map[string]any)
			if r["failed"] == true || r["passed"] == false || r["status"] == "failed" || r["status"] == "error" || failedAPISteps(r) {
				return true
			}
		}
	}
	return false
}

// Notification callbacks can carry a private credential in the URL path.
// Keep channel identities available for tests and delivery diagnostics.
func hideNotificationEndpoints(value any) any {
	switch current := value.(type) {
	case []any:
		for i, v := range current {
			current[i] = hideNotificationEndpoints(v)
		}
	case map[string]any:
		for key, v := range current {
			switch strings.ToLower(key) {
			case "url", "endpoint", "webhook", "webhookurl":
				if v != nil && v != "" {
					current[key] = "[已隐藏]"
				}
			default:
				current[key] = hideNotificationEndpoints(v)
			}
		}
	case string:
		if strings.Contains(current, "://") {
			return "[已隐藏]"
		}
	}
	return value
}

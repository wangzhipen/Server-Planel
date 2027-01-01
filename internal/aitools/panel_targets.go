package aitools

import (
	"context"
	"errors"
	"fmt"
	"math"
	"reflect"
	"strings"

	"github.com/dapenginfo/server-panel-v4/internal/ai"
	"github.com/dapenginfo/server-panel-v4/internal/hosts"
	"github.com/dapenginfo/server-panel-v4/internal/settings"
)

// A selected host never substitutes for a different host named in a request.
// Check the actual targets both before the card and at dispatch.
func (d *Deps) checkAPITargets(ctx context.Context, call ai.LocalCall, r resolvedCall) error {
	write := !readOperation(r.operation)
	if write && (call.Role != hosts.RoleAdmin || call.UserID == "") {
		return hosts.ErrDenied
	}
	if write {
		if containsRedactedInput(r.body) {
			return errors.New("提交的变更包含敏感字段，请在专用页面操作")
		}
		if err := validatePanelBody(r.operation, r.body); err != nil {
			return err
		}
		for _, part := range []string{"pathParams", "query"} {
			for key, v := range objectArg(call.Arguments, part) {
				if _, ok := v.(string); !ok {
					return fmt.Errorf("%s.%s 需要字符串", part, key)
				}
				if part == "pathParams" {
					valid := false
					for _, param := range r.operation.Params {
						if key == param {
							valid = true
						}
					}
					if !valid {
						return fmt.Errorf("操作 %s 不接受路径参数 %s", r.operation.Name, key)
					}
				}
			}
		}
		if ignored := unknownQuery(r.operation.Name, r.query); len(ignored) > 0 {
			return fmt.Errorf("操作 %s 不接受查询参数 %s", r.operation.Name, strings.Join(ignored, ", "))
		}
	}
	targets := map[string]bool{}
	single := strings.TrimSpace(r.hostID)
	if single != "" {
		targets[single] = true
	}
	var walk func(any, int) error
	walk = func(raw any, depth int) error {
		if depth > 32 {
			return errors.New("嵌套层级过多")
		}
		if list, ok := raw.([]any); ok {
			for _, v := range list {
				if err := walk(v, depth+1); err != nil {
					return err
				}
			}
			return nil
		}
		fields, _ := raw.(map[string]any)
		for key, val := range fields {
			name := strings.ToLower(strings.ReplaceAll(key, "_", ""))
			if r.operation.Name == "siteMove" && (name == "sourcehost" || name == "targethost") {
				name += "id"
			}
			switch name {
			case "hostid", "sourcehostid", "targethostid", "destinationhostid":
				id, ok := val.(string)
				if !ok {
					return errors.New("无效主机标识")
				}
				id = strings.TrimSpace(id)
				if id == "" {
					if write && depth == 0 && strings.EqualFold(key, "hostId") {
						return errors.New("无效主机标识")
					}
					continue
				}
				if depth == 0 && strings.EqualFold(key, "hostId") {
					if single != "" && single != id {
						return errors.New("主机目标不一致，请在本步骤明确指定主机")
					}
					single = id
				}
				targets[id] = true
			case "hostids", "targethostids":
				list, ok := val.([]any)
				if !ok || write && len(list) == 0 {
					return errors.New("需要明确的主机列表")
				}
				for _, item := range list {
					id, ok := item.(string)
					if !ok || strings.TrimSpace(id) == "" {
						return errors.New("无效主机列表")
					}
					targets[strings.TrimSpace(id)] = true
				}
			default:
				if err := walk(val, depth+1); err != nil {
					return err
				}
			}
		}
		return nil
	}
	for _, part := range []string{"pathParams", "body", "query"} {
		if raw, provided := call.Arguments[part]; provided && raw != nil {
			if _, ok := raw.(map[string]any); !ok {
				return fmt.Errorf("%s 必须是对象", part)
			}
		}
		if err := walk(call.Arguments[part], 0); err != nil {
			return err
		}
	}
	for id := range targets {
		if err := ctx.Err(); err != nil {
			return err
		}
		if id != r.hostID {
			mode := d.hostAccess(ctx, id)
			if mode != ai.HostAIFull && (write || mode != ai.HostAIReadOnly) {
				return fmt.Errorf("主机 %s 不允许此项 AI 操作", id)
			}
		}
		if d.Hosts != nil && call.UserID != "" {
			level, err := d.Hosts.HostLevel(d.user(call), id)
			if err != nil || level < hosts.LevelView || write && level < hosts.LevelOperate {
				return hosts.ErrDenied
			}
		}
	}
	return nil
}

// Contract names ending in ? are optional. Validate without contacting
// the resource handler so a malformed later item cannot commit a prefix.
func validatePanelBody(op apiOperation, body map[string]any) error {
	if op.Request != "" && len(body) == 0 && op.Name != "gitdeploy.deploy" {
		return fmt.Errorf("%s 需要非空请求体", op.Name)
	}
	if len(op.Fields) == 0 {
		if len(body) > 0 && op.Request == "" {
			return errors.New("无效的请求体")
		}
		return nil
	}
	for k := range body {
		if _, known := op.Fields[k]; !known {
			return fmt.Errorf("%s 不接受字段 %s", op.Name, k)
		}
	}
	for key, field := range op.Fields {
		v, found := body[key]
		if !found && strings.HasSuffix(field, "?") {
			continue
		}
		if !found || !panelFieldType(strings.TrimSuffix(field, "?"), v) {
			return fmt.Errorf("%s 需要字段 %s，类型 %s", op.Name, key, field)
		}
	}
	switch op.Name {
	case "wireguard":
		if strings.EqualFold(arg(body, "action"), "addPeer") {
			return errors.New("此操作会生成一次性客户端配置，请在专用页面操作")
		}
	case "siteMove":
		if target, ok := body["request"].(map[string]any); ok && (arg(target, "sourceHost") == "" || arg(target, "targetHost") == "") {
			return errors.New("请同时指定迁移的源主机和目标主机")
		}
	case "settings.system.update", "settings.system.login.update", "settings.modules.update", "settings.security.update":
		for field, model := range nestedRequestTypes[op.Request] {
			value, _ := body[field].(map[string]any)
			if err := validateSettingsObject(field, model, value); err != nil {
				return err
			}
		}
	case "hostgroups.create", "hostgroups.update", "hosttags.create", "hosttags.update":
		if arg(body, "name") == "" {
			return errors.New("分组或标签名称不能为空")
		}
	case "hosts.operations":
		if strings.EqualFold(arg(body, "area"), "processes") && strings.EqualFold(arg(body, "action"), "terminate") {
			if arg(body, "name") == "" {
				return errors.New("终止进程须同时提供 pid 和进程名 name，防止审批期间进程号复用")
			}
			pidVal, ok := body["pid"].(float64)
			if !ok {
				if iv, okInt := body["pid"].(int); okInt {
					pidVal = float64(iv)
					ok = true
				}
			}
			if !ok || pidVal < 2 {
				return errors.New("终止进程需要有效的 pid（>= 2）")
			}
			if confirmVal, _ := body["confirm"].(bool); !confirmVal {
				return errors.New("终止进程需要 confirm=true")
			}
		}
	case "database.create":
		if arg(body, "database") == "" {
			return errors.New("数据库名称不能为空")
		}
	}
	return nil
}

func panelFieldType(kind string, v any) bool {
	if strings.HasSuffix(kind, "[]") {
		list, ok := v.([]any)
		if !ok {
			return false
		}
		for _, value := range list {
			if !panelFieldType(strings.TrimSuffix(kind, "[]"), value) {
				return false
			}
		}
		return true
	}
	switch kind {
	case "string":
		_, ok := v.(string)
		return ok
	case "boolean":
		_, ok := v.(bool)
		return ok
	case "integer", "number":
		switch n := v.(type) {
		case int, int64:
			return true
		case float64:
			return !math.IsInf(n, 0) && !math.IsNaN(n) && (kind == "number" || math.Trunc(n) == n && math.Abs(n) < 1<<53)
		}
		return false
	default:
		object, ok := v.(map[string]any)
		return ok && object != nil
	}
}

// SaveSettings replaces the entire settings.Panel value. Include every
// field from the actual model even though the contract says only object.
func panelSettingsFields() map[string]string {
	fields := map[string]string{}
	model := reflect.TypeOf(settings.Panel{})
	for i := 0; i < model.NumField(); i++ {
		field := model.Field(i)
		key := strings.Split(field.Tag.Get("json"), ",")[0]
		if key == "" || key == "-" {
			continue
		}
		kind := field.Type.Kind().String()
		if kind == "int" {
			kind = "integer"
		}
		fields[key] = kind
	}
	return fields
}

// Panel and host operations are distinct from a user's local coding tools.
func panelMutation(name string) bool {
	if strings.HasPrefix(name, "k8s_") {
		return true
	}
	switch name {
	case "panel_api_call", "agent_upgrade", "backup_drill_run", "backup_restore", "backup_run_policy", "blueprint_run", "cert_renew", "config_edit", "config_restore", "cron_save", "db_backup_now", "file_manage", "fw_change", "host_change", "host_exec", "host_job_start", "host_job_stop", "host_service_action", "market_install", "port_mapping_create", "project_deploy", "recovery_restore", "schedule_task", "security_scan", "service_remove", "service_setup", "site_cert_issue", "site_proxy", "storage_grow", "storage_mount", "term_send", "vm_power", "ws_deploy", "alert_rule_save":
		return true
	}
	return false
}

// The settings handlers save complete objects. Missing toggles would
// silently turn off unrelated modules and login controls.
func validateSettingsObject(field string, model reflect.Type, value map[string]any) error {
	known := map[string]bool{}
	for i := 0; i < model.NumField(); i++ {
		prop := model.Field(i)
		key, opts, _ := strings.Cut(prop.Tag.Get("json"), ",")
		if key == "" || key == "-" {
			continue
		}
		known[key] = true
		v, ok := value[key]
		if key == "entrancePath" && ok && v != "" {
			return errors.New("提交的变更包含敏感字段，请在专用页面操作")
		}
		if !ok && strings.Contains(opts, "omitempty") {
			continue
		}
		if key == "allowedNetworks" && ok && v == nil {
			continue
		}
		if !ok || !panelFieldType(nestedTypeName(prop.Type), v) {
			return fmt.Errorf("请先读取完整设置，核对 %s.%s（%s）", field, key, nestedTypeName(prop.Type))
		}
	}
	for key := range value {
		if !known[key] {
			return fmt.Errorf("未知设置 %s.%s", field, key)
		}
	}
	return nil
}

// Operators can still inspect the impact of a firewall change. Their tool
// has no write callback. An administrator must propose and confirm a new
// change in their own session because approvals are bound to one identity.
func previewFirewall(tool ai.LocalTool) ai.LocalTool {
	prepare := tool.Prepare
	return ai.LocalTool{Name: tool.Name, Parameters: tool.Parameters, ReadOnly: true, Risk: "L1",
		Description: "只读预演防火墙规则。不会修改主机。请管理员在自己的会话中发起并确认变更。",
		Run: func(ctx context.Context, c ai.LocalCall) (any, error) {
			summary, _, err := prepare(ctx, c)
			if err != nil {
				return nil, err
			}
			return map[string]any{"summary": summary, "executed": false, "status": "preview", "approval": "admin"}, nil
		}}
}

// Do not write a redaction marker back as a credential or callback.
func containsRedactedInput(value any) bool {
	switch x := value.(type) {
	case string:
		return x == "[已隐藏]" || x == "[REDACTED]"
	case []any:
		for _, item := range x {
			if containsRedactedInput(item) {
				return true
			}
		}
	case map[string]any:
		for _, item := range x {
			if containsRedactedInput(item) {
				return true
			}
		}
	}
	return false
}

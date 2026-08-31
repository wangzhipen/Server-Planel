package web

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"sort"
	"strings"
	"time"

	"github.com/dapenginfo/server-panel-v4/internal/agent/protocol"
	"github.com/dapenginfo/server-panel-v4/internal/appcenter"
	"github.com/dapenginfo/server-panel-v4/internal/hosts"
	"github.com/dapenginfo/server-panel-v4/internal/taskcenter"
	"github.com/google/uuid"
)

type v74BatchRequest struct {
	HostIDs []string `json:"hostIds"`
	Action  string   `json:"action"`
}

func (s *Server) pluginsV74Dispatch(writer http.ResponseWriter, request *http.Request) {
	if strings.HasSuffix(strings.TrimSpace(request.URL.Path), "/contract") {
		s.pluginContractAPI(writer, request)
		return
	}
	s.pluginsAPI(writer, request)
}

func (s *Server) v74OverviewAPI(writer http.ResponseWriter, request *http.Request) {
	if request.Method != http.MethodGet || s.services.Hosts == nil {
		writeAPIError(writer, http.StatusServiceUnavailable, "multi-host overview unavailable")
		return
	}
	user, ok := s.currentAuthUser(writer, request)
	if !ok {
		return
	}
	actor := hosts.User{ID: user.ID, Role: user.Role}
	items, err := s.services.Hosts.AccessibleHosts(actor)
	if err != nil {
		writeAPIError(writer, http.StatusInternalServerError, "host list unavailable")
		return
	}
	query := strings.ToLower(strings.TrimSpace(request.URL.Query().Get("q")))
	groupFilter := strings.TrimSpace(request.URL.Query().Get("groupId"))
	tagFilter := strings.TrimSpace(request.URL.Query().Get("tagId"))
	statusFilter := strings.ToLower(strings.TrimSpace(request.URL.Query().Get("status")))
	result := make([]map[string]any, 0, len(items))
	counts := map[string]int{"total": 0, "online": 0, "offline": 0, "unknown": 0, "agent": 0, "direct": 0}
	for _, host := range items {
		metadata := map[string]any{"hostId": host.ID, "tags": []any{}}
		var groupID string
		var tagIDs []string
		if s.services.HostMeta != nil {
			if meta, metaErr := s.services.HostMeta.Get(request.Context(), host.ID); metaErr == nil {
				if meta.Group != nil {
					groupID = meta.Group.ID
					metadata["group"] = meta.Group
				}
				for _, tag := range meta.Tags {
					tagIDs = append(tagIDs, tag.ID)
				}
				metadata["tags"] = meta.Tags
			}
		}
		if groupFilter != "" && groupID != groupFilter {
			continue
		}
		if tagFilter != "" && !containsString(tagIDs, tagFilter) {
			continue
		}
		if query != "" && !strings.Contains(strings.ToLower(host.Name+" "+host.Address+" "+host.OS+" "+host.Environment), query) {
			continue
		}
		status := "unknown"
		if host.ConnectionMode == "agent" {
			if s.services.Agents != nil {
				if record, agentErr := s.services.Agents.ByHost(request.Context(), host.ID); agentErr == nil {
					status = strings.ToLower(strings.TrimSpace(record.Status))
				}
			}
		}
		if status != "online" && host.ConnectionMode == "direct" && s.services.Monitor != nil {
			if _, collectErr := s.services.Monitor.Collect(request.Context(), actor, host.ID); collectErr == nil {
				status = "online"
			}
		}
		if status != "online" && status != "offline" {
			status = "unknown"
		}
		if statusFilter != "" && status != statusFilter {
			continue
		}
		counts["total"]++
		counts[status]++
		if host.ConnectionMode == "agent" {
			counts["agent"]++
		} else {
			counts["direct"]++
		}
		result = append(result, map[string]any{"id": host.ID, "name": host.Name, "address": host.Address, "os": host.OS, "environment": host.Environment, "mode": host.ConnectionMode, "status": status, "enabled": host.Enabled, "metadata": metadata})
	}
	groups, tags := []any{}, []any{}
	if s.services.HostMeta != nil {
		if values, groupErr := s.services.HostMeta.Groups(request.Context()); groupErr == nil {
			for _, value := range values {
				groups = append(groups, value)
			}
		}
		if values, tagErr := s.services.HostMeta.Tags(request.Context()); tagErr == nil {
			for _, value := range values {
				tags = append(tags, value)
			}
		}
	}
	sort.Slice(result, func(i, j int) bool { return fmt.Sprint(result[i]["name"]) < fmt.Sprint(result[j]["name"]) })
	writeHostJSON(writer, http.StatusOK, map[string]any{"success": true, "hosts": result, "counts": counts, "groups": groups, "tags": tags})
}

func containsString(values []string, wanted string) bool {
	for _, value := range values {
		if value == wanted {
			return true
		}
	}
	return false
}

func (s *Server) v74BatchAPI(writer http.ResponseWriter, request *http.Request) {
	if request.Method != http.MethodPost || s.services.Hosts == nil {
		writeAPIError(writer, http.StatusServiceUnavailable, "batch operations unavailable")
		return
	}
	user, ok := s.currentAuthUser(writer, request)
	if !ok {
		return
	}
	var input v74BatchRequest
	if !decodeAgentRequest(writer, request, &input) {
		return
	}
	input.Action = strings.ToLower(strings.TrimSpace(input.Action))
	allowed := map[string]bool{"inventory_refresh": true, "health_check": true, "service_status": true, "docker_status": true, "software_update_check": true}
	if !allowed[input.Action] {
		writeAPIError(writer, http.StatusBadRequest, "unsupported read-only batch action")
		return
	}
	if len(input.HostIDs) == 0 {
		visible, listErr := s.services.Hosts.AccessibleHosts(hosts.User{ID: user.ID, Role: user.Role})
		if listErr != nil {
			writeAPIError(writer, http.StatusInternalServerError, "host list unavailable")
			return
		}
		for _, host := range visible {
			input.HostIDs = append(input.HostIDs, host.ID)
		}
	}
	// Authorize the complete set before doing any work. This prevents a member
	// from learning whether a second host exists through a partial response.
	authorized := make([]hosts.Host, 0, len(input.HostIDs))
	seen := map[string]bool{}
	for _, id := range input.HostIDs {
		id = strings.TrimSpace(id)
		if id == "" || seen[id] {
			continue
		}
		seen[id] = true
		host, authErr := s.services.Hosts.AuthorizeHost(hosts.User{ID: user.ID, Role: user.Role}, id)
		if authErr != nil {
			writeAPIError(writer, http.StatusForbidden, "host access denied")
			return
		}
		authorized = append(authorized, host)
	}
	var tracked taskcenter.Task
	if s.services.TaskCenter != nil {
		tracked, _ = s.services.TaskCenter.Create(request.Context(), taskcenter.Task{ID: uuid.NewString(), UserID: user.ID, Source: taskcenter.SourceBatch, Name: "批量" + input.Action})
		if tracked.ID != "" {
			_, _ = s.services.TaskCenter.Transition(request.Context(), user.ID, user.Role, tracked.ID, taskcenter.Running, "批量只读检查执行中")
		}
	}
	results := make([]map[string]any, 0, len(authorized))
	for _, host := range authorized {
		item := map[string]any{"hostId": host.ID, "hostName": host.Name, "action": input.Action, "status": "success"}
		var value any
		var opErr error
		switch input.Action {
		case "inventory_refresh":
			if s.services.Inventory == nil || s.services.Agents == nil {
				opErr = errors.New("inventory unavailable")
			} else {
				record, recordErr := s.services.Agents.ByHost(request.Context(), host.ID)
				if recordErr != nil || !hasAgentCapability(record.Identity.Capabilities, "inventory") {
					opErr = errors.New("agent inventory capability unavailable")
				} else {
					refreshCtx, cancel := context.WithTimeout(request.Context(), 30*time.Second)
					fresh, refreshErr := s.requestAgentInventory(refreshCtx, hosts.User{ID: user.ID, Role: user.Role}, host.ID)
					cancel()
					if refreshErr != nil {
						opErr = refreshErr
					} else if persistErr := s.persistInventory(request.Context(), host.ID, fresh); persistErr != nil {
						opErr = persistErr
					} else {
						value = fresh
					}
				}
			}
		case "health_check":
			if s.services.HealthChecks == nil {
				opErr = errors.New("health check unavailable")
			} else {
				value, opErr = s.services.HealthChecks.Run(request.Context(), hosts.User{ID: user.ID, Role: user.Role}, host.ID)
			}
		case "service_status":
			if s.services.Operations == nil {
				opErr = errors.New("service status unavailable")
			} else {
				value, opErr = s.services.Operations.Run(request.Context(), hosts.User{ID: user.ID, Role: user.Role}, host.ID, protocol.OperationRequest{Area: "services", Action: "status"})
			}
		case "docker_status":
			if s.services.Docker == nil {
				opErr = errors.New("docker unavailable")
			} else {
				value, opErr = s.services.Docker.Snapshot(request.Context(), host.ID)
			}
		case "software_update_check":
			if s.services.Software == nil {
				opErr = errors.New("software catalog unavailable")
			} else {
				value = map[string]any{"catalogCount": len(s.services.Software.Catalog()), "readOnly": true}
			}
		}
		if opErr != nil {
			item["status"], item["error"] = "failed", opErr.Error()
		} else {
			item["result"] = value
		}
		results = append(results, item)
	}
	if tracked.ID != "" {
		status := taskcenter.Success
		message := "批量只读检查完成"
		for _, item := range results {
			if item["status"] == "failed" {
				status, message = taskcenter.Failed, "批量检查部分失败"
				break
			}
		}
		tracked, _ = s.services.TaskCenter.Transition(request.Context(), user.ID, user.Role, tracked.ID, status, message)
	}
	s.recordAudit(request.Context(), user, "hosts.batch."+input.Action, "", "", "success", "read-only batch operation")
	body := map[string]any{"success": true, "action": input.Action, "results": results}
	if tracked.ID != "" {
		body["task"] = tracked
	}
	writeHostJSON(writer, http.StatusOK, body)
}

func (s *Server) appManifestsAPI(writer http.ResponseWriter, request *http.Request) {
	if request.Method != http.MethodGet {
		writeAPIError(writer, http.StatusMethodNotAllowed, "application manifests are read-only")
		return
	}
	if _, ok := s.currentAuthUser(writer, request); !ok {
		return
	}
	items := appcenter.Search(request.URL.Query().Get("q"), request.URL.Query().Get("category"))
	writeHostJSON(writer, http.StatusOK, map[string]any{"success": true, "manifests": items, "templates": items, "contractVersion": "v7.4"})
}

func (s *Server) appLifecycleAPI(writer http.ResponseWriter, request *http.Request) {
	if request.Method != http.MethodPost {
		writeAPIError(writer, http.StatusMethodNotAllowed, "application lifecycle requires POST")
		return
	}
	user, ok := s.currentAuthUser(writer, request)
	if !ok {
		return
	}
	path := strings.Trim(strings.TrimPrefix(request.URL.Path, "/api/v7/hosts/"), "/")
	parts := strings.Split(path, "/")
	if len(parts) != 4 || parts[1] != "apps" || parts[3] != "lifecycle" {
		writeAPIError(writer, http.StatusBadRequest, "invalid application lifecycle path")
		return
	}
	hostID, appID := parts[0], parts[2]
	host, err := s.services.Hosts.AuthorizeHost(hosts.User{ID: user.ID, Role: user.Role}, hostID)
	if err != nil {
		writeAPIError(writer, http.StatusForbidden, "host access denied")
		return
	}
	templateItem, err := appcenter.Get(appID)
	if err != nil {
		writeAPIError(writer, http.StatusNotFound, "application manifest not found")
		return
	}
	var input struct {
		Action               string `json:"action"`
		Confirm              bool   `json:"confirm"`
		RemovePersistentData bool   `json:"removePersistentData"`
	}
	if !decodeAgentRequest(writer, request, &input) {
		return
	}
	input.Action = strings.ToLower(strings.TrimSpace(input.Action))
	if input.RemovePersistentData {
		writeAPIError(writer, http.StatusBadRequest, "persistent data removal requires a separate approved workflow")
		return
	}
	if input.Action == "backup" || input.Action == "restore" || input.Action == "logs" {
		writeAPIError(writer, http.StatusNotImplemented, "application action requires host-specific backup or log selection")
		return
	}
	action := map[string]string{"install": "compose_up", "start": "compose_up", "update": "compose_up", "stop": "compose_down", "restart": "compose_down", "uninstall": "compose_down"}[input.Action]
	if action == "" {
		writeAPIError(writer, http.StatusBadRequest, "unsupported application lifecycle action")
		return
	}
	if s.services.DockerController == nil {
		writeAPIError(writer, http.StatusServiceUnavailable, "docker lifecycle unavailable")
		return
	}
	mode := "agent"
	if strings.EqualFold(strings.TrimSpace(host.ConnectionMode), "direct") {
		mode = "ssh"
	}
	if !isAppTemplateComposePath(templateItem.ComposePath) {
		writeAPIError(writer, http.StatusBadRequest, "manifest compose path is not controlled")
		return
	}
	if action == "compose_down" && (input.Action == "uninstall" || input.Action == "stop" || input.Action == "restart") && !input.Confirm {
		writeAPIError(writer, http.StatusBadRequest, "confirmation required")
		return
	}
	requestPayload := protocol.DockerRequest{Action: action, ComposeFile: templateItem.ComposePath, Confirm: input.Confirm}
	var tracked taskcenter.Task
	if s.services.TaskCenter != nil {
		tracked, _ = s.services.TaskCenter.Create(request.Context(), taskcenter.Task{ID: uuid.NewString(), UserID: user.ID, Source: taskcenter.SourceDocker, SourceID: taskcenter.EncodeDockerSourceWithMode(hostID, mode, requestPayload), HostID: hostID, Name: templateItem.Name + " " + input.Action})
		if tracked.ID != "" {
			_, _ = s.services.TaskCenter.Transition(request.Context(), user.ID, user.Role, tracked.ID, taskcenter.Running, "应用生命周期执行中")
		}
	}
	response, execErr := s.services.DockerController.ExecuteWithMode(request.Context(), hosts.User{ID: user.ID, Role: user.Role}, hostID, mode, requestPayload)
	if execErr == nil && input.Action == "restart" {
		requestPayload = protocol.DockerRequest{Action: "compose_up", ComposeFile: templateItem.ComposePath, Confirm: true}
		response, execErr = s.services.DockerController.ExecuteWithMode(request.Context(), hosts.User{ID: user.ID, Role: user.Role}, hostID, mode, requestPayload)
	}
	if execErr != nil {
		if tracked.ID != "" {
			tracked, _ = s.services.TaskCenter.Transition(request.Context(), user.ID, user.Role, tracked.ID, taskcenter.Failed, "应用生命周期失败")
		}
		s.recordAudit(request.Context(), user, "app."+input.Action, hostID, appID, "failed", "application lifecycle failed")
		s.writeDockerError(writer, execErr)
		return
	}
	if tracked.ID != "" {
		tracked, _ = s.services.TaskCenter.Transition(request.Context(), user.ID, user.Role, tracked.ID, taskcenter.Success, "应用生命周期完成")
	}
	s.recordAudit(request.Context(), user, "app."+input.Action, hostID, appID, "success", "application lifecycle completed")
	body := map[string]any{"success": true, "hostId": hostID, "appId": appID, "action": input.Action, "response": response, "dataProtection": map[string]any{"persistentData": "kept", "config": "kept", "containers": input.Action != "uninstall"}}
	if tracked.ID != "" {
		body["task"] = tracked
	}
	writeHostJSON(writer, http.StatusOK, body)
}

func (s *Server) appProtectionAPI(writer http.ResponseWriter, request *http.Request) {
	if request.Method != http.MethodPost {
		writeAPIError(writer, http.StatusMethodNotAllowed, "protection plan is read-only")
		return
	}
	user, ok := s.currentAuthUser(writer, request)
	if !ok {
		return
	}
	path := strings.Trim(strings.TrimPrefix(request.URL.Path, "/api/v7/hosts/"), "/")
	parts := strings.Split(path, "/")
	if len(parts) != 4 || parts[1] != "apps" || parts[3] != "protection" {
		writeAPIError(writer, http.StatusBadRequest, "invalid protection path")
		return
	}
	if _, err := s.services.Hosts.AuthorizeHost(hosts.User{ID: user.ID, Role: user.Role}, parts[0]); err != nil {
		writeAPIError(writer, http.StatusForbidden, "host access denied")
		return
	}
	if _, err := appcenter.Get(parts[2]); err != nil {
		writeAPIError(writer, http.StatusNotFound, "application manifest not found")
		return
	}
	writeHostJSON(writer, http.StatusOK, map[string]any{"success": true, "hostId": parts[0], "appId": parts[2], "plan": map[string]any{"deleteApp": true, "deleteContainers": true, "deleteConfig": false, "deletePersistentData": false, "requiresExplicitConfirmation": true}})
}

func (s *Server) pluginContractAPI(writer http.ResponseWriter, request *http.Request) {
	if request.Method != http.MethodGet || s.services.Plugins == nil {
		writeAPIError(writer, http.StatusServiceUnavailable, "plugin contract unavailable")
		return
	}
	if _, ok := s.currentAuthUser(writer, request); !ok {
		return
	}
	id := strings.TrimPrefix(strings.Trim(request.URL.Path, "/"), "api/v7/plugins/")
	id = strings.TrimSuffix(id, "/contract")
	contract, err := s.services.Plugins.Contract(request.Context(), id)
	if err != nil {
		writeAPIError(writer, http.StatusNotFound, "plugin not found")
		return
	}
	writeHostJSON(writer, http.StatusOK, map[string]any{"success": true, "pluginId": id, "contract": contract})
}

type v74Notification struct {
	ID       string `json:"id"`
	Type     string `json:"type"`
	Severity string `json:"severity"`
	HostID   string `json:"hostId,omitempty"`
	Title    string `json:"title"`
	Message  string `json:"message"`
	Read     bool   `json:"read"`
}

func (s *Server) notificationsAPI(writer http.ResponseWriter, request *http.Request) {
	user, ok := s.currentAuthUser(writer, request)
	if !ok {
		return
	}
	if request.Method == http.MethodPost {
		id := strings.TrimSuffix(strings.TrimPrefix(strings.Trim(request.URL.Path, "/"), "api/v7/notifications/"), "/read")
		if id == "" {
			writeAPIError(writer, http.StatusBadRequest, "notification id required")
			return
		}
		s.notificationMu.Lock()
		if s.notificationRead == nil {
			s.notificationRead = map[string]bool{}
		}
		s.notificationRead[id] = true
		s.notificationMu.Unlock()
		writeHostJSON(writer, http.StatusOK, map[string]any{"success": true, "id": id, "read": true})
		return
	}
	if request.Method != http.MethodGet {
		writeAPIError(writer, http.StatusMethodNotAllowed, "notification method not allowed")
		return
	}
	visible, err := s.services.Hosts.AccessibleHosts(hosts.User{ID: user.ID, Role: user.Role})
	if err != nil {
		writeAPIError(writer, http.StatusInternalServerError, "host access unavailable")
		return
	}
	items := make([]v74Notification, 0)
	for _, host := range visible {
		if host.ConnectionMode == "agent" && s.services.Agents != nil {
			if record, agentErr := s.services.Agents.ByHost(request.Context(), host.ID); agentErr == nil && record.Status != "online" {
				items = append(items, v74Notification{ID: "agent-offline-" + host.ID, Type: "agent_offline", Severity: "warning", HostID: host.ID, Title: "Agent 离线", Message: host.Name + " Agent 当前不可用"})
			}
		}
		if s.services.Monitor != nil {
			if sample, monitorErr := s.services.Monitor.Collect(request.Context(), hosts.User{ID: user.ID, Role: user.Role}, host.ID); monitorErr == nil {
				for _, disk := range sample.Disk {
					if disk.Usage >= 80 {
						items = append(items, v74Notification{ID: "disk-warning-" + host.ID, Type: "disk_warning", Severity: "warning", HostID: host.ID, Title: "磁盘空间警告", Message: host.Name + " 磁盘使用率超过 80%"})
						break
					}
				}
			}
		}
	}
	if s.services.TaskCenter != nil {
		for _, status := range []taskcenter.Status{taskcenter.Failed, taskcenter.Cancelled, taskcenter.Interrupted} {
			tasks, _, taskErr := s.services.TaskCenter.List(request.Context(), user.ID, user.Role, taskcenter.Filter{Status: status, Limit: 20})
			if taskErr != nil {
				continue
			}
			for _, task := range tasks {
				notice := v74Notification{ID: "task-" + string(status) + "-" + task.ID, Type: "task_failed", Severity: "error", HostID: task.HostID, Title: "任务失败", Message: task.Name}
				if task.Source == taskcenter.SourceBackup {
					source, decodeErr := taskcenter.DecodeBackupSource(task.SourceID)
					notice.Type, notice.Title = "backup_failed", "备份任务失败"
					if status == taskcenter.Cancelled {
						notice.Type, notice.Title, notice.Severity = "backup_cancelled", "备份任务已取消", "warning"
					} else if status == taskcenter.Interrupted {
						notice.Type, notice.Title, notice.Severity = "backup_interrupted", "备份任务在重启期间中断", "warning"
					}
					if decodeErr == nil && source.Operation == "restore" {
						if status == taskcenter.Cancelled {
							notice.Type, notice.Title, notice.Severity = "restore_cancelled", "恢复任务已取消", "warning"
						} else if status == taskcenter.Interrupted {
							notice.Type, notice.Title, notice.Severity = "restore_interrupted", "恢复任务在重启期间中断", "warning"
						} else if status == taskcenter.Failed {
							notice.Type, notice.Title = "restore_recovery_required", "恢复任务需要处理"
						}
					} else if decodeErr == nil && source.Operation == "rollback" {
						notice.Type, notice.Title = "restore_rollback_required", "恢复回滚需要处理"
					}
				}
				items = append(items, notice)
			}
		}
	}
	s.notificationMu.RLock()
	for i := range items {
		items[i].Read = s.notificationRead[items[i].ID]
	}
	s.notificationMu.RUnlock()
	writeHostJSON(writer, http.StatusOK, map[string]any{"success": true, "notifications": items, "unread": countUnread(items)})
}

func countUnread(items []v74Notification) int {
	n := 0
	for _, item := range items {
		if !item.Read {
			n++
		}
	}
	return n
}

func (s *Server) globalSearchAPI(writer http.ResponseWriter, request *http.Request) {
	if request.Method != http.MethodGet {
		writeAPIError(writer, http.StatusMethodNotAllowed, "search is read-only")
		return
	}
	user, ok := s.currentAuthUser(writer, request)
	if !ok {
		return
	}
	query := strings.TrimSpace(request.URL.Query().Get("q"))
	if len(query) < 2 || len(query) > 128 {
		writeAPIError(writer, http.StatusBadRequest, "search query must be 2-128 characters")
		return
	}
	lower := strings.ToLower(query)
	results := make([]map[string]any, 0)
	visible, err := s.services.Hosts.AccessibleHosts(hosts.User{ID: user.ID, Role: user.Role})
	if err != nil {
		writeAPIError(writer, http.StatusInternalServerError, "host access unavailable")
		return
	}
	for _, host := range visible {
		if strings.Contains(strings.ToLower(host.Name+" "+host.Address+" "+host.OS), lower) {
			results = append(results, map[string]any{"type": "host", "id": host.ID, "name": host.Name, "hostId": host.ID, "address": host.Address})
		}
	}
	for _, item := range appcenter.Search(query, "") {
		results = append(results, map[string]any{"type": "app", "id": item.ID, "name": item.Name, "version": item.Version})
	}
	if s.services.TaskCenter != nil {
		tasks, _, taskErr := s.services.TaskCenter.List(request.Context(), user.ID, user.Role, taskcenter.Filter{Limit: 100})
		if taskErr == nil {
			for _, task := range tasks {
				if strings.Contains(strings.ToLower(task.Name+" "+task.Message), lower) {
					results = append(results, map[string]any{"type": "task", "id": task.ID, "name": task.Name, "hostId": task.HostID, "status": task.Status})
				}
			}
		}
	}
	if len(results) > 50 {
		results = results[:50]
	}
	writeHostJSON(writer, http.StatusOK, map[string]any{"success": true, "query": query, "results": results})
}

func (s *Server) quickActionsAPI(writer http.ResponseWriter, request *http.Request) {
	if request.Method != http.MethodGet {
		writeAPIError(writer, http.StatusMethodNotAllowed, "quick actions are read-only")
		return
	}
	user, ok := s.currentAuthUser(writer, request)
	if !ok {
		return
	}
	actions := []map[string]any{{"id": "add-server", "label": "添加服务器", "route": "/servers", "permission": "admin"}, {"id": "open-terminal", "label": "打开终端", "route": "/terminal", "permission": "host-access"}, {"id": "upload-file", "label": "上传文件", "route": "/transfers", "permission": "authenticated"}, {"id": "deploy-app", "label": "部署应用", "route": "/apps", "permission": "host-access"}, {"id": "create-website", "label": "创建网站", "route": "/websites", "permission": "host-access"}, {"id": "create-database", "label": "创建数据库", "route": "/database", "permission": "host-access"}, {"id": "health-check", "label": "健康检查", "route": "/health-checks", "permission": "host-access"}}
	if user.Role != "admin" {
		actions = actions[1:]
	}
	writeHostJSON(writer, http.StatusOK, map[string]any{"success": true, "actions": actions})
}

func (s *Server) aiMultiHostAPI(writer http.ResponseWriter, request *http.Request) {
	if request.Method != http.MethodGet || s.services.Hosts == nil {
		writeAPIError(writer, http.StatusServiceUnavailable, "multi-host AI context unavailable")
		return
	}
	user, ok := s.currentAuthUser(writer, request)
	if !ok {
		return
	}
	visible, err := s.services.Hosts.AccessibleHosts(hosts.User{ID: user.ID, Role: user.Role})
	if err != nil {
		writeAPIError(writer, http.StatusInternalServerError, "host access unavailable")
		return
	}
	metrics := make([]map[string]any, 0, len(visible))
	online := 0
	for _, host := range visible {
		item := map[string]any{"hostId": host.ID, "hostName": host.Name, "os": host.OS, "mode": host.ConnectionMode, "authorized": true}
		if s.services.Monitor != nil {
			if sample, collectErr := s.services.Monitor.Collect(request.Context(), hosts.User{ID: user.ID, Role: user.Role}, host.ID); collectErr == nil {
				item["cpuUsage"], item["memoryUsage"], item["processCount"] = sample.CPU.Usage, sample.Memory.Usage, sample.ProcessCount
				item["status"] = "online"
				online++
			} else {
				item["status"] = "offline"
			}
		} else {
			item["status"] = "unknown"
		}
		if s.services.Docker != nil {
			if docker, dockerErr := s.services.Docker.Snapshot(request.Context(), host.ID); dockerErr == nil {
				item["docker"] = map[string]any{"installed": docker.Host.Installed, "running": docker.Host.Running, "containers": len(docker.Containers), "images": len(docker.Images)}
			}
		}
		metrics = append(metrics, item)
	}
	writeHostJSON(writer, http.StatusOK, map[string]any{"success": true, "authorizedHostCount": len(visible), "onlineHostCount": online, "hosts": metrics, "secrets": "excluded"})
}

func (s *Server) aiCompareAPI(writer http.ResponseWriter, request *http.Request) {
	if request.Method != http.MethodGet || s.services.Hosts == nil || s.services.Monitor == nil {
		writeAPIError(writer, http.StatusServiceUnavailable, "host comparison unavailable")
		return
	}
	user, ok := s.currentAuthUser(writer, request)
	if !ok {
		return
	}
	aID, bID := strings.TrimSpace(request.URL.Query().Get("hostA")), strings.TrimSpace(request.URL.Query().Get("hostB"))
	if aID == "" || bID == "" || aID == bID {
		writeAPIError(writer, http.StatusBadRequest, "two distinct hosts are required")
		return
	}
	a, errA := s.services.Hosts.AuthorizeHost(hosts.User{ID: user.ID, Role: user.Role}, aID)
	b, errB := s.services.Hosts.AuthorizeHost(hosts.User{ID: user.ID, Role: user.Role}, bID)
	if errA != nil || errB != nil {
		writeAPIError(writer, http.StatusForbidden, "host access denied")
		return
	}
	aSample, err := s.services.Monitor.Collect(request.Context(), hosts.User{ID: user.ID, Role: user.Role}, a.ID)
	if err != nil {
		writeAPIError(writer, http.StatusBadGateway, "host A metrics unavailable")
		return
	}
	bSample, err := s.services.Monitor.Collect(request.Context(), hosts.User{ID: user.ID, Role: user.Role}, b.ID)
	if err != nil {
		writeAPIError(writer, http.StatusBadGateway, "host B metrics unavailable")
		return
	}
	writeHostJSON(writer, http.StatusOK, map[string]any{"success": true, "hostA": map[string]any{"id": a.ID, "name": a.Name, "cpuUsage": aSample.CPU.Usage, "memoryUsage": aSample.Memory.Usage, "processCount": aSample.ProcessCount}, "hostB": map[string]any{"id": b.ID, "name": b.Name, "cpuUsage": bSample.CPU.Usage, "memoryUsage": bSample.Memory.Usage, "processCount": bSample.ProcessCount}, "delta": map[string]any{"cpuUsage": aSample.CPU.Usage - bSample.CPU.Usage, "memoryUsage": aSample.Memory.Usage - bSample.Memory.Usage, "processCount": aSample.ProcessCount - bSample.ProcessCount}, "secrets": "excluded"})
}

func (s *Server) aiAppAdviceAPI(writer http.ResponseWriter, request *http.Request) {
	if request.Method != http.MethodGet || s.services.Hosts == nil {
		writeAPIError(writer, http.StatusServiceUnavailable, "application assistant unavailable")
		return
	}
	user, ok := s.currentAuthUser(writer, request)
	if !ok {
		return
	}
	hostID, appID := strings.TrimSpace(request.URL.Query().Get("hostId")), strings.TrimSpace(request.URL.Query().Get("appId"))
	host, err := s.services.Hosts.AuthorizeHost(hosts.User{ID: user.ID, Role: user.Role}, hostID)
	if err != nil {
		writeAPIError(writer, http.StatusForbidden, "host access denied")
		return
	}
	item, err := appcenter.Get(appID)
	if err != nil {
		writeAPIError(writer, http.StatusNotFound, "application manifest not found")
		return
	}
	writeHostJSON(writer, http.StatusOK, map[string]any{"success": true, "hostId": host.ID, "appId": item.ID, "advice": map[string]any{"preflight": map[string]any{"dockerRequired": true, "minimumResources": item.MinimumResources, "healthCheck": item.HealthCheck}, "deployment": "requires explicit confirmation", "upgradeRisk": item.UpgradePolicy, "backupPolicy": item.BackupPolicy, "readOnly": true, "secrets": "excluded"}})
}

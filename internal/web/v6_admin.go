package web

import (
	"context"
	"errors"
	"net/http"
	"strings"

	"github.com/dapenginfo/server-panel-v4/internal/auth"
	"github.com/dapenginfo/server-panel-v4/internal/hostmeta"
	"github.com/dapenginfo/server-panel-v4/internal/hosts"
	"github.com/dapenginfo/server-panel-v4/internal/plugin"
)

const productionPluginsContent = `<main data-v6-plugins><section class="card"><div class="panel-heading"><div><h2>插件中心</h2><p class="panel-subtitle">插件只声明扩展能力，不获得核心 Shell、凭据或数据库执行权限。</p></div><span class="ui-status-badge" data-v6-plugin-status>加载中</span></div><div class="form-grid"><div class="form-field"><label for="v7PluginID">插件 ID</label><input id="v7PluginID" data-v7-plugin-id placeholder="metrics"></div><div class="form-field"><label for="v7PluginName">名称</label><input id="v7PluginName" data-v7-plugin-name placeholder="Metrics"></div><div class="form-field"><label for="v7PluginVersion">版本</label><input id="v7PluginVersion" data-v7-plugin-version placeholder="1.0.0"></div><div class="form-field"><label for="v7PluginAuthor">作者</label><input id="v7PluginAuthor" data-v7-plugin-author placeholder="Community"></div></div><div class="inline-actions"><button class="btn btn-primary btn-sm" type="button" data-v7-plugin-install>安装插件</button><button class="btn btn-secondary btn-sm" type="button" data-v7-plugin-refresh>刷新</button></div><div class="table-wrap"><table class="table"><thead><tr><th>插件</th><th>版本</th><th>类型</th><th>状态</th><th>操作</th></tr></thead><tbody data-v6-plugin-list><tr><td colspan="5" class="empty-hint">正在加载</td></tr></tbody></table></div></section><section class="card" data-v75-mcp-connectors><div class="panel-heading"><div><h2>MCP Connectors</h2><p class="panel-subtitle">AI 只能调用已授权的只读工具；所有调用经过 HostAccessResolver 和 Audit。</p></div><span class="ui-status-badge" data-v75-mcp-status>加载中</span></div><div class="table-wrap"><table class="table"><thead><tr><th>Connector</th><th>版本</th><th>类型</th><th>Capabilities</th><th>状态</th></tr></thead><tbody data-v75-mcp-list><tr><td colspan="5" class="empty-hint">正在加载</td></tr></tbody></table></div></section></main><script src="/static/js/v6-api.js"></script><script src="/static/js/v6-plugins-runtime.js"></script><script src="/static/js/mcp-runtime.js"></script>`

const productionHostGroupsContent = `<main data-v6-host-groups><section class="card"><div class="panel-heading"><div><h2>服务器分组与标签</h2><p class="panel-subtitle">用于多服务器总览筛选；成员只能查看已授权主机。</p></div><span class="ui-status-badge" data-v6-hostmeta-status>加载中</span></div><div class="form-grid"><div class="form-field"><label for="v6GroupName">分组名称</label><input id="v6GroupName" data-v6-group-name placeholder="生产"></div><div class="form-field"><label for="v6GroupDescription">说明</label><input id="v6GroupDescription" data-v6-group-description placeholder="生产环境主机"></div><div class="form-field"><label for="v6TagName">标签</label><input id="v6TagName" data-v6-tag-name placeholder="web"></div><div class="form-field"><label for="v6TagColor">颜色</label><input id="v6TagColor" data-v6-tag-color placeholder="#2563eb"></div></div><div class="inline-actions"><button class="btn btn-primary btn-sm" type="button" data-v6-create-group>创建分组</button><button class="btn btn-secondary btn-sm" type="button" data-v6-create-tag>创建标签</button><button class="btn btn-secondary btn-sm" type="button" data-v6-hostmeta-refresh>刷新</button></div><div class="table-wrap"><table class="table"><thead><tr><th>分组</th><th>说明</th><th>ID</th></tr></thead><tbody data-v6-group-list><tr><td colspan="3" class="empty-hint">正在加载</td></tr></tbody></table></div><div class="table-wrap"><table class="table"><thead><tr><th>标签</th><th>颜色</th><th>ID</th></tr></thead><tbody data-v6-tag-list><tr><td colspan="3" class="empty-hint">正在加载</td></tr></tbody></table></div></section></main><script src="/static/js/v6-api.js"></script><script src="/static/js/v6-hostmeta-runtime.js"></script>`

func (s *Server) pluginsAPI(writer http.ResponseWriter, request *http.Request) {
	if s.services.Plugins == nil || s.services.Auth == nil {
		writeAPIError(writer, http.StatusServiceUnavailable, "plugin manager unavailable")
		return
	}
	user, ok := s.currentAuthUser(writer, request)
	if !ok {
		return
	}
	if request.Method != http.MethodGet && !s.featureEnabled(request.Context(), "plugin_marketplace") {
		writeAPIError(writer, http.StatusForbidden, "plugin marketplace is not enabled by license")
		return
	}
	path := strings.Trim(request.URL.Path, "/")
	path = strings.TrimPrefix(path, "api/v6/plugins")
	path = strings.TrimPrefix(path, "api/v7/plugins")
	path = strings.Trim(path, "/")
	if request.Method == http.MethodGet {
		items, err := s.services.Plugins.List(request.Context())
		if err != nil {
			writeAPIError(writer, http.StatusServiceUnavailable, "plugin list unavailable")
			return
		}
		if path != "" {
			id := strings.ToLower(strings.TrimSpace(path))
			for _, item := range items {
				if item.ID == id {
					writeHostJSON(writer, http.StatusOK, map[string]any{"success": true, "plugin": item})
					return
				}
			}
			writeAPIError(writer, http.StatusNotFound, "plugin not found")
			return
		}
		writeHostJSON(writer, http.StatusOK, map[string]any{"success": true, "plugins": items})
		return
	}
	if user.Role != "admin" {
		writeAPIError(writer, http.StatusForbidden, "admin access required")
		return
	}
	if request.Method == http.MethodPost && path == "" {
		var item plugin.Plugin
		if !decodeAgentRequest(writer, request, &item) {
			return
		}
		// Built-in status is owned by the server registry; API callers may
		// register an extension, but cannot forge a protected core plugin.
		item.BuiltIn = false
		item, err := s.services.Plugins.Install(request.Context(), item)
		if err != nil {
			writeAPIError(writer, http.StatusBadRequest, err.Error())
			return
		}
		s.recordAudit(request.Context(), user, "plugin.register", "", item.ID, "success", "plugin registered")
		writeHostJSON(writer, http.StatusCreated, map[string]any{"success": true, "plugin": item})
		return
	}
	id := strings.Trim(path, "/")
	if id == "" || request.Method != http.MethodPatch && request.Method != http.MethodDelete {
		writeAPIError(writer, http.StatusMethodNotAllowed, "plugin method not allowed")
		return
	}
	if request.Method == http.MethodDelete {
		if err := s.services.Plugins.Uninstall(request.Context(), id); err != nil {
			status := http.StatusBadRequest
			if errors.Is(err, plugin.ErrMissing) {
				status = http.StatusNotFound
			}
			writeAPIError(writer, status, err.Error())
			return
		}
		s.recordAudit(request.Context(), user, "plugin.uninstall", "", id, "success", "plugin uninstalled")
		writeHostJSON(writer, http.StatusOK, map[string]any{"success": true})
		return
	}
	var input struct {
		Enabled *bool  `json:"enabled"`
		Version string `json:"version"`
	}
	if !decodeAgentRequest(writer, request, &input) {
		return
	}
	if input.Version != "" {
		item, err := s.services.Plugins.Upgrade(request.Context(), id, input.Version)
		if err != nil {
			writeAPIError(writer, http.StatusBadRequest, err.Error())
			return
		}
		s.recordAudit(request.Context(), user, "plugin.upgrade", "", item.ID, "success", "plugin upgraded")
		writeHostJSON(writer, http.StatusOK, map[string]any{"success": true, "plugin": item})
		return
	}
	if input.Enabled == nil {
		writeAPIError(writer, http.StatusBadRequest, "enabled or version is required")
		return
	}
	item, err := s.services.Plugins.SetEnabled(request.Context(), id, *input.Enabled)
	if err != nil {
		writeAPIError(writer, http.StatusNotFound, err.Error())
		return
	}
	s.recordAudit(request.Context(), user, "plugin.toggle", "", item.ID, "success", "plugin state changed")
	writeHostJSON(writer, http.StatusOK, map[string]any{"success": true, "plugin": item})
}

func (s *Server) hostGroupsAPI(writer http.ResponseWriter, request *http.Request) {
	if s.services.HostMeta == nil || s.services.Auth == nil {
		writeAPIError(writer, http.StatusServiceUnavailable, "host metadata unavailable")
		return
	}
	user, ok := s.currentAuthUser(writer, request)
	if !ok {
		return
	}
	path := strings.Trim(strings.TrimPrefix(request.URL.Path, "/api/v6/host-groups"), "/")
	if request.Method == http.MethodGet && path == "" {
		groups, tags, gErr, tErr := s.visibleHostMetadata(request.Context(), user)
		if gErr != nil || tErr != nil {
			writeAPIError(writer, http.StatusServiceUnavailable, "host metadata unavailable")
			return
		}
		writeHostJSON(writer, http.StatusOK, map[string]any{"success": true, "groups": groups, "tags": tags})
		return
	}
	if user.Role != "admin" {
		writeAPIError(writer, http.StatusForbidden, "admin access required")
		return
	}
	if request.Method == http.MethodPost && path == "" {
		var input struct {
			Kind, Name, Description, Color string `json:"-"`
		}
		var raw map[string]any
		if !decodeAgentRequest(writer, request, &raw) {
			return
		}
		kind, _ := raw["kind"].(string)
		name, _ := raw["name"].(string)
		description, _ := raw["description"].(string)
		color, _ := raw["color"].(string)
		input.Kind, input.Name, input.Description, input.Color = kind, name, description, color
		if strings.EqualFold(kind, "tag") {
			item, err := s.services.HostMeta.CreateTag(request.Context(), name, color)
			if err != nil {
				writeAPIError(writer, http.StatusBadRequest, err.Error())
				return
			}
			s.recordAudit(request.Context(), user, "host.tag.create", "", item.ID, "success", "host tag created")
			writeHostJSON(writer, http.StatusCreated, map[string]any{"success": true, "tag": item})
			return
		}
		item, err := s.services.HostMeta.CreateGroup(request.Context(), name, description)
		if err != nil {
			writeAPIError(writer, http.StatusBadRequest, err.Error())
			return
		}
		s.recordAudit(request.Context(), user, "host.group.create", "", item.ID, "success", "host group created")
		writeHostJSON(writer, http.StatusCreated, map[string]any{"success": true, "group": item})
		return
	}
	if path != "" && request.Method == http.MethodPatch {
		var input struct{ Name, Description string }
		if !decodeAgentRequest(writer, request, &input) {
			return
		}
		item, err := s.services.HostMeta.UpdateGroup(request.Context(), path, input.Name, input.Description)
		if err != nil {
			writeAPIError(writer, http.StatusBadRequest, err.Error())
			return
		}
		s.recordAudit(request.Context(), user, "host.group.update", "", item.ID, "success", "host group updated")
		writeHostJSON(writer, http.StatusOK, map[string]any{"success": true, "group": item})
		return
	}
	if path != "" && request.Method == http.MethodDelete {
		if err := s.services.HostMeta.DeleteGroup(request.Context(), path); err != nil {
			writeAPIError(writer, http.StatusNotFound, err.Error())
			return
		}
		s.recordAudit(request.Context(), user, "host.group.delete", "", path, "success", "host group deleted")
		writeHostJSON(writer, http.StatusOK, map[string]any{"success": true})
		return
	}
	writeAPIError(writer, http.StatusMethodNotAllowed, "host group method not allowed")
}

func (s *Server) visibleHostMetadata(ctx context.Context, user auth.User) ([]hostmeta.Group, []hostmeta.Tag, error, error) {
	if user.Role == "admin" {
		groups, gErr := s.services.HostMeta.Groups(ctx)
		tags, tErr := s.services.HostMeta.Tags(ctx)
		return groups, tags, gErr, tErr
	}
	if s.services.Hosts == nil {
		return nil, nil, hosts.ErrDenied, nil
	}
	visible, err := s.services.Hosts.AccessibleHosts(toHostUser(user))
	if err != nil {
		return nil, nil, err, nil
	}
	groupByID := map[string]hostmeta.Group{}
	tagByID := map[string]hostmeta.Tag{}
	for _, host := range visible {
		metadata, err := s.services.HostMeta.Get(ctx, host.ID)
		if err != nil {
			return nil, nil, err, nil
		}
		if metadata.Group != nil {
			groupByID[metadata.Group.ID] = *metadata.Group
		}
		for _, tag := range metadata.Tags {
			tagByID[tag.ID] = tag
		}
	}
	groups := make([]hostmeta.Group, 0, len(groupByID))
	for _, group := range groupByID {
		groups = append(groups, group)
	}
	tags := make([]hostmeta.Tag, 0, len(tagByID))
	for _, tag := range tagByID {
		tags = append(tags, tag)
	}
	return groups, tags, nil, nil
}

func (s *Server) hostMetadataAPI(writer http.ResponseWriter, request *http.Request) {
	if s.services.HostMeta == nil || s.services.Hosts == nil {
		writeAPIError(writer, http.StatusServiceUnavailable, "host metadata unavailable")
		return
	}
	user, ok := s.currentAuthUser(writer, request)
	if !ok {
		return
	}
	path := strings.Trim(strings.TrimPrefix(request.URL.Path, "/api/v6/hosts/"), "/")
	parts := strings.Split(path, "/")
	if len(parts) != 2 || parts[1] != "metadata" {
		writeAPIError(writer, http.StatusBadRequest, "invalid host metadata path")
		return
	}
	hostID := parts[0]
	if _, err := s.services.Hosts.AuthorizeHost(toHostUser(user), hostID); err != nil {
		writeAPIError(writer, http.StatusForbidden, "host access denied")
		return
	}
	if request.Method == http.MethodGet {
		item, err := s.services.HostMeta.Get(request.Context(), hostID)
		if err != nil {
			writeAPIError(writer, http.StatusBadGateway, "host metadata unavailable")
			return
		}
		writeHostJSON(writer, http.StatusOK, map[string]any{"success": true, "metadata": item})
		return
	}
	if request.Method != http.MethodPatch || user.Role != "admin" {
		writeAPIError(writer, http.StatusForbidden, "admin access required")
		return
	}
	var input struct {
		GroupID string   `json:"groupId"`
		TagIDs  []string `json:"tagIds"`
	}
	if !decodeAgentRequest(writer, request, &input) {
		return
	}
	item, err := s.services.HostMeta.Set(request.Context(), hostID, input.GroupID, input.TagIDs)
	if err != nil {
		writeAPIError(writer, http.StatusBadRequest, err.Error())
		return
	}
	s.recordAudit(request.Context(), user, "host.metadata.update", hostID, "", "success", "host metadata updated")
	writeHostJSON(writer, http.StatusOK, map[string]any{"success": true, "metadata": item})
}

func (s *Server) currentAuthUser(writer http.ResponseWriter, request *http.Request) (auth.User, bool) {
	cookie, err := request.Cookie(sessionCookie)
	if err != nil || s.services.Auth == nil {
		writeAPIError(writer, http.StatusUnauthorized, "authentication required")
		return auth.User{}, false
	}
	user, err := s.services.Auth.CurrentUser(request.Context(), cookie.Value)
	if err != nil {
		writeAPIError(writer, http.StatusUnauthorized, "authentication required")
		return auth.User{}, false
	}
	return user, true
}

func (s *Server) featureEnabled(ctx context.Context, feature string) bool {
	if s.services.License == nil {
		return true
	}
	return s.services.License.Require(ctx, feature) == nil
}

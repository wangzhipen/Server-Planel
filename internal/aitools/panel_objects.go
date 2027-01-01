package aitools

// Shapes for maps, inline handlers and request-only projections. Dynamic
// keys come from the selected template, resource, or current configuration.
// Angle-bracket labels document key patterns and are never literal keys.
var (
	appPorts  = map[string]string{"<端口名>": "integer，键来自模板 ports.name，值为宿主机端口"}
	appConfig = map[string]map[string]string{
		"ports":   appPorts,
		"volumes": {"<卷名>": "string，键来自模板 volumes.name，值为允许目录下的宿主机路径"},
		"values":  {"<变量名>": "按模板 variables 的 key、type、required 和 options 填写，敏感变量到专页处理"},
	}
	kubeObjects = map[string]string{
		"apiVersion": "string", "kind": "string", "metadata": "object，核对 name、namespace 和 labels",
		"<资源字段>": "按资源类型填写。先预览，使用返回的原对象与 digest，不要在聊天中提交 Secret 内容",
	}
	blueprintInputs = map[string]string{"<蓝图字段>": "以选中蓝图的输入定义和预览为准，保留未改值"}
	trialOptions    = map[string]string{"minutes": "integer，试运行分钟数"}
	dataValues      = map[string]string{"<列名>": "string 或 null，列名来自表结构，null 与空字符串不同"}
)
var panelObjectFields = map[string]map[string]map[string]string{
	"V8AppInstallRequest":       appConfig,
	"V8AppConfigUpdateRequest":  appConfig,
	"V8AppPreflightRequest":     {"ports": appPorts},
	"V8K8sChangeInput":          {"objects": kubeObjects},
	"V8K8sYAMLInput":            {"objects": kubeObjects},
	"V8K8sBlueprintInput":       {"values": blueprintInputs},
	"V8K8sBlueprintApplyInput":  {"objects": kubeObjects, "values": blueprintInputs},
	"V8K8sConfigInput":          {"set": {"<配置项名称>": "string，新值。敏感配置请在专页操作"}},
	"V8K8sNetPolInput":          {"podSelector": {"<标签键>": "string，标签值。空选择器可能匹配整个命名空间"}},
	"V8K8sRestoreInput":         {"storageMap": {"<原存储类>": "string，目标集群中实际存在的存储类名称"}},
	"V8UserGroupsInput":         {"grants": {"groupId": "string，来自 hostgroups.list", "level": "string，按现有授权级别核对", "expiresAt": "string?，到期时间。使用 grants 时请核对整组授权"}},
	"V8HostWatchInput":          {"watch": {"id": "string?", "hostId": "string", "name": "string", "kind": "string", "target": "string", "pattern": "string?", "regex": "boolean?", "operator": "string?", "threshold": "number", "minutes": "integer", "level": "string", "enabled": "boolean"}},
	"V8AuditExportInput":        {"webhook": {"enabled": "boolean", "url": "string，含认证的地址由专页配置", "auditOnly": "boolean", "secret": "使用审计导出设置页配置，勿在对话中提交"}},
	"V8AuditInvestigationItems": {"items": {"layer": "string，证据来源", "refId": "string，原事件或证据标识", "hostId": "string?", "at": "事件时间，保留原值", "summary": "string?", "note": "string?"}},
	"V8AuditRulesInput":         {"rules": {"<规则标识>": "object，enabled 为 boolean，threshold、window、factor 为可选整数。读取当前规则后完整保存"}},
	"V8BatchExecRequest":        {"params": {"<脚本参数名>": "string，键对应脚本 params.name，核对每台主机的实际参数"}},
	"V8ComposeEnvSave":          {"trial": trialOptions},
	"V8ComposeSave":             {"trial": trialOptions},
	"V8HostSoftConfigSave":      {"trial": trialOptions},
	"V8ServiceUnitSave":         {"trial": trialOptions},
	"V8SystemdUnitInput":        {"env": {"<环境变量名>": "string，避免传入敏感变量"}},
	"V8DockerAction":            {"projectFiles": {"<项目文件名>": "string，文件内容。先核对项目路径和当前版本"}},
	"V8DatabaseDataRequest":     {"filters": dataValues, "key": dataValues, "original": dataValues, "values": dataValues},
	"V8MongoRequest":            {"conn": {"port": "integer", "container": "string?", "username": "string?", "authDb": "string?", "credentialId": "string?，引用已保存凭据"}},
	"V8RedisRequest":            {"conn": {"host": "string?", "port": "integer?", "db": "integer?", "container": "string?", "credentialId": "string?，引用已有凭据"}},
	"V8DDNSInput":               {"entry": {"id": "string?", "account": "string，账号标识", "zone": "string", "name": "string", "type": "string", "source": "string", "hostId": "string?", "minutes": "integer", "enabled": "boolean"}},
	"V8DNSRecordsInput":         {"record": {"id": "string?", "name": "string", "type": "string", "value": "string", "ttl": "integer", "priority": "integer?", "proxied": "boolean?", "enabled": "boolean"}},
	"V8LogSourcesInput":         {"sources": {"kind": "string，服务、容器或文件的来源类型", "target": "string，服务名、容器名或允许的日志路径。列表会整份替换"}},
	"V8PluginInstallRequest":    {"manifest": {"id": "string", "name": "string", "version": "string", "description": "string?", "type": "string", "frontend": "boolean", "backend": "boolean", "permissions": "string[]", "mcpTools": "object[]，保留原定义。优先在专页核对原始签名包"}},
	"V8SecretStoreInput":        {"auth": {"<认证字段>": "随 authMethod 变化。不要在聊天中传入令牌、客户端密钥或角色密钥，认证信息在专页设置"}},
	"V8SecurityPolicyInput":     {"content": {"<策略字段>": "由路径 kind 决定，ssh、firewall 或 hardening。读取对应策略，保留其他字段，确认后整份提交"}},
	"V8SiteMoveInput":           {"request": {"sourceHost": "string，源主机 ID", "targetHost": "string，目标主机 ID", "domain": "string", "database": "string?", "disableSource": "boolean，是否停用源站点"}},
	"V8SiteSettingsInput":       {"auth": {"user": "string，沿用现有用户名", "password": "密码请在网站设置页处理，勿在对话中传入"}},
}

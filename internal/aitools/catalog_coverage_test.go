package aitools

import (
	"sort"
	"strings"
	"testing"
)

// A request field the contracts only call "object" tells the AI assistant
// nothing about what to fill in (audit 2026-12-05: probe.checkCreate). New
// ones must be described in nestedRequestTypes; the fields below predate this
// check and are free-form maps or still to be described. Shrink the list, do
// not grow it.
var undescribedObjectFields = map[string]bool{
	"V8AppConfigUpdateRequest.ports":         true,
	"V8AppConfigUpdateRequest.values":        true,
	"V8AppConfigUpdateRequest.volumes":       true,
	"V8AppInstallRequest.ports":              true,
	"V8AppInstallRequest.values":             true,
	"V8AppInstallRequest.volumes":            true,
	"V8AppPreflightRequest.ports":            true,
	"V8AuditExportInput.archive":             true,
	"V8AuditExportInput.syslog":              true,
	"V8AuditExportInput.webhook":             true,
	"V8AuditInvestigationItems.items":        true,
	"V8AuditRulesInput.rules":                true,
	"V8BatchExecRequest.params":              true,
	"V8BatchScriptInput.params":              true,
	"V8ComposeEnvSave.entries":               true,
	"V8ComposeEnvSave.trial":                 true,
	"V8ComposeSave.trial":                    true,
	"V8DDNSInput.entry":                      true,
	"V8DNSRecordsInput.record":               true,
	"V8DatabaseDataRequest.filters":          true,
	"V8DatabaseDataRequest.key":              true,
	"V8DatabaseDataRequest.original":         true,
	"V8DatabaseDataRequest.values":           true,
	"V8DockerAction.projectFiles":            true,
	"V8GitDeployEnvSave.vars":                true,
	"V8HostSoftConfigSave.trial":             true,
	"V8HostWatchInput.watch":                 true,
	"V8K8sBlueprintApplyInput.objects":       true,
	"V8K8sBlueprintApplyInput.values":        true,
	"V8K8sBlueprintInput.values":             true,
	"V8K8sBuildSourceInput.target":           true,
	"V8K8sChangeInput.objects":               true,
	"V8K8sConfigInput.set":                   true,
	"V8K8sNetPolInput.podSelector":           true,
	"V8K8sProjectInput.defaults":             true,
	"V8K8sProjectInput.members":              true,
	"V8K8sProjectInput.quota":                true,
	"V8K8sRestoreInput.storageMap":           true,
	"V8K8sTeardownInput.agents":              true,
	"V8K8sTuningInput.targets":               true,
	"V8K8sUpgradeInput.agents":               true,
	"V8K8sYAMLInput.objects":                 true,
	"V8LogSourcesInput.sources":              true,
	"V8LoginPageSettingsInput.login":         true,
	"V8MongoRequest.conn":                    true,
	"V8NotifyChannelsInput.channels":         true,
	"V8PluginInstallRequest.manifest":        true,
	"V8RedisRequest.conn":                    true,
	"V8SecretStoreInput.auth":                true,
	"V8SecurityCenterSettingsInput.fail2ban": true,
	"V8SecurityPolicyInput.content":          true,
	"V8SecuritySettingsInput.policy":         true,
	"V8ServiceUnitSave.trial":                true,
	"V8SiteMoveInput.request":                true,
	"V8SiteSettingsInput.auth":               true,
	"V8SiteSettingsInput.cc":                 true,
	"V8SiteSettingsInput.paths":              true,
	"V8SiteSettingsInput.redirect":           true,
	"V8SiteSettingsInput.rewrite":            true,
	"V8SiteSettingsInput.tuning":             true,
	"V8SiteSettingsInput.upstream":           true,
	"V8SiteSslCopy.targets":                  true,
	"V8SystemSettingsInput.system":           true,
	"V8SystemdUnitInput.env":                 true,
	"V8UserGroupsInput.grants":               true,
	"V8WireGuardInput.create":                true,
	"V8WireGuardInput.peer":                  true,
}

// Routes whose request is a bare "object" with no schema, from before this
// check.
var schemalessRequests = map[string]bool{
	"settings.panel.update": true,
	"aiops.settings.save":   true,
}

func TestCatalogDescribesRequestObjects(t *testing.T) {
	var missing, stale []string
	used := map[string]bool{}
	for _, op := range panelCatalog().operations {
		if op.Request != "" && op.Fields == nil && !schemalessRequests[op.Name] {
			missing = append(missing, op.Name+": request "+op.Request+" has no schema in the contract")
		}
		for field, typ := range op.Fields {
			base := strings.TrimSuffix(strings.TrimSuffix(typ, "?"), "[]")
			if base != "object" || nestedRequestTypes[op.Request][field] != nil {
				continue
			}
			key := op.Request + "." + field
			used[key] = true
			if !undescribedObjectFields[key] {
				missing = append(missing, op.Name+": "+key+" is an untyped object")
			}
		}
	}
	for key := range undescribedObjectFields {
		if !used[key] {
			stale = append(stale, key)
		}
	}
	sort.Strings(missing)
	sort.Strings(stale)
	if len(missing) > 0 {
		t.Errorf("the AI assistant cannot fill these request fields; add the Go type to nestedRequestTypes (catalog_nested.go) or give the contract a schema:\n  %s", strings.Join(missing, "\n  "))
	}
	if len(stale) > 0 {
		t.Errorf("remove from undescribedObjectFields, no longer untyped:\n  %s", strings.Join(stale, "\n  "))
	}
}

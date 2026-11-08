import "./generated/v8.js";
import type {
  SERVER_PANEL_V8_API,
  V8AIChatRequest,
  V8AIDiagnosticRequest,
  V8AICapabilityResult,
  V8AIProviderInput,
  V8AIProviderList,
  V8AIProviderResult,
  V8AIMemoryList,
  V8AIOpsExecuteInput,
  V8AIOpsPlanInput,
  V8AIOpsPlanResult,
  V8DashboardOperations,
  V8MonitoringStatus,
  V8MonitoringCurrent,
  V8MonitoringRange,
  V8MonitoringOverview,
  V8MonitoringPanel,
  V8MonitoringPanelData,
  V8MonitoringPanelBaselines,
  V8MonitoringCompare,
  V8MonitoringTop,
  V8MonitoringLongTerm,
  V8MonitoringPanelSection,
  V8MonitoringPanels,
  V8MonitoringGrafana,
  V8MonitoringAlerts,
  V8DeploymentCatalog,
  V8DeploymentConfirmRequest,
  V8DeploymentCreateRequest,
  V8DeploymentLogs,
  V8DeploymentPlanRequest,
  V8DeploymentPlanResult,
  V8DeploymentTask,
  V8DeploymentTaskList,
  V8DeploymentTaskResult,
  V8AppActionRequest,
  V8AppConfigUpdateRequest,
  V8AppConfirmRequest,
  V8AppDeploymentList,
  V8AppInstallRequest,
  V8AppInstallResult,
  V8AppInstance,
  V8AppInstanceActionResult,
  V8AppInstanceList,
  V8AppInstanceResult,
  V8AppLogs,
  V8AppPreflightRequest,
  V8AppPreflightResult,
  V8AppTemplate,
  V8AppTemplateList,
  V8AppTemplateResult,
  V8AppTemplateSummary,
  V8AppUninstallRequest,
  V8AppUpgradeRequest,
  V8BackupArtifact,
  V8BackupArtifactResult,
  V8BackupArtifactList,
  V8BackupConfirmRequest,
  V8BackupCreateRequest,
  V8BackupCreateResult,
  V8BackupJob,
  V8BackupOverview,
  V8BackupPolicy,
  V8BackupPolicyList,
  V8BackupPolicyResult,
  V8BackupPlanRequest,
  V8BackupPlanResult,
  V8BackupPreflightRequest,
  V8BackupPreflightResult,
  V8BackupRestorePlanRequest,
  V8BackupRestorePlanResult,
  V8BackupRestoreRequest,
  V8BackupRestoreResult,
  V8BackupRestoreJob,
  V8BackupSource,
  V8BackupStorage,
  V8BackupStorageList,
  V8DatabaseBackups,
  V8DatabaseConfirm,
  V8DatabasePassword,
  V8DatabaseRequest,
  V8DatabaseResponse,
  V8DatabaseResult,
  V8DockerSnapshot,
  V8DockerAction,
  V8Host,
  V8HostInput,
  V8HostCapabilities,
  V8HostWorkspace,
  V8HostOperationRequest,
  V8HostOperationResult,
  V8HostList,
  V8HostResult,
  V8CredentialInput,
  V8CredentialPublic,
  V8CredentialResult,
  V8MCPContract,
  V8MCPToolList,
  V8MCPConnectorList,
  V8Plugin,
  V8PluginContract,
  V8PluginInstallRequest,
  V8PluginList,
  V8PluginResult,
  V8PluginStateRequest,
  V8ServiceActionRequest,
  V8ServiceList,
  V8NotificationReadState,
  V8NotificationReadRequest,
  V8NotificationReadAllRequest,
  V8SQLiteDiagnostics,
  V8Result,
  V8SoftwareCompatibility,
  DesktopTarget,
  V8DesktopCapabilities,
  V8RemoteDesktopStatus,
  V8DesktopSessionRequest,
  V8DesktopSessionResult,
  V8DesktopProvisionRequest,
  V8DesktopProvisionResult,
} from "./generated/v8";

type V8Client = typeof SERVER_PANEL_V8_API;

declare global {
  var SERVER_PANEL_V8_API: V8Client;
}

export type {
  V8AICapabilityResult,
  V8AIChatRequest,
  V8AIDiagnosticRequest,
  V8AIProviderInput,
  V8AIProviderList,
  V8AIProviderResult,
  V8AIMemoryList,
  V8AIOpsExecuteInput,
  V8AIOpsPlanInput,
  V8AIOpsPlanResult,
  V8DashboardOperations,
  V8MonitoringStatus,
  V8MonitoringCurrent,
  V8MonitoringRange,
  V8MonitoringOverview,
  V8MonitoringPanel,
  V8MonitoringPanelData,
  V8MonitoringPanelBaselines,
  V8MonitoringCompare,
  V8MonitoringTop,
  V8MonitoringLongTerm,
  V8MonitoringPanelSection,
  V8MonitoringPanels,
  V8MonitoringGrafana,
  V8MonitoringAlerts,
  V8DeploymentCatalog,
  V8DeploymentConfirmRequest,
  V8DeploymentCreateRequest,
  V8DeploymentLogs,
  V8DeploymentPlanRequest,
  V8DeploymentPlanResult,
  V8DeploymentTask,
  V8DeploymentTaskList,
  V8DeploymentTaskResult,
  V8AppActionRequest,
  V8AppConfigUpdateRequest,
  V8AppConfirmRequest,
  V8AppDeploymentList,
  V8AppInstallRequest,
  V8AppInstallResult,
  V8AppInstance,
  V8AppInstanceActionResult,
  V8AppInstanceList,
  V8AppInstanceResult,
  V8AppLogs,
  V8AppPreflightRequest,
  V8AppPreflightResult,
  V8AppTemplate,
  V8AppTemplateList,
  V8AppTemplateResult,
  V8AppTemplateSummary,
  V8AppUninstallRequest,
  V8AppUpgradeRequest,
  V8BackupArtifact,
  V8BackupArtifactResult,
  V8BackupArtifactList,
  V8BackupConfirmRequest,
  V8BackupCreateRequest,
  V8BackupCreateResult,
  V8BackupJob,
  V8BackupOverview,
  V8BackupPolicy,
  V8BackupPolicyList,
  V8BackupPolicyResult,
  V8BackupPlanRequest,
  V8BackupPlanResult,
  V8BackupPreflightRequest,
  V8BackupPreflightResult,
  V8BackupRestorePlanRequest,
  V8BackupRestorePlanResult,
  V8BackupRestoreRequest,
  V8BackupRestoreResult,
  V8BackupRestoreJob,
  V8BackupSource,
  V8BackupStorage,
  V8BackupStorageList,
  V8DatabaseBackups,
  V8DatabaseConfirm,
  V8DatabasePassword,
  V8DatabaseRequest,
  V8DatabaseResponse,
  V8DatabaseResult,
  V8DockerSnapshot,
  V8DockerAction,
  V8Host,
  V8HostInput,
  V8HostCapabilities,
  V8HostWorkspace,
  V8HostOperationRequest,
  V8HostOperationResult,
  V8HostList,
  V8HostResult,
  V8CredentialInput,
  V8CredentialPublic,
  V8CredentialResult,
  V8MCPContract,
  V8MCPToolList,
  V8MCPConnectorList,
  V8Plugin,
  V8PluginContract,
  V8PluginInstallRequest,
  V8PluginList,
  V8PluginResult,
  V8PluginStateRequest,
  V8ServiceActionRequest,
  V8ServiceList,
  V8NotificationReadState,
  V8NotificationReadRequest,
  V8NotificationReadAllRequest,
  V8SQLiteDiagnostics,
  V8Result,
  V8SoftwareCompatibility,
  DesktopTarget,
  V8DesktopCapabilities,
  V8RemoteDesktopStatus,
  V8DesktopSessionRequest,
  V8DesktopSessionResult,
  V8DesktopProvisionRequest,
  V8DesktopProvisionResult,
};

export const v8Api: V8Client = globalThis.SERVER_PANEL_V8_API;
export const V8_CONTRACT_HASH = v8Api.contractHash;

// WebSocket endpoints are part of the V8 transport contract as well. Keep
// URL construction beside the typed client so pages cannot drift back to a
// removed compatibility transport.
export function v8TerminalURL(hostId: string, _mode?: string) {
	const encoded = encodeURIComponent(hostId);
  return `/ws/v8/terminal?hostId=${encoded}`;
}

export function v8FileURL(hostId: string, _mode?: string) {
	const encoded = encodeURIComponent(hostId);
  return `/ws/v8/files?hostId=${encoded}`;
}

export function v8DatabaseBackupURL(hostId: string, backupId: string) {
  return `/api/v8/hosts/${encodeURIComponent(hostId)}/database/backups/${encodeURIComponent(backupId)}/download`;
}

export function v8DesktopWebSocketURL(sessionId: string) {
  const scheme = window.location.protocol === "https:" ? "wss:" : "ws:";
  return `${scheme}//${window.location.host}/ws/v8/desktop/${encodeURIComponent(sessionId)}`;
}

export function v8VMLabConsoleURL(instanceID: string) {
  return `/ws/v8/vmlab/instances/${encodeURIComponent(instanceID)}/console`;
}

export type V8AIProviderRecord = Record<string, unknown>;

export function providerID(provider: V8AIProviderRecord | undefined) {
  return String(provider?.id || provider?.ID || "");
}

export function providerModel(provider: V8AIProviderRecord | undefined) {
  return String(provider?.model || provider?.Model || "");
}

export function providerIsEnabled(provider: V8AIProviderRecord) {
  return provider.enabled !== false;
}

export function selectAIProvider(data: V8AIProviderList | undefined): V8AIProviderRecord | undefined {
  const candidates = [...(data?.providers || []), ...(data?.managed || [])] as V8AIProviderRecord[];
  return candidates.find(providerIsEnabled);
}

/** Server-sent events for a live K8s list (see k8s.watch). */
/** One watch connection for several lists, each "resource:namespace". */
export function v8K8sWatchStreamsURL(clusterId: string, streams: string[]) {
  const query = new URLSearchParams({ streams: streams.join(",") });
  return `/api/v8/k8s/clusters/${encodeURIComponent(clusterId)}/watch?${query}`;
}

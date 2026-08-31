import "./generated/v8.js";
import type {
  SERVER_PANEL_V8_API,
  V8AIChatRequest,
  V8AIDiagnosticRequest,
  V8AICapabilityResult,
  V8AIProviderInput,
  V8AIProviderList,
  V8AIProviderResult,
  V8DashboardOperations,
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
  V8DockerSnapshot,
  V8DockerAction,
  V8Host,
  V8HostInput,
  V8HostCapabilities,
  V8HostList,
  V8HostResult,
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
  V8Result,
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
  V8DashboardOperations,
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
  V8DockerSnapshot,
  V8DockerAction,
  V8Host,
  V8HostInput,
  V8HostCapabilities,
  V8HostList,
  V8HostResult,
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
  V8Result,
};

export const v8Api: V8Client = globalThis.SERVER_PANEL_V8_API;
export const V8_CONTRACT_HASH = v8Api.contractHash;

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

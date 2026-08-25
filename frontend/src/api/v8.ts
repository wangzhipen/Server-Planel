import "./generated/v8.js";
import type {
  SERVER_PANEL_V8_API,
  V8AIChatRequest,
  V8AIDiagnosticRequest,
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
  V8DockerSnapshot,
  V8Host,
  V8HostCapabilities,
  V8HostList,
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
} from "./generated/v8";

type V8Client = typeof SERVER_PANEL_V8_API;

declare global {
  var SERVER_PANEL_V8_API: V8Client;
}

export type {
  V8AIChatRequest,
  V8AIDiagnosticRequest,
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
  V8DockerSnapshot,
  V8Host,
  V8HostCapabilities,
  V8HostList,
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
};

export const v8Api: V8Client = globalThis.SERVER_PANEL_V8_API;
export const V8_CONTRACT_HASH = v8Api.contractHash;

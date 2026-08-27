import "./generated/core.js";
import type { SERVER_PANEL_CORE_API as GeneratedCoreApi, CoreRequestOptions } from "./generated/core";
import type * as CoreTypes from "./generated/core";

type CoreApi = typeof GeneratedCoreApi;

declare global {
  var SERVER_PANEL_CORE_API: CoreApi;
}

export const coreApi: CoreApi = globalThis.SERVER_PANEL_CORE_API;
export const CORE_CONTRACT_VERSION = coreApi.contractVersion;
export type { CoreRequestOptions };
export type CoreHost = CoreTypes.CoreHost;
export type CoreHostInput = CoreTypes.CoreHostInput;
export type CoreMonitorSample = CoreTypes.CoreMonitorSample;
export type CoreOperationRequest = CoreTypes.CoreOperationRequest;
export type CoreTask = Record<string, any>;
export type CoreAuditEvent = Record<string, any>;

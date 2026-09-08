// Compatibility names for tests and external extensions. The React product
// has one runtime client: the generated typed V8 client. Keeping this alias
// avoids reintroducing a second browser transport through the old core map.
import { v8Api, v8FileURL, v8TerminalURL } from "./v8";
import type {
  V8Host as CoreHost,
  V8HostInput as CoreHostInput,
  V8HostOperationRequest as CoreOperationRequest,
} from "./v8";

export const coreApi = {
  ...v8Api,
  terminalURL: v8TerminalURL,
  fileURL: v8FileURL,
  contractVersion: "v8",
};
export const CORE_CONTRACT_VERSION = "v8";
export type CoreRequestOptions = Parameters<typeof v8Api.listHosts>[0];
export type { CoreHost, CoreHostInput, CoreOperationRequest };
export type CoreMonitorSample = Record<string, any>;
export type CoreTask = Record<string, any>;
export type CoreAuditEvent = Record<string, any>;

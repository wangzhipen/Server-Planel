import { V8_CONTRACT_HASH } from "./v8";

export interface RuntimeManifest {
  version?: string;
  commit?: string;
  apiContractHash?: string;
  frontendHash?: string;
  v8ContractHash?: string;
  mcpContractHash?: string;
  providerCapabilityHash?: string;
  apiVersionHash?: string;
  schemaHash?: string;
  pluginHash?: string;
}

export interface RuntimeManifestResponse {
  success: boolean;
  manifest?: RuntimeManifest;
  runtime?: RuntimeManifest;
}

export interface RuntimeContractState {
  status: "aligned" | "mismatch" | "unavailable" | "development";
  frontendHash: string;
  backendHash: string;
  v8Match: boolean;
  frontendMatch: boolean | null;
}

export const FRONTEND_HASH = import.meta.env.VITE_FRONTEND_HASH || "development";

export async function getRuntimeManifest(): Promise<RuntimeManifest> {
  const response = await fetch("/api/runtime", {
    credentials: "include",
    cache: "no-store",
    headers: { Accept: "application/json" },
  });
  if (!response.ok) throw new Error("Runtime Contract unavailable (" + response.status + ")");
  const body = (await response.json()) as RuntimeManifestResponse;
  return (body.manifest || body.runtime || body) as RuntimeManifest;
}

export function compareRuntimeContract(runtime: RuntimeManifest): RuntimeContractState {
  const backendHash = runtime.v8ContractHash || runtime.apiContractHash || "";
  const v8Match = Boolean(backendHash) && backendHash === V8_CONTRACT_HASH;
  const frontendMatch = FRONTEND_HASH === "development" ? null : runtime.frontendHash === FRONTEND_HASH;
  const status = !backendHash ? "unavailable" : !v8Match || frontendMatch === false ? "mismatch" : frontendMatch === null ? "development" : "aligned";
  return { status, frontendHash: FRONTEND_HASH, backendHash, v8Match, frontendMatch };
}

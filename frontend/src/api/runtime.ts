import { V8_CONTRACT_HASH } from "./v8";

export interface RuntimeManifest {
  version?: string;
  /** The public version ("1.0.0"); version is the internal build (C12). */
  productVersion?: string;
  commit?: string;
  apiContractHash?: string;
  frontendHash?: string;
  v8ContractHash?: string;
  mcpContractHash?: string;
  providerCapabilityHash?: string;
  apiVersionHash?: string;
  schemaHash?: string;
  pluginHash?: string;
  builtFrontendHash?: string;
  panelScheme?: "http" | "https";
  panelBaseURL?: string;
  apiBasePath?: "/api/v8";
  websocketScheme?: "ws" | "wss";
  agentEndpoint?: string;
}

export interface RuntimeManifestResponse {
  success: boolean;
  manifest?: RuntimeManifest;
  runtime?: RuntimeManifest;
}

export interface RuntimeContractState {
  status: "aligned" | "mismatch" | "unavailable" | "development" | "client" | "client-behind";
  frontendHash: string;
  backendHash: string;
  v8Match: boolean;
  frontendMatch: boolean | null;
}

export const FRONTEND_HASH =
  import.meta.env.VITE_FRONTEND_HASH || "development";

export async function getRuntimeManifest(signal?: AbortSignal): Promise<RuntimeManifest> {
  const response = await fetch("/api/v8/runtime", {
    credentials: "include",
    cache: "no-store",
    signal,
    headers: { Accept: "application/json" },
  });
  if (!response.ok)
    throw new Error("Runtime Contract unavailable (" + response.status + ")");
  const body = (await response.json()) as RuntimeManifestResponse;
  const runtime = (body.manifest || body.runtime || body) as RuntimeManifest;
  let builtFrontendHash = "development";
  try {
    const frontendResponse = await fetch(
      "/static/react/frontend-manifest.json",
      {
        credentials: "include",
        cache: "no-store",
        signal,
        headers: { Accept: "application/json" },
      },
    );
    if (frontendResponse.ok) {
      const frontend = (await frontendResponse.json()) as {
        frontendHash?: string;
      };
      builtFrontendHash = frontend.frontendHash || builtFrontendHash;
    }
  } catch {
    // Vite development and non-React deployments do not have the React
    // release manifest; they remain explicitly visible as development mode.
  }
  return { ...runtime, builtFrontendHash };
}

export function compareRuntimeContract(
  runtime: RuntimeManifest,
): RuntimeContractState {
  const backendHash = runtime.v8ContractHash || runtime.apiContractHash || "";
  const v8Match = Boolean(backendHash) && backendHash === V8_CONTRACT_HASH;
  const frontendHash = runtime.builtFrontendHash || FRONTEND_HASH;
  // The Windows client runs the interface built into it (its gateway answers
  // "client"), so there is no panel bundle to compare with, as in development.
  const frontendMatch =
    frontendHash === "development" || frontendHash === "client"
      ? null
      : runtime.frontendHash === frontendHash;
  // In the Windows client a different API contract means the client was built
  // from another release than the panel: it lines up again once the client
  // updates, so say that rather than a bare "mismatch".
  const status = !backendHash
    ? "unavailable"
    : !v8Match && frontendHash === "client"
      ? "client-behind"
    : !v8Match || frontendMatch === false
      ? "mismatch"
      : frontendMatch === null
        ? frontendHash === "client"
          ? "client"
          : "development"
        : "aligned";
  return { status, frontendHash, backendHash, v8Match, frontendMatch };
}

// Client-executed tools (plan CA2): tools the model may ask the Windows
// client to run on the user's own computer. The client registers a host that
// runs them (each behind its own native question); the conversation offers the
// host's tools with each turn and answers a "client_pending" card with the
// result. In a browser there is no host: the card says it needs the client,
// and skipping it tells the model to go another way.

import { clientDevice } from "@/lib/ai-workspace-choice";

export const CLIENT_PENDING = "client_pending";

export type ClientToolOutcome = { ok: boolean; content?: string; error?: string; image?: string };
export type ClientToolResult = ClientToolOutcome & { token: string };

export type ClientToolHost = {
  tools: readonly string[];
  run(tool: string, token: string, args: Record<string, unknown>): Promise<ClientToolOutcome>;
};

/** A card waiting for the client, read from a tool call. */
export type PendingClientCall = { token: string; tool: string; args: Record<string, unknown>; summary: string };

let host: ClientToolHost | null = null;

/** Registers the client's tool host; the returned function removes it. */
export function registerClientToolHost(next: ClientToolHost) {
  host = next;
  return () => {
    if (host === next) host = null;
  };
}

export function clientToolHost() {
  return host;
}

/** One user request can produce multiple automatic client-result turns. A
 * new server token is not a reason to open the same tab or dialog again.
 * Repeated cards stay available for an explicit Run click. */
export class ClientCallChain {
  private readonly started = new Set<string>();
  private readonly excluded = new Set<string>();

  allows(tool: string) {
    return !this.excluded.has(tool);
  }

  refuse(tool: string) {
    this.excluded.add(tool);
  }

  start(call: PendingClientCall) {
    if (!this.allows(call.tool)) return false;
    // The other three tools ask the user for input. Their caption is the
    // only argument, so changing the wording must not re-prompt the user.
    if (call.tool !== "local_open" && call.tool !== "local_net_check") {
      this.excluded.add(call.tool);
      return true;
    }
    const key = JSON.stringify([call.tool, call.args], (_key, value) =>
      value && typeof value === "object" && !Array.isArray(value)
        ? Object.fromEntries(Object.keys(value).sort().map((name) => [name, value[name]]))
        : value,
    );
    if (this.started.has(key)) return false;
    this.started.add(key);
    return true;
  }
}

/** What this page offers the model in a turn, or nothing outside the client. */
export function clientOffer(chain?: ClientCallChain): { tools: string[]; device?: string } | undefined {
  const device = clientDevice();
  const tools = host?.tools.filter((tool) => !chain || chain.allows(tool)) ?? [];
  if (!tools.length && !device) return undefined;
  return { tools, ...(device ? { device } : {}) };
}

const tokenPattern = /^ct_[0-9a-f]{32}$/;

function plain(value: unknown): Record<string, unknown> {
  return value && typeof value === "object" && !Array.isArray(value) ? value as Record<string, unknown> : {};
}

/** The waiting client call on a tool card, when it is one and still open. */
export function pendingClientCall(tool: { status: string; result?: unknown; resolution?: string } | undefined): PendingClientCall | null {
  if (!tool || tool.status !== CLIENT_PENDING || tool.resolution) return null;
  const data = plain(tool.result);
  const token = String(data.clientToken || "");
  const name = String(data.tool || "");
  if (!tokenPattern.test(token) || !name) return null;
  return { token, tool: name, args: plain(data.arguments), summary: String(data.summary || name) };
}

/** Runs one call on the client's host; without a host, or when it throws,
 * the answer says why it did not run. */
export async function runClientCall(call: PendingClientCall, current: ClientToolHost | null = host): Promise<ClientToolResult> {
  if (!current || !current.tools.includes(call.tool)) return { token: call.token, ok: false, error: "unavailable" };
  try {
    const outcome = await current.run(call.tool, call.token, call.args);
    return { token: call.token, ok: outcome.ok === true, ...(outcome.content ? { content: outcome.content } : {}), ...(outcome.error ? { error: outcome.error } : {}), ...(outcome.image ? { image: outcome.image } : {}) };
  } catch (error) {
    return { token: call.token, ok: false, error: error instanceof Error && error.message ? error.message.slice(0, 200) : "failed" };
  }
}

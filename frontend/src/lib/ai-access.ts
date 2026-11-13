// Whether the assistant may be used for a host, as the signed-in user sees it
// (plan I12). AI entry points on host pages show as unavailable with the
// reason instead of letting the user click and be refused.
import "@/i18n/pages/ai-access";
import { v8Api } from "@/api/v8";
import { useV8Query } from "@/hooks/use-v8-query";
import { usePageContext } from "@/lib/page-context";

export type HostAIAccessLevel = "full" | "readonly" | "off" | "denied";

export type HostAIAccess = { access: HostAIAccessLevel; canChange: boolean };

/** What an entry needs: reading only, or proposing changes too. */
export type AIEntryNeed = "read" | "change";

/** The dictionary key for why an entry is unavailable, or undefined when it is available. */
export function aiEntryBlock(access: HostAIAccess | undefined, need: AIEntryNeed): string | undefined {
  if (!access) return undefined;
  if (access.access === "denied") return "aiAccess.denied";
  if (access.access === "off") return "aiAccess.off";
  if (need === "change" && access.access === "readonly") return "aiAccess.readonly";
  if (need === "change" && !access.canChange) return "aiAccess.view";
  return undefined;
}

export function parseHostAIAccess(value: unknown): HostAIAccess | undefined {
  if (!value || typeof value !== "object") return undefined;
  const record = value as Record<string, unknown>;
  const access = record.access;
  if (access !== "full" && access !== "readonly" && access !== "off" && access !== "denied") return undefined;
  return { access, canChange: record.canChange === true };
}

/** The host's AI access for this user; the page's host when none is given. */
export function useHostAIAccess(hostId?: string): HostAIAccess | undefined {
  const pageHost = usePageContext().hostId;
  const id = hostId ?? pageHost ?? "";
  const query = useV8Query(
    `ai-host-access:${id}`,
    (signal) => v8Api.call<unknown>("GET", `/api/v8/ai/hosts/${encodeURIComponent(id)}/access`, undefined, { signal }),
    [id],
    { enabled: Boolean(id), cacheTtlMs: 30_000 },
  );
  return id ? parseHostAIAccess(query.data) : undefined;
}

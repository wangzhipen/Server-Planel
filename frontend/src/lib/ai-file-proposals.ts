// File changes the Agent proposes and the user has not yet confirmed (plan
// CA5). The assistant publishes its waiting config_edit cards here; the file
// manager shows those for the folder or file in view with the diff, and sends
// the user to the card to confirm. Confirming stays on the card.
import { useSyncExternalStore } from "react";

export type FileProposal = { token: string; conversationId: string; hostId: string; path: string; created: boolean; summary: string };

const owners = new Map<string, FileProposal[]>();
const listeners = new Set<() => void>();
let all: FileProposal[] = [];

function changed() {
  all = [...owners.values()].flat();
  listeners.forEach((listener) => listener());
}

function sameList(a: readonly FileProposal[] | undefined, b: readonly FileProposal[]) {
  return Boolean(a) && a!.length === b.length && a!.every((item, index) => item.token === b[index].token && item.conversationId === b[index].conversationId);
}

/** One assistant's waiting file changes; an empty list (or unmounting) clears them. */
export function publishFileProposals(owner: string, list: readonly FileProposal[]) {
  if (!list.length) {
    if (owners.delete(owner)) changed();
    return;
  }
  if (sameList(owners.get(owner), list)) return;
  owners.set(owner, [...list]);
  changed();
}

export function fileProposals() {
  return all;
}

export function useFileProposals() {
  return useSyncExternalStore(
    (listener) => {
      listeners.add(listener);
      return () => listeners.delete(listener);
    },
    () => all,
  );
}

function plain(value: unknown): Record<string, unknown> {
  return value && typeof value === "object" && !Array.isArray(value) ? value as Record<string, unknown> : {};
}

/** A waiting config_edit card as a proposal: its first summary line names the file. */
export function proposalFromCard(tool: { toolName: string; status: string; result?: unknown; resolution?: string } | undefined, conversationId: string): FileProposal | null {
  if (!tool || tool.status !== "confirmation_required" || tool.resolution) return null;
  const data = plain(tool.result);
  if (String(data.tool || tool.toolName) !== "config_edit") return null;
  const summary = typeof data.summary === "string" ? data.summary : "";
  const match = summary.split("\n", 1)[0].match(/^(修改文件|新建文件)：(\/[^\n]+|[A-Za-z]:\\[^\n]+)$/);
  const token = String(data.confirmationToken || "");
  if (!match || !token || !data.hostId) return null;
  return { token, conversationId, hostId: String(data.hostId), path: match[2].trim(), created: match[1] === "新建文件", summary };
}

/** The proposals for one host, in a folder (its direct files) or for one file. */
export function proposalsFor(list: readonly FileProposal[], hostId: string, folder: string, file?: string) {
  const base = folder.replace(/[\\/]+$/, "");
  return list.filter((item) => {
    if (item.hostId !== hostId) return false;
    if (file) return item.path === file;
    const at = Math.max(item.path.lastIndexOf("/"), item.path.lastIndexOf("\\"));
    return item.path.slice(0, Math.max(at, 0)) === base || (at === 0 && base === "");
  });
}

/** The diff part of a card's summary: the lines after the first blank one. */
export function proposalDiff(summary: string) {
  const at = summary.indexOf("\n\n");
  return at < 0 ? "" : summary.slice(at + 2);
}

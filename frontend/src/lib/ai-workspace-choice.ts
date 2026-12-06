// The working folder of each AI conversation (DA1): a folder on this
// computer, opened as a workspace through the Windows client. The choice is
// kept per conversation in this browser profile; a new conversation keeps it
// under "" until it gets its id.
import { useSyncExternalStore } from "react";
import { isDesktop } from "@/lib/desktop";

export type WorkspaceChoice = { id: string; root: string };
export type AIFolder = { id: string; path: string };
/** native: the client reads and writes files itself (r519), so Git Bash is only for git and sh. */
export type AIFolders = { deviceId: string; folders: AIFolder[]; bash: boolean; native: boolean };

const storageKey = "sp.ai.workspaceChoice";
const listeners = new Set<() => void>();
let cache: Record<string, WorkspaceChoice> | null = null;
let device = "";

function read(): Record<string, WorkspaceChoice> {
  if (cache) return cache;
  try {
    const value = JSON.parse(localStorage.getItem(storageKey) || "{}") as Record<string, WorkspaceChoice>;
    cache = value && typeof value === "object" ? value : {};
  } catch {
    cache = {};
  }
  return cache;
}

function write(next: Record<string, WorkspaceChoice>) {
  // At most 200 conversations remember a folder.
  const keys = Object.keys(next);
  if (keys.length > 200) for (const key of keys.slice(0, keys.length - 200)) delete next[key];
  cache = next;
  try {
    localStorage.setItem(storageKey, JSON.stringify(next));
  } catch {
    /* storage is full or off: the choice lasts for this page */
  }
  for (const listener of listeners) listener();
}

export function workspaceChoice(conversationId: string): WorkspaceChoice | null {
  return read()[conversationId] || null;
}

export function setWorkspaceChoice(conversationId: string, choice: WorkspaceChoice | null) {
  const next = { ...read() };
  if (choice) next[conversationId] = choice;
  else delete next[conversationId];
  write(next);
}

let picking: Promise<unknown> | null = null;

/** Marks a folder being opened, so a message sent meanwhile waits for it
 * (found in acceptance, r422: sent while the folder was still opening, the
 * turn ran without it and the tools fell back to a host workspace). */
export function trackWorkspacePick<T>(work: Promise<T>): Promise<T> {
  picking = work;
  const clear = () => { if (picking === work) picking = null; };
  work.then(clear, clear);
  return work;
}

/** Waits for a folder still being opened; never fails. */
export async function workspacePickSettled() {
  const current = picking;
  if (current) await current.catch(() => undefined);
}

/** A new conversation got its id: its folder goes with it. */
export function adoptWorkspaceChoice(conversationId: string) {
  const pending = read()[""];
  if (!pending || !conversationId) return;
  const next = { ...read(), [conversationId]: pending };
  delete next[""];
  write(next);
}

export function useWorkspaceChoice(conversationId: string) {
  return useSyncExternalStore(
    (listener) => {
      listeners.add(listener);
      return () => listeners.delete(listener);
    },
    () => read()[conversationId] || null,
    () => null,
  );
}

/** This computer's ID on the assistant's channel, once known. */
export function clientDevice() {
  return device;
}

/** The folders the assistant may work in on this computer (client only). */
export async function loadAIFolders(): Promise<AIFolders | null> {
  if (!isDesktop()) return null;
  try {
    const response = await fetch("/__local/ai-folders", { credentials: "same-origin" });
    if (!response.ok) return null;
    const value = (await response.json()) as Partial<AIFolders>;
    device = typeof value.deviceId === "string" ? value.deviceId : "";
    return { deviceId: device, folders: Array.isArray(value.folders) ? value.folders : [], bash: Boolean(value.bash), native: Boolean(value.native) };
  } catch {
    return null;
  }
}

/** The last part of a folder path, for a chip. */
export function folderName(path: string) {
  const parts = path.split(/[\\/]+/).filter(Boolean);
  return parts[parts.length - 1] || path;
}

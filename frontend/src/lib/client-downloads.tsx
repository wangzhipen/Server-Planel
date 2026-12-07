import { useSyncExternalStore } from "react";
import { Button } from "@/components/ui/button";
import { onNativeEvent } from "@/desktop/native";
import { useI18n } from "@/i18n";
import { desktopPost } from "@/lib/desktop";
import { formatBytes } from "@/lib/formatters";
import "@/i18n/pages/client-downloads";
import "@/i18n/pages/lib-client-downloads";

// Downloads the Windows client saves itself. They belong to the window, not a
// tab: closing the file page does not stop one, and opening it again shows it.

export type ClientDownload = {
  id: string;
  name: string;
  state: "queued" | "preparing" | "receiving" | "done" | "failed" | "cancelled";
  bytes: number;
  total: number;
  error?: string;
  dest?: string;
  copied?: boolean;
  copyError?: string;
  /** The host and path it came from, to try a failed one again. */
  host?: string;
  path?: string;
  /** The client never answered the request (its native side is stuck). */
  noAnswer?: boolean;
};

/** How long the client has to acknowledge a download request. */
export const SAVE_ACK_TIMEOUT = 10_000;
const awaiting = new Map<string, ReturnType<typeof setTimeout>>();

/**
 * A request the client does not acknowledge was silently lost (found in
 * acceptance, r390): after the timeout it shows as failed with a reason. Only
 * clients that acknowledge (capability saveAck) are timed; older ones say
 * nothing until the save dialog closes.
 */
export function expectSaveAck(id: string, name: string, host: string, path: string, acknowledges = Boolean(window.__SP_DESKTOP__?.capabilities?.saveAck)) {
  if (!acknowledges) return;
  awaiting.set(id, setTimeout(() => {
    awaiting.delete(id);
    publish([...items.filter((item) => item.id !== id), { id, name, state: "failed", bytes: 0, total: 0, host, path, noAnswer: true }]);
  }, SAVE_ACK_TIMEOUT));
}

/** The downloads as they are now (for tests and non-React callers). */
export const currentDownloads = () => items;

function acknowledged(id: string) {
  const timer = awaiting.get(id);
  if (timer) clearTimeout(timer);
  awaiting.delete(id);
}

let items: ClientDownload[] = [];
let listening = false;
const listeners = new Set<() => void>();
let sequence = 0;

function publish(next: ClientDownload[]) {
  items = next;
  listeners.forEach((listener) => listener());
}

export function applyDownloadEvent(current: ClientDownload[], event: Record<string, unknown>): ClientDownload[] {
  const id = String(event.id || "");
  if (event.state === "dismissed") return current.filter((item) => item.id !== id);
  const next: ClientDownload = {
    id,
    name: String(event.name || ""),
    state: event.state as ClientDownload["state"],
    bytes: Number(event.bytes) || 0,
    total: Number(event.total) || 0,
    error: event.error ? String(event.error) : undefined,
    dest: event.dest ? String(event.dest) : undefined,
    host: event.host ? String(event.host) : undefined,
    path: event.path ? String(event.path) : undefined,
  };
  return current.some((item) => item.id === id) ? current.map((item) => (item.id === id ? next : item)) : [...current, next];
}

function listen() {
  if (listening) return;
  listening = true;
  onNativeEvent((event) => {
    if (event.t === "saveAck") acknowledged(String(event.id || ""));
    if (event.t === "saveFile") {
      acknowledged(String(event.id || ""));
      publish(applyDownloadEvent(items, event));
    }
    if (event.t === "copySavedFile") publish(items.map(item => item.id === event.id ? { ...item, copied: event.success === true, copyError: event.success === true ? undefined : String(event.error || "") } : item));
  });
}

const nextId = () => {
  sequence += 1;
  return `${Date.now()}-${String(sequence).padStart(4, "0")}`;
};

/**
 * Asks where to save, and downloads there; or saves straight into a folder
 * shared with the local pane. Downloads past the client's limit wait their turn.
 */
export function saveWithClient(host: string, path: string, name: string, size?: number, into?: { root: string; dir: string }) {
  listen();
  const id = nextId();
  expectSaveAck(id, name, host, path);
  desktopPost({ t: "saveFile", id, host, path, name, size: size ?? 0, root: into?.root || "", dir: into?.dir || "" });
}

/** Tries a failed download again, to where it was going. */
export function retryDownload(item: ClientDownload) {
  if (!item.host || !item.path) return;
  publish(items.filter((other) => other.id !== item.id));
  const id = nextId();
  expectSaveAck(id, item.name, item.host, item.path);
  desktopPost({ t: "saveFile", id, host: item.host, path: item.path, name: item.name, size: item.total > 0 ? item.total : 0, retry: item.id });
}

export function useClientDownloads() {
  return useSyncExternalStore(
    (listener) => {
      listen();
      listeners.add(listener);
      return () => listeners.delete(listener);
    },
    () => items,
  );
}

/** Share of the known bytes received; "…" until a size is known. */
export function downloadPercent(downloads: ClientDownload[]) {
  const total = downloads.reduce((sum, item) => sum + Math.max(0, item.total), 0);
  if (total <= 0) return "…";
  return `${Math.floor((downloads.reduce((sum, item) => sum + item.bytes, 0) / total) * 100)}%`;
}

export function ClientDownloads() {
  const { t } = useI18n();
  const downloads = useClientDownloads();
  if (!downloads.length) return null;
  const stateText = (item: ClientDownload) => {
    switch (item.state) {
      case "queued": return t("libClientDownloads.queuedUntilOtherDownloads");
      case "preparing": return t("libClientDownloads.thePanelIsReading", { done: formatBytes(item.bytes), total: item.total > 0 ? ` / ${formatBytes(item.total)}` : "" });
      case "receiving": return t("libClientDownloads.savingToThisComputer", { done: formatBytes(item.bytes), total: item.total > 0 ? ` / ${formatBytes(item.total)}` : "" });
      case "done": return t("libClientDownloads.savedAndVerified", { dest: item.dest || "" });
      case "cancelled": return t("libClientDownloads.cancelled");
      default: return item.noAnswer ? t("clientDownloads.noAnswer") : item.error || t("libClientDownloads.downloadFailed");
    }
  };
  const running = (item: ClientDownload) => item.state === "queued" || item.state === "preparing" || item.state === "receiving";
  return (
    <section aria-label={t("libClientDownloads.downloads")} className="space-y-1 rounded-lg border p-2 text-sm">
      {downloads.map((item) => (
        <div key={item.id} className="flex min-w-0 items-center gap-2" role="status">
          <span className="min-w-0 flex-1 truncate" title={item.dest || item.name}>
            <span className="font-medium">{item.name}</span>
            <span className={item.state === "failed" ? "ml-2 text-destructive" : "ml-2 text-muted-foreground"}>{stateText(item)}</span>
          </span>
          {item.copyError && <span className="text-xs text-destructive">{item.copyError}</span>}
          {item.state === "done" && window.__SP_DESKTOP__?.capabilities?.clipboardFiles && <Button size="sm" variant="ghost" onClick={() => desktopPost({ t: "saveCopy", id: item.id })}>{item.copied ? t("libClientDownloads.copiedReadyToPaste") : t("libClientDownloads.copyFile")}</Button>}
          {item.state === "done" && <Button size="sm" variant="ghost" onClick={() => desktopPost({ t: "saveReveal", id: item.id })}>{t("libClientDownloads.showInFolder")}</Button>}
          {item.state === "failed" && item.host && item.path && <Button size="sm" variant="ghost" onClick={() => retryDownload(item)}>{t("libClientDownloads.retry")}</Button>}
          {running(item)
            ? <Button size="sm" variant="ghost" onClick={() => desktopPost({ t: "saveCancel", id: item.id })}>{t("libClientDownloads.cancel")}</Button>
            : <Button size="sm" variant="ghost" onClick={() => publish(items.filter((other) => other.id !== item.id))}>{t("libClientDownloads.close")}</Button>}
        </div>
      ))}
    </section>
  );
}

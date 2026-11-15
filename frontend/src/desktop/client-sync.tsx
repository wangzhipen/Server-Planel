import { useCallback, useEffect, useState } from "react";
import { v8Api } from "@/api/v8";
import { Button } from "@/components/ui/button";
import { useConfirm } from "@/components/confirm-dialog";
import { useI18n } from "@/i18n";
import "@/i18n/pages/client-sync";
import { applySnapshot, collectSnapshot, loadSyncState, parseSnapshot, saveSyncState, snapshotHash, SHORTCUT_FIELDS, type ShortcutField, type SyncState } from "@/lib/client-sync";
import { desktopPost } from "@/lib/desktop";
import { useNativeState } from "@/desktop/native";

// Settings sync in the client (plan C9): pulls the account's copy when the
// client starts, pushes this computer's changes every two minutes, and on a
// conflict (another computer saved first) takes the newer copy.

const PATH = "/api/v8/account/client-settings";
const PUSH_EVERY_MS = 2 * 60_000;

type Remote = { stored?: boolean; version?: number; data?: unknown; device?: string; updatedAt?: string };
type Shortcuts = Partial<Record<ShortcutField, string>>;
export type SyncOutcome = "pulled" | "pushed" | "same" | "failed" | "off";

function statusOf(error: unknown) {
  return Number((error as { status?: unknown })?.status) || 0;
}

function device() {
  return `Windows ${window.__SP_DESKTOP__?.version || ""}`.trim();
}

function remember(state: SyncState) {
  saveSyncState(window.localStorage, state);
  window.dispatchEvent(new Event("server-panel:client-sync"));
}

/** Applies the account's copy here; true when anything was written. */
function pullInto(remote: Remote, shortcuts: Shortcuts, state: SyncState): boolean {
  const snapshot = parseSnapshot(remote.data);
  const version = Number(remote.version) || 0;
  if (!remote.stored || !snapshot) {
    remember({ ...state, version, at: Date.now() });
    return false;
  }
  applySnapshot(window.localStorage, snapshot);
  for (const field of SHORTCUT_FIELDS) {
    const value = snapshot.shortcuts[field];
    if (value && value !== shortcuts[field]) desktopPost({ t: "set", key: field, value });
  }
  remember({ ...state, version, hash: snapshotHash(collectSnapshot(window.localStorage, { ...shortcuts, ...snapshot.shortcuts })), at: Date.now() });
  return true;
}

/** One round: take a newer copy from the account, otherwise save this computer's changes. */
export async function syncClientSettings(shortcuts: Shortcuts, force = false): Promise<SyncOutcome> {
  const state = loadSyncState(window.localStorage);
  if (!state.enabled) return "off";
  try {
    const remote = await v8Api.call<Remote>("GET", PATH);
    const version = Number(remote.version) || 0;
    if (remote.stored && version !== state.version) return pullInto(remote, shortcuts, state) ? "pulled" : "same";
    const snapshot = collectSnapshot(window.localStorage, shortcuts);
    const hash = snapshotHash(snapshot);
    if (!force && hash === state.hash && version === state.version) return "same";
    try {
      const saved = await v8Api.call<Remote>("PUT", PATH, { baseVersion: version, device: device(), data: snapshot });
      remember({ ...state, version: Number(saved.version) || version + 1, hash, at: Date.now() });
      return "pushed";
    } catch (error) {
      if (statusOf(error) !== 409) throw error;
      // Another computer saved in between: its copy wins.
      return pullInto(await v8Api.call<Remote>("GET", PATH), shortcuts, state) ? "pulled" : "same";
    }
  } catch {
    return "failed";
  }
}

/** Runs sync in the background while the client is open. */
export function useClientSync(shortcuts: Shortcuts) {
  const key = SHORTCUT_FIELDS.map((field) => shortcuts[field] || "").join("|");
  useEffect(() => {
    if (!loadSyncState(window.localStorage).enabled) return;
    let stopped = false;
    const round = async (first: boolean) => {
      const outcome = await syncClientSettings(shortcuts);
      // A copy from another computer changes the look and storage the page read at start.
      if (!stopped && first && outcome === "pulled") window.location.reload();
    };
    void round(true);
    const timer = window.setInterval(() => void round(false), PUSH_EVERY_MS);
    return () => {
      stopped = true;
      window.clearInterval(timer);
    };
    // eslint-disable-next-line react-hooks/exhaustive-deps
  }, [key]);
}

/** The row in client settings: switch sync on or off, sync now, or remove the account's copy. */
export function ClientSyncRow({ Row, Toggle }: { Row: (props: { label: string; hint?: string; children: React.ReactNode }) => React.ReactElement; Toggle: (props: { on: boolean; label: string; onChange: (on: boolean) => void }) => React.ReactElement }) {
  const { t } = useI18n();
  const { settings } = useNativeState();
  const [confirm, confirmDialog] = useConfirm();
  const [state, setState] = useState(() => loadSyncState(window.localStorage));
  const [note, setNote] = useState("");
  const [busy, setBusy] = useState(false);
  useEffect(() => {
    const refresh = () => setState(loadSyncState(window.localStorage));
    window.addEventListener("server-panel:client-sync", refresh);
    return () => window.removeEventListener("server-panel:client-sync", refresh);
  }, []);
  const run = useCallback(async (force: boolean) => {
    setBusy(true);
    const outcome = await syncClientSettings(settings, force);
    setBusy(false);
    setNote(outcome === "failed" ? t("clientSync.failed") : outcome === "pulled" ? t("clientSync.pulled") : "");
    if (outcome === "pulled") window.setTimeout(() => window.location.reload(), 1200);
  }, [settings, t]);
  const toggle = (on: boolean) => {
    remember({ ...loadSyncState(window.localStorage), enabled: on, hash: "", version: on ? 0 : state.version });
    setNote("");
    if (on) void run(false);
  };
  const remove = async () => {
    if (!(await confirm(t("clientSync.removeAsk"), { title: t("clientSync.remove"), confirmLabel: t("clientSync.remove"), destructive: true }))) return;
    setBusy(true);
    try {
      await v8Api.call("DELETE", PATH);
      remember({ enabled: false, version: 0, hash: "", at: 0 });
      setNote(t("clientSync.removed"));
    } catch {
      setNote(t("clientSync.failed"));
    }
    setBusy(false);
  };
  const hint = note || (state.enabled ? (state.at ? t("clientSync.syncedAt", { time: new Date(state.at).toLocaleString() }) : t("clientSync.on")) : t("clientSync.hint"));
  return (
    <>
      <Row label={t("clientSync.label")} hint={hint}>
        <Toggle on={state.enabled} label={t("clientSync.label")} onChange={toggle} />
      </Row>
      {state.enabled && (
        <Row label={t("clientSync.manage")}>
          <div className="flex gap-2">
            <Button size="sm" variant="outline" disabled={busy} onClick={() => void run(true)}>{t("clientSync.now")}</Button>
            <Button size="sm" variant="outline" disabled={busy} onClick={() => void remove()}>{t("clientSync.remove")}</Button>
          </div>
        </Row>
      )}
      {confirmDialog}
    </>
  );
}

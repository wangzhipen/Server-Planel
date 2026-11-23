// The unified recycle bin (log-audit design LA7): every recovery point a
// host's deletes kept, with a preview, restore and purge. Administrators
// also see the panel's and clusters' points.
import { useEffect, useMemo, useState } from "react";
import { Loader2, RotateCcw, ShieldCheck, Trash2 } from "lucide-react";
import { v8Api } from "@/api/v8";
import { Badge } from "@/components/ui/badge";
import { Button } from "@/components/ui/button";
import { Dialog, DialogBody, DialogContent, DialogDescription, DialogFooter, DialogHeader, DialogTitle } from "@/components/ui/dialog";
import { Field } from "@/components/ui/field";
import { Input } from "@/components/ui/input";
import { Select } from "@/components/ui/select";
import { useToast } from "@/components/ui/toast";
import { errorMessage } from "@/errors";
import { useV8Query } from "@/hooks/use-v8-query";
import { useI18n } from "@/i18n";
import { formatBytes, formatTimestamp } from "@/lib/formatters";
import "@/i18n/pages/recycle-bin";

export type RecoveryPoint = {
  id: string;
  hostId?: string;
  clusterId?: string;
  kind: string;
  object: string;
  label: string;
  source: string;
  actor?: string;
  storage: string;
  size: number;
  encrypted: boolean;
  meta?: Record<string, string>;
  state: string;
  createdAt: string;
  expiresAt: string;
  restore?: { mode: string; target: string; by: string; at: string; trialId?: string; verified: boolean; detail?: string; reverted?: boolean };
};

type GuardSnapshot = { path: string; stamp: string; at: string; files: number; bytes: number };
type Usage = { used: number; limit: number; itemLimit: number; panelUsed: number; panelLimit: number };
type PreviewItem = { name: string; state: string; detail?: string; size?: number };
type Preview = { items?: PreviewItem[]; conflicts?: number; defaultMode?: string; sideTarget?: string; newName?: string; modes?: string[]; diff?: string; notes?: string[] };

export const RECOVERY_KINDS = ["file", "app_data", "guard", "website", "nginx", "database", "db_user", "container", "compose", "volume", "cron", "firewall", "system_user", "service_unit", "k8s", "panel"];
const MODES = ["auto", "side", "missing", "overwrite"];
const NOTES = ["nginx", "container_layer", "ports_dropped", "data_not_kept", "k8s_existing_kept", "account_sessions", "table", "guard_missing"];

function daysLeft(expiresAt: string) {
  return Math.max(0, Math.ceil((Date.parse(expiresAt) - Date.now()) / 86_400_000));
}

export function RecycleBinDialog({ hostId, open, onOpenChange, onRestored }: { hostId: string; open: boolean; onOpenChange: (open: boolean) => void; onRestored?: (point: RecoveryPoint) => void }) {
  const { t } = useI18n();
  const session = useV8Query(() => v8Api.getCurrentSession(), [], { dedupKey: "current-session" });
  const admin = session.data?.user?.role === "admin";
  const [scope, setScope] = useState<"host" | "panel">("host");
  const [kind, setKind] = useState("");
  const [points, setPoints] = useState<RecoveryPoint[] | null>(null);
  const [usage, setUsage] = useState<Usage | null>(null);
  const [error, setError] = useState("");
  const [restoring, setRestoring] = useState<RecoveryPoint | null>(null);
  const [purging, setPurging] = useState<RecoveryPoint | null>(null);
  const [working, setWorking] = useState(false);

  const listHost = scope === "host" ? hostId : "";
  const [snapshots, setSnapshots] = useState<GuardSnapshot[]>([]);
  const [taking, setTaking] = useState("");
  useEffect(() => {
    setSnapshots([]);
    if (!open || !listHost || (kind && kind !== "guard")) return;
    let live = true;
    v8Api.call<{ settings: { snapshots?: GuardSnapshot[] } }>("GET", `/api/v8/hosts/${encodeURIComponent(listHost)}/guard`).then((response) => { if (live) setSnapshots(response.settings?.snapshots || []); }, () => undefined);
    return () => { live = false; };
  }, [open, listHost, kind]);
  async function takeOut(snapshot: GuardSnapshot) {
    setTaking(snapshot.path + snapshot.stamp);
    setError("");
    try {
      const response = await v8Api.call<{ point: RecoveryPoint }>("POST", `/api/v8/hosts/${encodeURIComponent(listHost)}/guard/keep`, { path: snapshot.path, stamp: snapshot.stamp });
      setRestoring(response.point);
      void load();
    } catch (value) {
      setError(errorMessage(value, t));
    } finally {
      setTaking("");
    }
  }
  async function load(signal?: AbortSignal) {
    setError("");
    try {
      const query = new URLSearchParams();
      if (listHost) query.set("hostId", listHost);
      if (kind) query.set("kind", kind);
      const response = await v8Api.call<{ points: RecoveryPoint[]; usage: Usage }>("GET", `/api/v8/recovery-points${query.size ? "?" + query.toString() : ""}`, undefined, signal ? { signal } : undefined);
      if (signal?.aborted) return;
      setPoints(response.points || []);
      setUsage(response.usage || null);
    } catch (value) {
      if (signal?.aborted) return;
      setPoints([]);
      setError(errorMessage(value, t));
    }
  }
  useEffect(() => {
    if (!open || !(hostId || scope === "panel")) return;
    const controller = new AbortController();
    setPoints(null);
    void load(controller.signal);
    return () => controller.abort();
  }, [open, hostId, scope, kind]);

  async function purge(point: RecoveryPoint) {
    setWorking(true);
    setError("");
    try {
      await v8Api.call("DELETE", `/api/v8/recovery-points/${encodeURIComponent(point.id)}`);
      setPurging(null);
      await load();
    } catch (value) {
      setError(errorMessage(value, t));
    } finally {
      setWorking(false);
    }
  }

  const kindLabel = (value: string) => (RECOVERY_KINDS.includes(value) ? t(`recycleBin.kind_${value}`) : value);
  return (
    <>
      <Dialog open={open} onOpenChange={onOpenChange}>
        <DialogContent className="max-w-3xl">
          <DialogHeader>
            <DialogTitle>{t("recycleBin.title")}</DialogTitle>
            <DialogDescription>{t("recycleBin.description")}</DialogDescription>
          </DialogHeader>
          <DialogBody className="space-y-3">
            <div className="flex flex-wrap items-center gap-2">
              {admin && (
                <Select aria-label={t("recycleBin.title")} className="w-auto" value={scope} onChange={(event) => setScope(event.target.value === "panel" ? "panel" : "host")}>
                  <option value="host">{t("recycleBin.scopeHost")}</option>
                  <option value="panel">{t("recycleBin.scopePanel")}</option>
                </Select>
              )}
              <Select aria-label={t("recycleBin.allKinds")} className="w-auto" value={kind} onChange={(event) => setKind(event.target.value)}>
                <option value="">{t("recycleBin.allKinds")}</option>
                {RECOVERY_KINDS.map((value) => <option key={value} value={value}>{kindLabel(value)}</option>)}
              </Select>
              {usage && (
                <span className="text-xs text-muted-foreground">
                  {scope === "host"
                    ? t("recycleBin.usage", { used: formatBytes(usage.used), limit: formatBytes(usage.limit), item: formatBytes(usage.itemLimit) })
                    : t("recycleBin.usagePanel", { used: formatBytes(usage.panelUsed), limit: formatBytes(usage.panelLimit) })}
                </span>
              )}
            </div>
            {error && <p role="alert" className="text-sm text-destructive">{error}</p>}
            {points === null ? (
              <div className="flex justify-center py-8"><Loader2 className="h-5 w-5 animate-spin" /></div>
            ) : points.length === 0 ? (
              <p className="py-6 text-center text-sm text-muted-foreground">{t("recycleBin.empty")}</p>
            ) : (
              <ul className="space-y-2">
                {points.map((point) => {
                  const left = daysLeft(point.expiresAt);
                  return (
                    <li key={point.id} className="flex flex-wrap items-center gap-2 rounded-lg border px-3 py-2 text-sm">
                      <div className="min-w-56 flex-1 space-y-1">
                        <div className="flex min-w-0 flex-wrap items-center gap-2">
                          <Badge variant="outline">{kindLabel(point.kind)}</Badge>
                          <span className="truncate font-mono" title={point.object}>{point.label || point.object}</span>
                          {point.encrypted && <ShieldCheck className="h-3.5 w-3.5 text-muted-foreground" aria-label={t("recycleBin.encrypted")} />}
                        </div>
                        <p className="text-xs text-muted-foreground">
                          {formatBytes(point.size)} · {formatTimestamp(point.createdAt)}
                          {point.actor ? " · " + t("recycleBin.deletedBy", { actor: point.source === "ai" ? `${point.actor} (${t("recycleBin.byAI")})` : point.actor }) : ""}
                          {" · "}{left > 0 ? t("recycleBin.expires", { n: left }) : t("recycleBin.expiresToday")}
                        </p>
                        {point.state === "restored" && point.restore && (
                          <p className="text-xs">
                            {t("recycleBin.restored", { target: point.restore.target })}
                            {" · "}<span className={point.restore.verified ? "text-success" : "text-warning"}>{t(point.restore.verified ? "recycleBin.restoredVerified" : "recycleBin.restoredUnverified")}</span>
                          </p>
                        )}
                      </div>
                      {point.state === "kept" && <Button size="sm" variant="outline" disabled={working} onClick={() => setRestoring(point)}><RotateCcw className="h-4 w-4" />{t("recycleBin.preview")}</Button>}
                      <Button size="sm" variant="ghost" disabled={working} onClick={() => setPurging(point)}><Trash2 className="h-4 w-4" />{t("recycleBin.purge")}</Button>
                    </li>
                  );
                })}
              </ul>
            )}
            {snapshots.length > 0 && (
              <section className="space-y-2 pt-2">
                <h3 className="text-sm font-medium">{t("recycleBin.guardSnapshots")}</h3>
                <p className="text-xs text-muted-foreground">{t("recycleBin.guardSnapshotsHint")}</p>
                <ul className="space-y-2">
                  {snapshots.slice(0, 12).map((snapshot) => (
                    <li key={snapshot.path + snapshot.stamp} className="flex flex-wrap items-center gap-2 rounded-lg border px-3 py-2 text-sm">
                      <div className="min-w-56 flex-1 space-y-1">
                        <div className="flex min-w-0 flex-wrap items-center gap-2">
                          <Badge variant="outline">{t("recycleBin.kind_guard")}</Badge>
                          <span className="truncate font-mono" title={snapshot.path}>{snapshot.path}</span>
                        </div>
                        <p className="text-xs text-muted-foreground">{formatTimestamp(snapshot.at)} · {formatBytes(snapshot.bytes)}</p>
                      </div>
                      <Button size="sm" variant="outline" loading={taking === snapshot.path + snapshot.stamp} disabled={Boolean(taking) || working} onClick={() => void takeOut(snapshot)}><RotateCcw className="h-4 w-4" />{t("recycleBin.preview")}</Button>
                    </li>
                  ))}
                </ul>
                {snapshots.length > 12 && <p className="text-xs text-muted-foreground">{t("recycleBin.guardMore", { n: snapshots.length - 12 })}</p>}
              </section>
            )}
          </DialogBody>
          <DialogFooter><Button variant="outline" onClick={() => onOpenChange(false)}>{t("recycleBin.close")}</Button></DialogFooter>
        </DialogContent>
      </Dialog>
      <RestoreDialog point={restoring} kindLabel={kindLabel} onClose={() => setRestoring(null)} onRestored={(point) => { setRestoring(null); onRestored?.(point); void load(); }} />
      <Dialog open={Boolean(purging)} onOpenChange={(value) => { if (!value && !working) setPurging(null); }}>
        <DialogContent>
          <DialogHeader>
            <DialogTitle>{t("recycleBin.purgeTitle")}</DialogTitle>
            <DialogDescription>{t("recycleBin.purgeDescription", { object: purging?.label || purging?.object || "" })}</DialogDescription>
          </DialogHeader>
          <DialogFooter>
            <Button variant="outline" disabled={working} onClick={() => setPurging(null)}>{t("recycleBin.cancel")}</Button>
            <Button variant="destructive" loading={working} onClick={() => purging && void purge(purging)}>{t("recycleBin.purge")}</Button>
          </DialogFooter>
        </DialogContent>
      </Dialog>
    </>
  );
}

export function RestoreDialog({ point, kindLabel, onClose, onRestored }: { point: RecoveryPoint | null; kindLabel: (kind: string) => string; onClose: () => void; onRestored: (point: RecoveryPoint) => void }) {
  const { t } = useI18n();
  const { toast } = useToast();
  const [preview, setPreview] = useState<Preview | null>(null);
  const [error, setError] = useState("");
  const [mode, setMode] = useState("auto");
  const [name, setName] = useState("");
  const [busy, setBusy] = useState(false);

  useEffect(() => {
    if (!point) return;
    let live = true;
    setPreview(null);
    setError("");
    setName("");
    v8Api.call<{ preview: Preview }>("GET", `/api/v8/recovery-points/${encodeURIComponent(point.id)}/preview`).then((response) => {
      if (!live) return;
      setPreview(response.preview || {});
      setMode(response.preview?.defaultMode || "auto");
      setName(response.preview?.newName || "");
    }, (value) => { if (live) { setPreview({}); setError(errorMessage(value, t)); } });
    return () => { live = false; };
  }, [point?.id]);

  const modes = useMemo(() => (preview?.modes?.length ? preview.modes : MODES).filter((value) => MODES.includes(value)), [preview]);
  const database = point?.kind === "database";

  async function restore() {
    if (!point) return;
    setBusy(true);
    setError("");
    try {
      const response = await v8Api.call<{ point: RecoveryPoint }>("POST", `/api/v8/recovery-points/${encodeURIComponent(point.id)}/restore`, { mode, name: database ? name.trim() : "" });
      toast(t("recycleBin.restoredToast", { target: response.point?.restore?.target || point.label || point.object }));
      onRestored(response.point || point);
    } catch (value) {
      setError(errorMessage(value, t));
    } finally {
      setBusy(false);
    }
  }

  const object = point ? point.label || point.object : "";
  return (
    <Dialog open={Boolean(point)} onOpenChange={(value) => { if (!value && !busy) onClose(); }}>
      <DialogContent className="max-w-2xl">
        <DialogHeader>
          <DialogTitle>{t("recycleBin.restoreTitle", { object })}</DialogTitle>
          <DialogDescription>{point ? kindLabel(point.kind) + " · " + formatBytes(point.size) + " · " + formatTimestamp(point.createdAt) : ""}</DialogDescription>
        </DialogHeader>
        <DialogBody className="space-y-3">
          {error && <p role="alert" className="text-sm text-destructive">{error}</p>}
          {preview === null ? (
            <p className="flex items-center gap-2 py-4 text-sm text-muted-foreground"><Loader2 className="h-4 w-4 animate-spin" />{t("recycleBin.loadingPreview")}</p>
          ) : (
            <>
              {(preview.items || []).length > 0 && (
                <ul className="max-h-48 space-y-1 overflow-y-auto rounded-md border p-2 text-sm">
                  {(preview.items || []).map((item) => (
                    <li key={item.name} className="flex flex-wrap items-center gap-2">
                      <span className="min-w-0 flex-1 truncate font-mono" title={item.name}>{item.name}</span>
                      <Badge variant={item.state === "exists" ? "warning" : "outline"}>{t(`recycleBin.state_${item.state === "exists" || item.state === "same" ? item.state : "missing"}`)}</Badge>
                      {item.detail && <span className="text-xs text-muted-foreground">{item.detail}</span>}
                    </li>
                  ))}
                </ul>
              )}
              {(preview.conflicts || 0) > 0 && <p className="text-sm text-warning">{t("recycleBin.conflicts", { n: preview.conflicts || 0 })}</p>}
              {modes.length > 1 && (
                <Field label={t("recycleBin.mode")} hint={t(`recycleBin.modeHint_${mode}`, { target: preview.sideTarget || preview.newName || "" })}>
                  <Select value={mode} onChange={(event) => setMode(event.target.value)}>
                    {modes.map((value) => <option key={value} value={value}>{t(`recycleBin.mode_${value}`)}</option>)}
                  </Select>
                </Field>
              )}
              {database && mode !== "overwrite" && (
                <Field label={t("recycleBin.newName")} hint={t("recycleBin.newNameHint")}>
                  <Input className="font-mono" value={name} onChange={(event) => setName(event.target.value)} />
                </Field>
              )}
              {preview.diff && (
                <div className="space-y-1">
                  <p className="text-sm font-medium">{t("recycleBin.diff")}</p>
                  <pre className="max-h-64 overflow-auto rounded-md border bg-muted/40 p-2 text-xs">{preview.diff}</pre>
                </div>
              )}
              {(preview.notes || []).filter((note) => NOTES.includes(note)).map((note) => <p key={note} className="text-sm text-muted-foreground">{t(`recycleBin.note_${note}`)}</p>)}
              <p className="text-xs text-muted-foreground">{t("recycleBin.trialNote")}</p>
            </>
          )}
        </DialogBody>
        <DialogFooter>
          <Button variant="outline" disabled={busy} onClick={onClose}>{t("recycleBin.cancel")}</Button>
          <Button loading={busy} disabled={preview === null || Boolean(error && !preview?.items)} onClick={() => void restore()}><RotateCcw className="h-4 w-4" />{t("recycleBin.restore")}</Button>
        </DialogFooter>
      </DialogContent>
    </Dialog>
  );
}

// The database page's point-in-time recovery tab (log audit LA8b): off by
// default; turning it on previews the configuration change and puts it on
// trial, then a daily base backup and the binlog / WAL let a database be
// restored as it was at any second of the last 7 days, into a new database.
// The restore dialog is shared with the deletion card.
import "@/i18n/pages/db-pitr";
import { useEffect, useState, type FormEvent } from "react";
import { RefreshCw, RotateCcw } from "lucide-react";
import { v8Api } from "@/api/v8";
import { useV8Query } from "@/hooks/use-v8-query";
import { useI18n } from "@/i18n";
import { errorMessage } from "@/errors";
import { englishServerMessage } from "@/errors/server-message-lookup";
import { useConfirm } from "@/components/confirm-dialog";
import { Alert } from "@/components/ui/alert";
import { Badge } from "@/components/ui/badge";
import { Button } from "@/components/ui/button";
import { Card, CardContent, CardDescription, CardHeader, CardTitle } from "@/components/ui/card";
import { Dialog, DialogBody, DialogContent, DialogDescription, DialogFooter, DialogHeader, DialogTitle } from "@/components/ui/dialog";
import { Field } from "@/components/ui/field";
import { Input } from "@/components/ui/input";
import { Select } from "@/components/ui/select";
import { Switch } from "@/components/ui/switch";
import { useToast } from "@/components/ui/toast";
import { formatBytes, formatTimestamp } from "@/lib/formatters";

type Engine = "mysql" | "postgresql";

type Config = {
  engine: string;
  enabled: boolean;
  audit: boolean;
  flavor?: string;
  version?: string;
  restarted: boolean;
  trialId?: string;
  enabledAt?: string;
  lastBase?: string;
  lastScan?: string;
  earliest?: string;
  archiveBytes: number;
  error?: string;
  baseError?: string;
};
type Base = { stamp: string; at: string; bytes: number; databases?: Record<string, string> };
type Restore = { id: string; database: string; name: string; at: string; state: "running" | "done" | "failed"; message?: string; username: string; startedAt: string; finishedAt?: string };
type Settings = { config: Config; bases: Base[]; restores: Restore[] };
type Change = { name: string; from: string; to: string; restart: boolean };
type Preview = { engine: string; flavor: string; version: string; configPath: string; changes: Change[]; restart: boolean; dataBytes: number; freeBytes: number; needBytes: number; blockers?: string[]; warnings?: string[] };

const flavors: Record<string, string> = { mysql: "MySQL", mariadb: "MariaDB", postgresql: "PostgreSQL" };
const flavorName = (flavor = "") => flavors[flavor.toLowerCase()] || flavor;

const base = (hostId: string) => `/api/v8/hosts/${encodeURIComponent(hostId)}/database-pitr`;

/** A real time from the server (Go's zero time is "no time"). */
function when(value?: string) {
  return value && !value.startsWith("0001") ? value : "";
}

function pad(value: number) {
  return String(value).padStart(2, "0");
}

/** localInput formats a time for a datetime-local input, to the second. */
export function localInput(value: Date) {
  return `${value.getFullYear()}-${pad(value.getMonth() + 1)}-${pad(value.getDate())}T${pad(value.getHours())}:${pad(value.getMinutes())}:${pad(value.getSeconds())}`;
}

/** defaultName mirrors dbpitr.DefaultName: db_at_MMDD_HHMM (UTC). */
export function defaultName(database: string, at: Date) {
  const suffix = `_at_${pad(at.getUTCMonth() + 1)}${pad(at.getUTCDate())}_${pad(at.getUTCHours())}${pad(at.getUTCMinutes())}`;
  return database.replace(/[-$]/g, "_").slice(0, 63 - suffix.length) + suffix;
}

function useServerText() {
  const { language } = useI18n();
  return (text = "") => (language === "en-US" ? englishServerMessage(text) || text : text);
}

export function DatabasePITR({ hostId, hostName, engine, databases = [] }: { hostId: string; hostName: string; engine: Engine; databases?: string[] }) {
  const { t } = useI18n();
  const { toast } = useToast();
  const server = useServerText();
  const [confirm, confirmDialog] = useConfirm();
  const [previewing, setPreviewing] = useState(false);
  const [restoring, setRestoring] = useState(false);
  const [busy, setBusy] = useState("");
  const settings = useV8Query(
    (signal) => v8Api.call<{ success: boolean; settings: Settings }>("GET", `${base(hostId)}?engine=${engine}`, undefined, { signal }).then((response) => response.settings),
    [hostId, engine],
    { enabled: Boolean(hostId), passSignal: true },
  );
  const data = settings.data;
  const config = data?.config;
  const running = Boolean(data?.restores.some((item) => item.state === "running"));
  // Follow a running restore.
  useEffect(() => {
    if (!running) return;
    const timer = window.setInterval(() => {
      if (!document.hidden) settings.reload();
    }, 5000);
    return () => window.clearInterval(timer);
  }, [running]); // eslint-disable-line react-hooks/exhaustive-deps

  const takeBase = async () => {
    setBusy("base");
    try {
      await v8Api.call("POST", `${base(hostId)}/base`, { engine });
      toast(t("dbPitr.baseDone"));
    } catch (error) {
      toast(errorMessage(error, t));
    } finally {
      setBusy("");
      settings.reload();
    }
  };
  const disable = async () => {
    const ok = await confirm(t("dbPitr.disableConfirm", { host: hostName }), {
      requireText: hostName,
      confirmLabel: t("dbPitr.disable"),
      consequences: [t("dbPitr.disableConsequence1"), t("dbPitr.disableConsequence2")],
    });
    if (!ok) return;
    setBusy("disable");
    try {
      await v8Api.call("POST", `${base(hostId)}/disable`, { engine, confirm: hostName });
      toast(t("dbPitr.disabled"));
    } catch (error) {
      toast(errorMessage(error, t));
    } finally {
      setBusy("");
      settings.reload();
    }
  };

  const noConnection = (settings.error as { code?: string } | undefined)?.code === "NO_CONNECTION";
  const earliest = when(config?.earliest);
  return (
    <div className="space-y-4">
      <Card>
        <CardHeader className="flex flex-row items-start justify-between gap-3">
          <div><CardTitle>{t("dbPitr.title")}</CardTitle><CardDescription>{t("dbPitr.description")}</CardDescription></div>
          <div className="flex shrink-0 flex-wrap justify-end gap-2">
            <Button size="sm" variant="outline" onClick={settings.reload} loading={settings.loading}><RefreshCw className="h-3.5 w-3.5" />{t("dbPitr.refresh")}</Button>
            {config && !config.enabled && <Button size="sm" onClick={() => setPreviewing(true)}>{t("dbPitr.enable")}</Button>}
          </div>
        </CardHeader>
        <CardContent className="space-y-4">
          {noConnection ? <Alert tone="info">{t("dbPitr.noConnection")}</Alert> : settings.error ? <Alert tone="destructive">{errorMessage(settings.error, t)}</Alert> : null}
          {config && (
            <>
              <dl className="grid gap-3 text-sm sm:grid-cols-2 lg:grid-cols-3">
                <Item label={t("dbPitr.state")}><Badge variant={config.enabled ? "success" : "secondary"}>{config.enabled ? t("dbPitr.on") : t("dbPitr.off")}</Badge>{config.enabled && config.audit && <span className="ml-2 text-xs font-normal text-muted-foreground">{t("dbPitr.audit")}</span>}</Item>
                {config.enabled && <Item label={t("dbPitr.earliest")}>{earliest ? formatTimestamp(earliest) : t("dbPitr.none")}</Item>}
                {config.enabled && <Item label={t("dbPitr.lastBase")}>{when(config.lastBase) ? formatTimestamp(config.lastBase) : t("dbPitr.none")}</Item>}
                {config.enabled && <Item label={t("dbPitr.archive")}>{formatBytes(config.archiveBytes)}</Item>}
                {config.enabled && <Item label={t("dbPitr.lastScan")}>{when(config.lastScan) ? formatTimestamp(config.lastScan) : t("dbPitr.none")}</Item>}
                {config.version && <Item label={t("dbPitr.version")}>{[flavorName(config.flavor), config.version].filter(Boolean).join(" ")}</Item>}
              </dl>
              {config.baseError && <Alert tone="destructive">{t("dbPitr.baseError", { error: server(config.baseError) })}</Alert>}
              {config.error && <Alert tone="warning">{t("dbPitr.error", { error: server(config.error) })}</Alert>}
              {config.enabled && (
                <div className="flex flex-wrap gap-2">
                  <Button size="sm" onClick={() => setRestoring(true)} disabled={!earliest}><RotateCcw className="h-3.5 w-3.5" />{t("dbPitr.restoreTitle")}</Button>
                  <Button size="sm" variant="outline" onClick={() => void takeBase()} loading={busy === "base"} disabled={Boolean(busy)}>{t("dbPitr.baseNow")}</Button>
                  <Button size="sm" variant="destructive" onClick={() => void disable()} loading={busy === "disable"} disabled={Boolean(busy)}>{t("dbPitr.disable")}</Button>
                </div>
              )}
            </>
          )}
        </CardContent>
      </Card>
      {data && data.restores.length > 0 && (
        <Card>
          <CardHeader><CardTitle>{t("dbPitr.restores")}</CardTitle></CardHeader>
          <CardContent>
            <ul className="divide-y rounded-lg border text-sm">
              {data.restores.map((item) => (
                <li key={item.id} className="space-y-1 px-3 py-2">
                  <div className="flex flex-wrap items-center gap-2">
                    <Badge variant={item.state === "done" ? "success" : item.state === "failed" ? "danger" : "warning"}>{item.state === "done" ? t("dbPitr.restoreDone") : item.state === "failed" ? t("dbPitr.restoreFailed") : t("dbPitr.restoreRunning")}</Badge>
                    <span className="min-w-0 flex-1 break-words font-mono text-xs">{t("dbPitr.restoreLine", { database: item.database, name: item.name, at: formatTimestamp(item.at) })}</span>
                    <span className="text-xs tabular-nums text-muted-foreground">{item.username} · {formatTimestamp(item.startedAt)}</span>
                  </div>
                  {item.message && <p className={`break-words text-xs ${item.state === "failed" ? "text-destructive" : "text-muted-foreground"}`}>{server(item.message)}</p>}
                </li>
              ))}
            </ul>
          </CardContent>
        </Card>
      )}
      {config?.enabled && data && (
        <Card>
          <CardHeader><CardTitle>{t("dbPitr.bases")}</CardTitle></CardHeader>
          <CardContent>
            {data.bases.length === 0 ? <p className="text-sm text-muted-foreground">{t("dbPitr.noBases")}</p> : (
              <ul className="divide-y rounded-lg border text-sm">
                {data.bases.map((item) => <li key={item.stamp} className="px-3 py-2 tabular-nums">{t("dbPitr.baseLine", { at: formatTimestamp(item.at), size: formatBytes(item.bytes) })}</li>)}
              </ul>
            )}
          </CardContent>
        </Card>
      )}
      {previewing && <EnableDialog hostId={hostId} engine={engine} onClose={() => setPreviewing(false)} onEnabled={() => { setPreviewing(false); settings.reload(); }} />}
      {restoring && <PITRRestoreDialog hostId={hostId} engine={engine} databases={databases} earliest={earliest} onClose={() => setRestoring(false)} onStarted={() => { setRestoring(false); settings.reload(); }} />}
      {confirmDialog}
    </div>
  );
}

function Item({ label, children }: { label: string; children: React.ReactNode }) {
  return (
    <div className="min-w-0 rounded-lg border p-3">
      <dt className="text-xs text-muted-foreground">{label}</dt>
      <dd className="mt-1 truncate font-medium">{children}</dd>
    </div>
  );
}

function EnableDialog({ hostId, engine, onClose, onEnabled }: { hostId: string; engine: Engine; onClose: () => void; onEnabled: () => void }) {
  const { t } = useI18n();
  const { toast } = useToast();
  const server = useServerText();
  const [audit, setAudit] = useState(true);
  const [busy, setBusy] = useState(false);
  const [error, setError] = useState("");
  const preview = useV8Query(
    () => v8Api.call<{ preview: Preview }>("POST", `${base(hostId)}/preview`, { engine, audit }).then((response) => response.preview),
    [hostId, engine, audit],
  );
  const plan = preview.data;
  const blocked = Boolean(plan?.blockers?.length);

  const submit = async (event: FormEvent) => {
    event.preventDefault();
    setBusy(true);
    setError("");
    try {
      await v8Api.call("POST", `${base(hostId)}/enable`, { engine, audit });
      toast(t("dbPitr.enabled"));
      onEnabled();
    } catch (failure) {
      setError(errorMessage(failure, t));
    } finally {
      setBusy(false);
    }
  };

  return (
    <Dialog open onOpenChange={(open) => { if (!open && !busy) onClose(); }}>
      <DialogContent className="max-w-xl">
        <form onSubmit={submit} className="flex min-h-0 flex-col gap-4">
          <DialogHeader>
            <DialogTitle>{t("dbPitr.previewTitle")}</DialogTitle>
            <DialogDescription>{t("dbPitr.description")}</DialogDescription>
          </DialogHeader>
          <DialogBody className="space-y-4">
            <label className="flex items-start justify-between gap-4 rounded-lg border p-3">
              <span className="min-w-0">
                <span className="block text-sm font-medium">{t("dbPitr.previewAudit")}</span>
                <span className="mt-0.5 block text-xs text-muted-foreground">{t("dbPitr.auditHint")}</span>
              </span>
              <Switch checked={audit} onCheckedChange={setAudit} disabled={busy} aria-label={t("dbPitr.previewAudit")} />
            </label>
            {preview.error ? <Alert tone="destructive">{errorMessage(preview.error, t)}</Alert>
              : !plan || preview.loading ? <p className="text-sm text-muted-foreground">{t("dbPitr.previewLoading")}</p>
              : (
                <>
                  {blocked ? (
                    <Alert tone="destructive" title={t("dbPitr.previewBlocked")}>
                      <ul className="list-disc space-y-0.5 pl-4">{plan.blockers?.map((line) => <li key={line}>{server(line)}</li>)}</ul>
                    </Alert>
                  ) : plan.changes.length === 0 ? <p className="text-sm">{t("dbPitr.previewNone")}</p> : (
                    <div className="space-y-2">
                      <p className="text-sm">{t("dbPitr.previewIntro", { flavor: flavorName(plan.flavor), version: plan.version, path: plan.configPath })}</p>
                      <ul className="divide-y rounded-lg border font-mono text-xs">
                        {plan.changes.map((change) => (
                          <li key={change.name} className="flex flex-wrap items-center gap-2 px-3 py-2">
                            <span className="min-w-0 flex-1 break-all">{change.name}: <span className="text-muted-foreground line-through">{change.from || "—"}</span> → {change.to}</span>
                            <Badge variant={change.restart ? "warning" : "outline"}>{change.restart ? t("dbPitr.previewRestart") : t("dbPitr.previewLive")}</Badge>
                          </li>
                        ))}
                      </ul>
                    </div>
                  )}
                  {!blocked && (plan.warnings?.length ?? 0) > 0 && (
                    <Alert tone="warning">
                      <ul className="list-disc space-y-0.5 pl-4">{plan.warnings?.map((line) => <li key={line}>{server(line)}</li>)}</ul>
                    </Alert>
                  )}
                  {!blocked && <p className="text-xs text-muted-foreground">{t("dbPitr.previewSpace", { data: formatBytes(plan.dataBytes), free: formatBytes(plan.freeBytes), need: formatBytes(plan.needBytes) })}</p>}
                  {!blocked && <p className="text-xs text-muted-foreground">{t("dbPitr.previewTrial", { minutes: 10 })}</p>}
                </>
              )}
            {error && <Alert tone="destructive">{error}</Alert>}
          </DialogBody>
          <DialogFooter>
            <Button type="button" variant="outline" onClick={onClose} disabled={busy}>{t("dbPitr.cancel")}</Button>
            <Button type="submit" loading={busy} disabled={!plan || preview.loading || blocked}>{t("dbPitr.confirmEnable")}</Button>
          </DialogFooter>
        </form>
      </DialogContent>
    </Dialog>
  );
}

/** PITRRestoreDialog restores a database as it was at a time into a new one. */
export function PITRRestoreDialog({ hostId, engine, database: initialDatabase = "", at: initialAt, databases = [], earliest = "", onClose, onStarted }: {
  hostId: string;
  engine: string;
  database?: string;
  at?: string;
  databases?: string[];
  earliest?: string;
  onClose: () => void;
  onStarted: (restore: Restore) => void;
}) {
  const { t } = useI18n();
  const { toast } = useToast();
  const [database, setDatabase] = useState(initialDatabase || databases[0] || "");
  const [at, setAt] = useState(() => localInput(initialAt ? new Date(initialAt) : new Date(Date.now() - 60_000)));
  const [name, setName] = useState("");
  const [busy, setBusy] = useState(false);
  const [error, setError] = useState("");
  const moment = new Date(at);
  const placeholder = database && !Number.isNaN(moment.getTime()) ? defaultName(database, moment) : "";

  const submit = async (event: FormEvent) => {
    event.preventDefault();
    if (Number.isNaN(moment.getTime())) return;
    setBusy(true);
    setError("");
    try {
      const response = await v8Api.call<{ restore: Restore }>("POST", `${base(hostId)}/restore`, { engine, database: database.trim(), at: moment.toISOString(), name: name.trim() || undefined });
      toast(t("dbPitr.restoreStarted", { name: response.restore.name }));
      onStarted(response.restore);
    } catch (failure) {
      setError(errorMessage(failure, t));
    } finally {
      setBusy(false);
    }
  };

  return (
    <Dialog open onOpenChange={(open) => { if (!open && !busy) onClose(); }}>
      <DialogContent className="max-w-lg">
        <form onSubmit={submit} className="flex min-h-0 flex-col gap-4">
          <DialogHeader>
            <DialogTitle>{t("dbPitr.restoreTitle")}</DialogTitle>
            <DialogDescription>{t("dbPitr.restoreIntro")}</DialogDescription>
          </DialogHeader>
          <DialogBody className="space-y-4">
            <Field label={t("dbPitr.restoreDatabase")} required>
              {databases.length > 0 && !initialDatabase ? (
                <Select value={database} onChange={(event) => setDatabase(event.target.value)} required>
                  {databases.map((item) => <option key={item} value={item}>{item}</option>)}
                </Select>
              ) : <Input value={database} onChange={(event) => setDatabase(event.target.value)} readOnly={Boolean(initialDatabase)} required />}
            </Field>
            <Field label={t("dbPitr.restoreAt")} hint={earliest ? t("dbPitr.restoreRange", { from: formatTimestamp(earliest) }) : undefined} required>
              <Input type="datetime-local" step={1} value={at} onChange={(event) => setAt(event.target.value)} required />
            </Field>
            <Field label={t("dbPitr.restoreName")} hint={t("dbPitr.restoreNameHint")}>
              <Input value={name} placeholder={placeholder} pattern="[A-Za-z0-9_]{1,63}" onChange={(event) => setName(event.target.value)} />
            </Field>
            {error && <Alert tone="destructive">{error}</Alert>}
          </DialogBody>
          <DialogFooter>
            <Button type="button" variant="outline" onClick={onClose} disabled={busy}>{t("dbPitr.cancel")}</Button>
            <Button type="submit" loading={busy} disabled={!database.trim()}>{t("dbPitr.restoreStart")}</Button>
          </DialogFooter>
        </form>
      </DialogContent>
    </Dialog>
  );
}

// The database page's replication tab: this database's role, a replica's
// threads, lag and last error, the replicas connected to a primary, the
// lag watch, removing replication, and the wizard that makes this host a
// replica of another (internal/dbreplica).
import "@/i18n/pages/dbreplica";
import { useEffect, useState, type FormEvent } from "react";
import { RefreshCw } from "lucide-react";
import { v8Api } from "@/api/v8";
import { useV8Query } from "@/hooks/use-v8-query";
import { useI18n } from "@/i18n";
import { errorMessage } from "@/errors";
import { requireSuccess } from "@/pages/database/parts";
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

type Engine = "mysql" | "postgresql";

export type ReplicaState = { sourceHost: string; sourcePort?: number; ioRunning: boolean; sqlRunning: boolean; lagSeconds?: number; lastError?: string };
export type ReplicationStatus = {
  engine: string;
  version: string;
  role: "primary" | "replica" | "standalone";
  serverId?: number;
  binlogOn?: boolean;
  readOnly?: boolean;
  replica?: ReplicaState;
  replicas: Array<{ address: string; state?: string; lagSeconds?: number }>;
  localOnly?: boolean;
};
type CopyState = { state: "none" | "running" | "done" | "failed"; reason?: string; log?: string };
type Host = { id: string; name: string; address: string; os: string };

const base = (hostId: string) => `/api/v8/hosts/${encodeURIComponent(hostId)}/database-replication`;

/** Whether a replica is healthy, as the watcher judges it (dbreplica.Status.Problem). */
export function replicaHealthy(replica: ReplicaState | undefined, maxLag: number) {
  if (!replica) return true;
  if (!replica.ioRunning || !replica.sqlRunning) return false;
  return replica.lagSeconds === undefined || replica.lagSeconds <= maxLag;
}

export function DatabaseReplication({ hostId, hostName, engine }: { hostId: string; hostName: string; engine: Engine }) {
  const { t } = useI18n();
  const { toast } = useToast();
  const [confirm, confirmDialog] = useConfirm();
  const [setupOpen, setSetupOpen] = useState(false);
  const status = useV8Query(
    (signal) => v8Api.call<{ success: boolean; replication: ReplicationStatus; watch?: { maxLagSeconds: number } }>("GET", `${base(hostId)}?engine=${engine}`, undefined, { signal }),
    [hostId, engine],
    { enabled: Boolean(hostId), passSignal: true },
  );
  const copy = useV8Query(
    (signal) => v8Api.call<{ copy: CopyState }>("GET", `${base(hostId)}/copy`, undefined, { signal }).then((response) => response.copy),
    [hostId],
    { enabled: Boolean(hostId), passSignal: true },
  );
  const copyRunning = copy.data?.state === "running";
  // Follow a running copy; reread the status once it ends.
  useEffect(() => {
    if (!copyRunning) return;
    const timer = window.setInterval(() => {
      if (!document.hidden) copy.reload();
    }, 3000);
    return () => window.clearInterval(timer);
  }, [copyRunning]); // eslint-disable-line react-hooks/exhaustive-deps
  useEffect(() => {
    if (copy.data?.state === "done") status.reload();
  }, [copy.data?.state]); // eslint-disable-line react-hooks/exhaustive-deps

  const replication = status.data?.replication;
  const watch = status.data?.watch;
  const [maxLag, setMaxLag] = useState("300");
  const [watchOn, setWatchOn] = useState(false);
  useEffect(() => {
    setWatchOn(Boolean(watch));
    setMaxLag(String(watch?.maxLagSeconds ?? 300));
  }, [watch?.maxLagSeconds, Boolean(watch)]); // eslint-disable-line react-hooks/exhaustive-deps
  const [savingWatch, setSavingWatch] = useState(false);

  const saveWatch = async (enabled: boolean) => {
    setSavingWatch(true);
    try {
      await v8Api.call("PUT", `${base(hostId)}/watch`, { engine, enabled, maxLagSeconds: Number(maxLag) || 300 });
      toast(t("dbreplica.watch.saved"));
      status.reload();
    } catch (error) {
      toast(errorMessage(error, t));
      setWatchOn(Boolean(watch));
    } finally {
      setSavingWatch(false);
    }
  };

  const stop = async () => {
    const ok = await confirm(t("dbreplica.stop.confirm", { host: hostName }), {
      requireText: hostName,
      confirmLabel: t("dbreplica.stop.button"),
      consequences: [engine === "postgresql" ? t("dbreplica.stop.postgresql") : t("dbreplica.stop.mysql"), t("dbreplica.stop.watch")],
    });
    if (!ok) return;
    try {
      await v8Api.call("POST", `${base(hostId)}/stop`, { engine, confirm: hostName });
      toast(t("dbreplica.stop.done"));
      status.reload();
    } catch (error) {
      toast(errorMessage(error, t));
    }
  };

  const noConnection = (status.error as { code?: string } | undefined)?.code === "NO_CONNECTION";
  return (
    <div className="space-y-4">
      <Card>
        <CardHeader className="flex flex-row items-start justify-between gap-3">
          <div><CardTitle>{t("dbreplica.title")}</CardTitle><CardDescription>{t("dbreplica.description")}</CardDescription></div>
          <div className="flex shrink-0 gap-2">
            <Button size="sm" variant="outline" onClick={() => { status.reload(); copy.reload(); }} loading={status.loading}><RefreshCw className="h-3.5 w-3.5" />{t("dbreplica.refresh")}</Button>
            {replication && replication.role !== "replica" && !copyRunning && <Button size="sm" onClick={() => setSetupOpen(true)}>{t("dbreplica.setup.button")}</Button>}
          </div>
        </CardHeader>
        <CardContent className="space-y-4">
          {noConnection ? <Alert tone="info">{t("dbreplica.noConnection")}</Alert> : status.error ? <Alert tone="destructive">{errorMessage(status.error, t)}</Alert> : null}
          {replication && (
            <>
              <dl className="grid gap-3 text-sm sm:grid-cols-2 lg:grid-cols-4">
                <Item label={t("dbreplica.role")}><Badge variant={replication.role === "standalone" ? "secondary" : "default"}>{t(`dbreplica.roles.${replication.role}`)}</Badge></Item>
                <Item label={t("dbreplica.version")}>{replication.version || "—"}</Item>
                {engine === "mysql" && <Item label={t("dbreplica.serverId")}>{replication.serverId ?? "—"}</Item>}
                {engine === "mysql" && <Item label={t("dbreplica.binlog")}>{replication.binlogOn ? t("dbreplica.on") : t("dbreplica.off")}</Item>}
              </dl>
              {replication.localOnly && replication.role !== "replica" && <Alert tone="info">{t("dbreplica.localOnly")}</Alert>}
              {replication.replica && <ReplicaDetails replica={replication.replica} maxLag={Number(maxLag) || 300} />}
              {replication.role !== "replica" && replication.replicas.length > 0 && (
                <div className="space-y-2">
                  <p className="text-sm font-medium">{t("dbreplica.replicas")}</p>
                  <ul className="divide-y rounded-lg border text-sm">
                    {replication.replicas.map((item, index) => (
                      <li key={`${item.address}-${index}`} className="flex flex-wrap items-center justify-between gap-2 px-3 py-2">
                        <span className="font-mono text-xs">{item.address}</span>
                        <span className="text-muted-foreground">{[item.state, item.lagSeconds !== undefined ? t("dbreplica.lagValue", { seconds: Math.round(item.lagSeconds) }) : ""].filter(Boolean).join(" · ")}</span>
                      </li>
                    ))}
                  </ul>
                </div>
              )}
              {replication.role === "replica" && (
                <div className="space-y-3 rounded-lg border p-3">
                  <div className="flex items-start justify-between gap-3">
                    <div className="min-w-0"><p className="text-sm font-medium">{t("dbreplica.watch.title")}</p><p className="text-xs text-muted-foreground">{t("dbreplica.watch.hint")}</p></div>
                    <Switch checked={watchOn} disabled={savingWatch} aria-label={t("dbreplica.watch.title")} onCheckedChange={(value) => { setWatchOn(value); void saveWatch(value); }} />
                  </div>
                  {watchOn && (
                    <form className="flex flex-wrap items-end gap-2" onSubmit={(event: FormEvent) => { event.preventDefault(); void saveWatch(true); }}>
                      <Field label={t("dbreplica.watch.threshold")} className="w-40"><Input type="number" min={10} max={86400} value={maxLag} onChange={(event) => setMaxLag(event.target.value)} /></Field>
                      <Button type="submit" size="sm" variant="outline" loading={savingWatch}>{t("dbreplica.watch.save")}</Button>
                    </form>
                  )}
                  <Button size="sm" variant="destructive" onClick={stop}>{t("dbreplica.stop.button")}</Button>
                </div>
              )}
            </>
          )}
        </CardContent>
      </Card>
      {copy.data && copy.data.state !== "none" && <CopyCard state={copy.data} />}
      {setupOpen && replication && <SetupDialog hostId={hostId} hostName={hostName} engine={engine} localOnly={false} confirm={confirm} onClose={() => setSetupOpen(false)} onStarted={() => { setSetupOpen(false); copy.reload(); status.reload(); }} />}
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

function ReplicaDetails({ replica, maxLag }: { replica: ReplicaState; maxLag: number }) {
  const { t } = useI18n();
  const healthy = replicaHealthy(replica, maxLag);
  const thread = (running: boolean) => <Badge variant={running ? "success" : "danger"}>{running ? t("dbreplica.running") : t("dbreplica.stopped")}</Badge>;
  return (
    <div className="space-y-3">
      <dl className="grid gap-3 text-sm sm:grid-cols-2 lg:grid-cols-4">
        <Item label={t("dbreplica.source")}><span className="font-mono text-xs">{replica.sourceHost || "—"}{replica.sourcePort ? `:${replica.sourcePort}` : ""}</span></Item>
        <Item label={t("dbreplica.receiving")}>{thread(replica.ioRunning)}</Item>
        <Item label={t("dbreplica.applying")}>{thread(replica.sqlRunning)}</Item>
        <Item label={t("dbreplica.lag")}><span className={healthy ? "" : "text-destructive"}>{replica.lagSeconds !== undefined ? t("dbreplica.lagValue", { seconds: Math.round(replica.lagSeconds) }) : t("dbreplica.lagUnknown")}</span></Item>
      </dl>
      {replica.lastError && <Alert tone="destructive" title={t("dbreplica.lastError")}>{replica.lastError}</Alert>}
    </div>
  );
}

function CopyCard({ state }: { state: CopyState }) {
  const { t } = useI18n();
  const tone = state.state === "failed" ? "destructive" : state.state === "done" ? "success" : "info";
  const text = state.state === "running" ? t("dbreplica.copy.running") : state.state === "done" ? t("dbreplica.copy.done") : t("dbreplica.copy.failed", { reason: state.reason || "" });
  return (
    <Card>
      <CardHeader><CardTitle>{t("dbreplica.copy.title")}</CardTitle></CardHeader>
      <CardContent className="space-y-3">
        <Alert tone={tone}>{text}</Alert>
        {state.log && (
          <details open={state.state !== "done"}>
            <summary className="cursor-pointer text-sm text-muted-foreground">{t("dbreplica.copy.log")}</summary>
            <pre className="mt-2 max-h-72 overflow-auto rounded-lg bg-muted p-3 font-mono text-xs whitespace-pre-wrap">{state.log}</pre>
          </details>
        )}
      </CardContent>
    </Card>
  );
}

function SetupDialog({ hostId, hostName, engine, confirm, onClose, onStarted }: {
  hostId: string;
  hostName: string;
  engine: Engine;
  localOnly: boolean;
  confirm: ReturnType<typeof useConfirm>[0];
  onClose: () => void;
  onStarted: () => void;
}) {
  const { t } = useI18n();
  const { toast } = useToast();
  const hosts = useV8Query(
    (signal) => v8Api.listHosts({ signal }).then((response) => requireSuccess(response, t("core.operationFailed"))),
    [],
    { passSignal: true, dedupKey: "hosts-list" },
  );
  const all = ((hosts.data as { hosts?: Host[] } | undefined)?.hosts || []);
  const others = all.filter((host) => host.id !== hostId && !/windows/i.test(host.os));
  const self = all.find((host) => host.id === hostId);
  const [primaryId, setPrimaryId] = useState("");
  const primary = others.find((host) => host.id === primaryId);
  const [primaryAddress, setPrimaryAddress] = useState("");
  const [replicaAddress, setReplicaAddress] = useState("");
  const [listen, setListen] = useState(false);
  const [busy, setBusy] = useState(false);
  const [error, setError] = useState("");
  useEffect(() => { if (primary) setPrimaryAddress(primary.address); }, [primary?.id]); // eslint-disable-line react-hooks/exhaustive-deps
  useEffect(() => { if (self && !replicaAddress) setReplicaAddress(self.address); }, [self?.id]); // eslint-disable-line react-hooks/exhaustive-deps

  const submit = async (event: FormEvent) => {
    event.preventDefault();
    if (!primary) return;
    const ok = await confirm(t("dbreplica.setup.confirm", { host: hostName, primary: primary.name }), {
      requireText: hostName,
      confirmLabel: t("dbreplica.setup.submit"),
      consequences: [
        t("dbreplica.setup.consequences.restart"),
        t("dbreplica.setup.consequences.account"),
        engine === "postgresql" ? t("dbreplica.setup.consequences.postgresData") : t("dbreplica.setup.consequences.mysqlData"),
        t("dbreplica.setup.consequences.readOnly"),
      ],
    });
    if (!ok) return;
    setBusy(true);
    setError("");
    try {
      await v8Api.call("POST", "/api/v8/database-replication/setup", { engine, primaryHostId: primary.id, replicaHostId: hostId, primaryAddress: primaryAddress.trim(), replicaAddress: replicaAddress.trim(), listen, confirm: hostName });
      toast(t("dbreplica.setup.started"));
      onStarted();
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
            <DialogTitle>{t("dbreplica.setup.title", { host: hostName })}</DialogTitle>
            <DialogDescription>{t("dbreplica.setup.description")}</DialogDescription>
          </DialogHeader>
          <DialogBody className="space-y-4">
            <Field label={t("dbreplica.setup.primary")} hint={t("dbreplica.setup.primaryHint", { engine: engine === "postgresql" ? "PostgreSQL" : "MySQL" })} required>
              <Select value={primaryId} onChange={(event) => setPrimaryId(event.target.value)} required>
                <option value="">{t("dbreplica.setup.choose")}</option>
                {others.map((host) => <option key={host.id} value={host.id}>{host.name} ({host.address})</option>)}
              </Select>
            </Field>
            <Field label={t("dbreplica.setup.primaryAddress")} hint={t("dbreplica.setup.primaryAddressHint")} required>
              <Input value={primaryAddress} onChange={(event) => setPrimaryAddress(event.target.value)} required />
            </Field>
            <Field label={t("dbreplica.setup.replicaAddress")} hint={t("dbreplica.setup.replicaAddressHint")} required>
              <Input value={replicaAddress} onChange={(event) => setReplicaAddress(event.target.value)} required />
            </Field>
            <label className="flex items-start justify-between gap-4 rounded-lg border p-3">
              <span className="min-w-0">
                <span className="block text-sm font-medium">{t("dbreplica.setup.listen")}</span>
                <span className="mt-0.5 block text-xs text-muted-foreground">{t("dbreplica.setup.listenHint")}</span>
              </span>
              <Switch checked={listen} onCheckedChange={setListen} aria-label={t("dbreplica.setup.listen")} />
            </label>
            {error && <Alert tone="destructive">{error}</Alert>}
          </DialogBody>
          <DialogFooter>
            <Button type="button" variant="outline" onClick={onClose} disabled={busy}>{t("dbreplica.cancel")}</Button>
            <Button type="submit" loading={busy} disabled={!primary}>{t("dbreplica.setup.submit")}</Button>
          </DialogFooter>
        </form>
      </DialogContent>
    </Dialog>
  );
}

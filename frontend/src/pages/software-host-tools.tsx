import { LoadingState } from "@/components/ui/states";
import { ErrorNotice } from "@/components/error-notice";
import { DataTable } from "@/components/data-table";
import { useEffect, useMemo, useState } from "react";
import { ArrowDownToLine, History, Loader2, RefreshCw, RotateCcw, Save, ShieldAlert } from "lucide-react";
import { v8Api } from "@/api/v8";
import { useV8Query } from "@/hooks/use-v8-query";
import { useI18n } from "@/i18n";
import { errorMessage } from "@/errors";
import { formatTimestamp } from "@/lib/formatters";
import { useToast } from "@/components/ui/toast";
import { useConfirm } from "@/components/confirm-dialog";
import { Badge } from "@/components/ui/badge";
import { Button } from "@/components/ui/button";
import { Card, CardContent, CardDescription, CardHeader, CardTitle } from "@/components/ui/card";
import { cn } from "@/lib/utils";
import { Checkbox } from "@/components/ui/checkbox";
import { PlainButton } from "@/components/ui/plain-button";
import { Select } from "@/components/ui/select";
import { Textarea } from "@/components/ui/textarea";
import { AutoUpdateCard } from "@/pages/software-auto-update";
import { TrialOption, trialDefault, trialPayload, useTrialLine, type TrialRecord } from "@/components/trial/trial-option";
import "@/i18n/pages/software-host-tools";

type Update = { name: string; current: string; candidate: string; security: boolean };
type Updates = { manager: string; items: Update[]; rebootRequired: boolean; warning?: string };
type Change = { at: number; name: string; from: string; to: string };
type RuntimeOption = { path: string; version: string };
type Runtime = { name: string; current: string; version: string; manual: boolean; managed: boolean; options: RuntimeOption[] };
type ConfigFile = { id: string; title: string; restart: boolean; path: string; exists: boolean; checkable: boolean; content?: string; backups: string[] };
type SaveResult = { saved: boolean; checked: boolean; check: string; applied: boolean; apply?: string; backup: string };

const base = (hostId: string) => `/api/v8/hosts/${encodeURIComponent(hostId)}/software`;

/** The time a backup was taken, from its .sp-bak-YYYYMMDDhhmmss name. */
export function backupTime(path: string) {
  const match = /\.sp-bak-(\d{4})(\d{2})(\d{2})(\d{2})(\d{2})(\d{2})$/.exec(path);
  return match ? `${match[1]}-${match[2]}-${match[3]} ${match[4]}:${match[5]}:${match[6]}` : path;
}

/** Package updates with security ones first, upgrade and roll back. */
export function PackageUpdates({ hostId }: { hostId: string }) {
  const { t } = useI18n();
  const { toast } = useToast();
  const [confirm, confirmDialog] = useConfirm();
  const [updates, setUpdates] = useState<{ loading: boolean; data?: { updates: Updates }; error?: unknown }>({ loading: false });
  const history = useV8Query<{ items: Change[] }>((signal) => v8Api.call("GET", `${base(hostId)}/history`, undefined, { signal }), [hostId], { passSignal: true, dedupKey: `host-package-history-${hostId}`, timeoutMs: 30_000 });
  const [busy, setBusy] = useState("");
  const [output, setOutput] = useState("");
  const [checked, setChecked] = useState(false);
  useEffect(() => { setOutput(""); setChecked(false); setUpdates({ loading: false }); }, [hostId]);

  const items = updates.data?.updates.items || [];
  const securityCount = items.filter((item) => item.security).length;
  const securityWord = t("softwareHostTools.security");

  async function check() {
    setChecked(true);
    setUpdates((current) => ({ ...current, loading: true, error: undefined }));
    try {
      const data = await v8Api.call<{ updates: Updates }>("GET", `${base(hostId)}/updates`);
      setUpdates({ loading: false, data });
    } catch (error) {
      setUpdates({ loading: false, error });
    }
  }

  async function upgrade(packages: string[] | "all", done?: () => void) {
    const label = packages === "all" ? t("softwareHostTools.allPackages", { n: items.length }) : packages.length === 1 ? packages[0] : t("softwareHostTools.packages", { n: packages.length });
    if (!(await confirm(t("softwareHostTools.versionsBeforeAndAfter"), { title: t("softwareHostTools.upgrade", { label }), confirmLabel: t("softwareHostTools.upgrade2") }))) return;
    setBusy("upgrade");
    setOutput("");
    try {
      const response = await v8Api.call<{ output: string }>("POST", `${base(hostId)}/upgrade`, packages === "all" ? { all: true } : { packages });
      setOutput(response.output || "");
      toast(t("softwareHostTools.upgradeFinished"), label);
      done?.();
      void check();
      void history.reload();
    } catch (error) {
      setOutput(errorMessage(error, t));
      toast(t("softwareHostTools.upgradeFailed"), errorMessage(error, t));
      void history.reload();
    } finally {
      setBusy("");
    }
  }

  async function rollback(change: Change) {
    if (!(await confirm(t("softwareHostTools.installsTheOldVersion", { from: change.from, to: change.to }), { title: t("softwareHostTools.rollBackTo", { name: change.name, version: change.from }), confirmLabel: t("softwareHostTools.rollBack"), destructive: true }))) return;
    setBusy(`rollback:${change.name}`);
    setOutput("");
    try {
      const response = await v8Api.call<{ output: string }>("POST", `${base(hostId)}/rollback`, { name: change.name, version: change.from });
      setOutput(response.output || "");
      toast(t("softwareHostTools.rolledBack"), `${change.name} ${change.from}`);
      void history.reload();
    } catch (error) {
      setOutput(errorMessage(error, t));
      toast(t("softwareHostTools.rollbackFailed"), errorMessage(error, t));
    } finally {
      setBusy("");
    }
  }

  const changes = history.data?.items || [];
  // Only the newest change of a package can be undone with one click.
  const latest = useMemo(() => {
    const seen = new Set<string>();
    return new Set(changes.filter((change) => (seen.has(change.name) ? false : (seen.add(change.name), true))).map((change) => `${change.at}:${change.name}`));
  }, [changes]);

  return (
    <div className="space-y-4">
      {confirmDialog}
      <AutoUpdateCard hostId={hostId} onFinished={() => void history.reload()} />
      <Card>
        <CardHeader>
          <CardTitle className="flex flex-wrap items-center gap-2">
            {t("softwareHostTools.availableUpgrades")}
            {updates.data && <Badge variant="secondary">{updates.data.updates.manager}</Badge>}
            {securityCount > 0 && <Badge variant="danger">{t("softwareHostTools.security2", { n: securityCount })}</Badge>}
            {updates.data?.updates.rebootRequired && <Badge variant="warning"><ShieldAlert className="mr-1 h-3 w-3" />{t("softwareHostTools.rebootNeeded")}</Badge>}
          </CardTitle>
          <CardDescription>{t("softwareHostTools.theCheckRefreshesThe")}</CardDescription>
        </CardHeader>
        <CardContent className="space-y-3">
          <div className="flex flex-wrap items-center gap-2">
            <Button size="sm" variant="outline" disabled={updates.loading || Boolean(busy)} onClick={() => void check()}>{updates.loading ? <Loader2 className="h-4 w-4 animate-spin" /> : <RefreshCw className="h-4 w-4" />}{t("softwareHostTools.checkForUpdates")}</Button>
            {items.length > 0 && <>
              <Button size="sm" variant="outline" disabled={Boolean(busy)} onClick={() => void upgrade("all")}>{busy === "upgrade" ? <Loader2 className="h-4 w-4 animate-spin" /> : <ArrowDownToLine className="h-4 w-4" />}{t("softwareHostTools.upgradeAll")}</Button>
              {securityCount > 0 && <Button size="sm" variant="outline" disabled={Boolean(busy)} onClick={() => void upgrade(items.filter((item) => item.security && item.current !== "-").map((item) => item.name))}>{t("softwareHostTools.upgradeSecurityUpdates", { n: securityCount })}</Button>}
            </>}
          </div>
          {updates.data?.updates.warning && <p className="text-xs text-warning">{updates.data.updates.warning}</p>}
          {updates.error !== undefined && <p role="alert" className="text-sm text-destructive">{errorMessage(updates.error, t)}</p>}
          {checked && updates.data && items.length === 0 && <p className="text-sm text-muted-foreground">{t("softwareHostTools.everythingIsUpTo")}</p>}
          {!checked && !updates.data && <p className="text-sm text-muted-foreground">{t("softwareHostTools.chooseCheckForUpdates")}</p>}
          {items.length > 0 && (
            <DataTable
              id="package-updates"
              rows={items}
              rowKey={(item) => item.name}
              searchable
              searchPlaceholder={t("softwareHostTools.filterPackages")}
              filters={securityCount > 0 ? [{ key: "security", label: securityWord, options: [{ value: "yes", label: securityWord }], value: (item) => (item.security ? "yes" : "") }] : undefined}
              bulkActions={(selected, clear) => <Button size="sm" disabled={Boolean(busy)} onClick={() => void upgrade(selected.filter((item) => item.current !== "-").map((item) => item.name), clear)}>{busy === "upgrade" ? <Loader2 className="h-4 w-4 animate-spin" /> : <ArrowDownToLine className="h-4 w-4" />}{t("softwareHostTools.upgradeSelected", { n: selected.length })}</Button>}
              columns={[
                { key: "name", header: t("softwareHostTools.package"), required: true, value: (item) => item.name, cell: (item) => <span className="font-mono">{item.name}{item.security && <Badge variant="danger" className="ml-2">{securityWord}</Badge>}</span> },
                { key: "current", header: t("softwareHostTools.installed"), value: (item) => item.current, cell: (item) => <span className="font-mono text-muted-foreground">{item.current === "-" ? t("softwareHostTools.newDependency") : item.current}</span> },
                { key: "candidate", header: t("softwareHostTools.available"), value: (item) => item.candidate, cell: (item) => <span className="font-mono">{item.candidate}</span> },
                { key: "actions", header: "", align: "right", cell: (item) => <Button size="sm" variant="ghost" className="h-7 px-2 text-xs" disabled={Boolean(busy) || item.current === "-"} onClick={() => void upgrade([item.name])}>{t("softwareHostTools.upgrade2")}</Button> },
              ]}
            />
          )}
          {output && <pre className="max-h-64 overflow-auto whitespace-pre-wrap break-all rounded-md bg-muted p-2 text-xs">{output}</pre>}
        </CardContent>
      </Card>
      <Card>
        <CardHeader>
          <CardTitle className="flex items-center gap-2"><History className="h-4 w-4" />{t("softwareHostTools.versionHistory")}</CardTitle>
          <CardDescription>{t("softwareHostTools.packagesUpgradedOrRolled")}</CardDescription>
        </CardHeader>
        <CardContent>
          <DataTable
            id="package-history"
            rows={history.data ? changes : undefined}
            rowKey={(change) => `${change.at}:${change.name}`}
            loading={history.loading && !history.data}
            error={history.data ? undefined : history.error}
            onRetry={history.reload}
            emptyTitle={t("softwareHostTools.nothingRecordedYet")}
            searchable={changes.length > 8}
            searchPlaceholder={t("softwareHostTools.searchPackages")}
            initialSort={{ key: "at", direction: "desc" }}
            paged
            columns={[
              { key: "name", header: t("softwareHostTools.package"), required: true, value: (change) => change.name, cell: (change) => <span className="font-mono">{change.name}</span> },
              { key: "at", header: t("softwareHostTools.time"), value: (change) => change.at, cell: (change) => <span className="whitespace-nowrap">{formatTimestamp(new Date(change.at * 1000).toISOString())}</span> },
              { key: "change", header: t("softwareHostTools.change"), value: (change) => `${change.from} ${change.to}`, cell: (change) => <span className="font-mono">{change.from} → {change.to}</span> },
              { key: "actions", header: "", align: "right", cell: (change) => latest.has(`${change.at}:${change.name}`) ? <Button size="sm" variant="ghost" className="h-7 px-2 text-xs" disabled={Boolean(busy)} onClick={() => void rollback(change)}>{busy === `rollback:${change.name}` ? <Loader2 className="h-3.5 w-3.5 animate-spin" /> : <RotateCcw className="h-3.5 w-3.5" />}{t("softwareHostTools.backTo", { v: change.from })}</Button> : null },
            ]}
          />
        </CardContent>
      </Card>
    </div>
  );
}

/** Versions of PHP, Python, Java, Node and Go, and the default between them. */
export function RuntimeVersions({ hostId }: { hostId: string }) {
  const { t } = useI18n();
  const { toast } = useToast();
  const runtimes = useV8Query<{ items: Runtime[] }>((signal) => v8Api.call("GET", `${base(hostId)}/runtimes`, undefined, { signal }), [hostId], { passSignal: true, dedupKey: `host-versions-${hostId}`, timeoutMs: 60_000, retry: 0 });
  const [busy, setBusy] = useState("");
  const [items, setItems] = useState<Runtime[] | null>(null);
  useEffect(() => { setItems(null); }, [hostId]);
  const list = items || runtimes.data?.items || [];

  async function choose(name: string, path: string) {
    setBusy(name);
    try {
      const response = await v8Api.call<{ items: Runtime[] }>("POST", `${base(hostId)}/runtimes`, { name, path });
      setItems(response.items || []);
      toast(t("softwareHostTools.switched"), path ? `${name} → ${path}` : t("softwareHostTools.backToAutomatic", { name }));
    } catch (error) {
      toast(t("softwareHostTools.switchFailed"), errorMessage(error, t));
    } finally {
      setBusy("");
    }
  }

  return (
    <Card>
      <CardHeader>
        <CardTitle className="flex items-center gap-2">{t("softwareHostTools.runtimeVersions")}<Button size="sm" variant="ghost" className="h-7 px-2" aria-label={t("common.refresh")} onClick={() => { setItems(null); void runtimes.reload(); }}><RefreshCw className="h-3.5 w-3.5" /></Button></CardTitle>
        <CardDescription>{t("softwareHostTools.withSeveralVersionsInstalled")}</CardDescription>
      </CardHeader>
      <CardContent>
        {runtimes.loading && !runtimes.data ? <LoadingState className="py-6" /> : runtimes.error ? <ErrorNotice error={runtimes.error} onRetry={runtimes.reload} compact /> : list.length === 0 ? <p className="text-sm text-muted-foreground">{t("softwareHostTools.noPhpPythonJava")}</p> : (
          <div className="space-y-3">
            {list.map((runtime) => (
              <div key={runtime.name} className="rounded-lg border p-3">
                <div className="flex flex-wrap items-center gap-2">
                  <span className="font-mono text-sm font-medium">{runtime.name}</span>
                  <span className="text-xs text-muted-foreground">{runtime.version}</span>
                  {runtime.managed ? <Badge variant="secondary">{runtime.manual ? t("softwareHostTools.manual") : t("softwareHostTools.automatic")}</Badge> : <Badge variant="outline">{t("softwareHostTools.singleVersion")}</Badge>}
                  {busy === runtime.name && <Loader2 className="h-4 w-4 animate-spin" />}
                  {runtime.managed && runtime.manual && <Button size="sm" variant="ghost" className="ml-auto h-7 px-2 text-xs" disabled={Boolean(busy)} onClick={() => void choose(runtime.name, "")}>{t("softwareHostTools.backToAutomatic2")}</Button>}
                </div>
                {runtime.options.length > 0 && (
                  <ul className="mt-2 space-y-1">
                    {runtime.options.map((option) => {
                      const active = option.path === runtime.current;
                      return (
                        <li key={option.path} className={cn("flex flex-wrap items-center gap-2 rounded-md px-2 py-1 text-xs", active && "bg-primary/10")}>
                          <span className="font-mono">{option.path}</span>
                          <span className="text-muted-foreground">{option.version}</span>
                          {active ? <Badge variant="success" className="ml-auto">{t("softwareHostTools.default")}</Badge> : runtime.managed && <Button size="sm" variant="outline" className="ml-auto h-6 px-2 text-xs" disabled={Boolean(busy)} onClick={() => void choose(runtime.name, option.path)}>{t("softwareHostTools.makeDefault")}</Button>}
                        </li>
                      );
                    })}
                  </ul>
                )}
              </div>
            ))}
            <p className="text-xs text-muted-foreground">{t("softwareHostTools.toAddAnotherVersion")}</p>
          </div>
        )}
      </CardContent>
    </Card>
  );
}

/** Configuration files with a backup, a check and a reload. */
export function ConfigFiles({ hostId }: { hostId: string }) {
  const { t } = useI18n();
  const { toast } = useToast();
  const [confirm, confirmDialog] = useConfirm();
  const configs = useV8Query<{ items: ConfigFile[] }>((signal) => v8Api.call("GET", `${base(hostId)}/configs`, undefined, { signal }), [hostId], { passSignal: true, dedupKey: `host-configs-${hostId}`, timeoutMs: 30_000 });
  const [selected, setSelected] = useState("");
  const [file, setFile] = useState<ConfigFile | null>(null);
  const [draft, setDraft] = useState("");
  const [loading, setLoading] = useState(false);
  const [saving, setSaving] = useState(false);
  const [apply, setApply] = useState(true);
  const [trial, setTrial] = useState(trialDefault);
  const trialLine = useTrialLine();
  const [result, setResult] = useState<{ ok: boolean; text: string } | null>(null);
  useEffect(() => { setSelected(""); setFile(null); setResult(null); }, [hostId]);

  async function open(id: string, backup = "", keepResult = false) {
    setSelected(id);
    setLoading(true);
    if (!keepResult) setResult(null);
    try {
      const response = await v8Api.call<{ file: ConfigFile }>("GET", `${base(hostId)}/configs/${encodeURIComponent(id)}${backup ? `?backup=${encodeURIComponent(backup)}` : ""}`);
      if (backup) {
        setDraft(response.file.content || "");
        toast(t("softwareHostTools.backupLoaded"), t("softwareHostTools.saveToUseIt"));
      } else {
        setFile(response.file);
        setDraft(response.file.content || "");
        setApply(!response.file.restart);
      }
    } catch (error) {
      toast(t("softwareHostTools.readFailed"), errorMessage(error, t));
    } finally {
      setLoading(false);
    }
  }

  async function save() {
    if (!file) return;
    if (apply && file.restart && !(await confirm(t("softwareHostTools.theServiceIsBriefly"), { title: t("softwareHostTools.saveAndRestart", { name: file.title }), confirmLabel: t("softwareHostTools.saveAndRestart2"), destructive: true }))) return;
    setSaving(true);
    setResult(null);
    try {
      const response = await v8Api.call<{ result: SaveResult; trial?: TrialRecord | null }>("PUT", `${base(hostId)}/configs/${encodeURIComponent(file.id)}`, { content: draft, apply, trial: trialPayload(trial, apply) });
      const value = response.result;
      const lines = [
        value.checked ? t("softwareHostTools.checkPassed") : t("softwareHostTools.thisProgramHasNo"),
        value.check,
        apply ? (value.applied ? t("softwareHostTools.applied") : t("softwareHostTools.applyFailed") + (value.apply || "")) : t("softwareHostTools.savedReloadOrRestart"),
        t("softwareHostTools.backup", { path: value.backup }),
        trialLine(response.trial, trial.minutes),
      ].filter(Boolean);
      setResult({ ok: !apply || value.applied, text: lines.join("\n") });
      toast(t("softwareHostTools.saved"), file.path);
      // Reload the saved file but keep the save's outcome (and its trial line) on screen.
      void open(file.id, "", true);
    } catch (error) {
      setResult({ ok: false, text: errorMessage(error, t) });
    } finally {
      setSaving(false);
    }
  }

  const items = configs.data?.items || [];
  const changed = file !== null && draft !== (file.content || "");

  return (
    <Card>
      <CardHeader>
        <CardTitle>{t("softwareHostTools.configurationFiles")}</CardTitle>
        <CardDescription>{t("softwareHostTools.eachSaveBacksUp")}</CardDescription>
      </CardHeader>
      <CardContent className="space-y-3">
        {confirmDialog}
        {configs.loading && !configs.data ? <LoadingState className="py-6" /> : configs.error ? <ErrorNotice error={configs.error} onRetry={configs.reload} compact /> : (
          <div className="flex flex-wrap gap-2">
            {items.map((item) => (
              <PlainButton key={item.id} type="button" disabled={!item.exists} onClick={() => void open(item.id)} title={item.exists ? item.path : t("softwareHostTools.notFoundOnThis")} className={cn("rounded-lg border px-3 py-2 text-left text-sm disabled:opacity-40", selected === item.id && "border-primary bg-primary/10")}>
                <span className="block font-medium">{item.title}</span>
                <span className="block font-mono text-micro text-muted-foreground">{item.exists ? item.path : t("softwareHostTools.notInstalled")}</span>
              </PlainButton>
            ))}
          </div>
        )}
        {loading && <LoadingState className="py-6" />}
        {file && !loading && (
          <div className="space-y-2">
            <div className="flex flex-wrap items-center gap-2 text-xs">
              <span className="font-mono">{file.path}</span>
              {!file.checkable && <Badge variant="outline">{t("softwareHostTools.noChecker")}</Badge>}
              {file.backups.length > 0 && (
                <Select className="w-auto ml-auto h-8 rounded-md border bg-background px-2 text-xs" value="" onChange={(event) => { if (event.target.value) void open(file.id, event.target.value); }} aria-label={t("softwareHostTools.loadABackup")}>
                  <option value="">{t("softwareHostTools.loadABackup2")}</option>
                  {file.backups.map((backup) => <option key={backup} value={backup}>{backupTime(backup)}</option>)}
                </Select>
              )}
            </div>
            <Textarea value={draft} onChange={(event) => setDraft(event.target.value)} spellCheck={false} rows={22} aria-label={file.title} className="w-full resize-y rounded-lg border bg-muted/30 p-3 font-mono text-xs leading-relaxed outline-none focus:ring-2 focus:ring-ring" />
            <div className="flex flex-wrap items-center gap-3">
              <label className="flex items-center gap-2 text-sm"><Checkbox checked={apply} onChange={(event) => setApply(event.target.checked)} />{file.restart ? t("softwareHostTools.restartTheServiceAfter") : t("softwareHostTools.reloadAfterSaving")}</label>
              <TrialOption value={trial} onChange={setTrial} takesEffect={apply} />
              <div className="ml-auto flex gap-2">
                <Button size="sm" variant="ghost" disabled={!changed || saving} onClick={() => setDraft(file.content || "")}>{t("softwareHostTools.discardChanges")}</Button>
                <Button size="sm" disabled={!changed || saving} onClick={() => void save()}>{saving ? <Loader2 className="h-4 w-4 animate-spin" /> : <Save className="h-4 w-4" />}{t("softwareHostTools.checkAndSave")}</Button>
              </div>
            </div>
            {result && <pre role={result.ok ? "status" : "alert"} className={cn("max-h-64 overflow-auto whitespace-pre-wrap break-all rounded-md border p-2 text-xs", result.ok ? "border-success/40 bg-success/5" : "border-destructive/40 bg-destructive/5 text-destructive")}>{result.text}</pre>}
          </div>
        )}
      </CardContent>
    </Card>
  );
}

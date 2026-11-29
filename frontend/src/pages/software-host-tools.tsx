import { LoadingState } from "@/components/ui/states";
import { Table, TableBody, TableCell, TableHead, TableHeader, TableRow } from "@/components/ui/table";
import { ErrorNotice } from "@/components/error-notice";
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
import { Input } from "@/components/ui/input";
import { PlainButton } from "@/components/ui/plain-button";
import { Select } from "@/components/ui/select";
import { Textarea } from "@/components/ui/textarea";
import { AutoUpdateCard } from "@/pages/software-auto-update";
import { TrialOption, trialDefault, trialPayload, useTrialLine, type TrialRecord } from "@/components/trial/trial-option";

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
  const { t, tx } = useI18n();
  const { toast } = useToast();
  const [confirm, confirmDialog] = useConfirm();
  const [updates, setUpdates] = useState<{ loading: boolean; data?: { updates: Updates }; error?: unknown }>({ loading: false });
  const history = useV8Query<{ items: Change[] }>((signal) => v8Api.call("GET", `${base(hostId)}/history`, undefined, { signal }), [hostId], { passSignal: true, dedupKey: `host-package-history-${hostId}`, timeoutMs: 30_000 });
  const [chosen, setChosen] = useState<Set<string>>(new Set());
  const [filter, setFilter] = useState("");
  const [busy, setBusy] = useState("");
  const [output, setOutput] = useState("");
  const [checked, setChecked] = useState(false);
  useEffect(() => { setChosen(new Set()); setOutput(""); setChecked(false); setUpdates({ loading: false }); }, [hostId]);

  const items = updates.data?.updates.items || [];
  const shown = items.filter((item) => !filter.trim() || item.name.toLowerCase().includes(filter.trim().toLowerCase()));
  const securityCount = items.filter((item) => item.security).length;

  async function check() {
    setChecked(true);
    setChosen(new Set());
    setUpdates((current) => ({ ...current, loading: true, error: undefined }));
    try {
      const data = await v8Api.call<{ updates: Updates }>("GET", `${base(hostId)}/updates`);
      setUpdates({ loading: false, data });
    } catch (error) {
      setUpdates({ loading: false, error });
    }
  }

  async function upgrade(packages: string[] | "all") {
    const label = packages === "all" ? tx("全部 {n} 个软件包", "all {n} packages", { n: items.length }) : packages.length === 1 ? packages[0] : tx("{n} 个软件包", "{n} packages", { n: packages.length });
    if (!(await confirm(tx("升级前后的版本会记下来，之后可以回滚到旧版本（前提是仓库或本机缓存里还有旧版本）。升级时相关服务可能会重启。", "Versions before and after are recorded so you can roll back later (if the old version is still in the repositories or the local cache). Services may restart during the upgrade."), { title: tx("升级 {label}？", "Upgrade {label}?", { label }), confirmLabel: tx("升级", "Upgrade") }))) return;
    setBusy("upgrade");
    setOutput("");
    try {
      const response = await v8Api.call<{ output: string }>("POST", `${base(hostId)}/upgrade`, packages === "all" ? { all: true } : { packages });
      setOutput(response.output || "");
      toast(tx("升级完成", "Upgrade finished"), label);
      setChosen(new Set());
      void check();
      void history.reload();
    } catch (error) {
      setOutput(errorMessage(error, t));
      toast(tx("升级失败", "Upgrade failed"), errorMessage(error, t));
      void history.reload();
    } finally {
      setBusy("");
    }
  }

  async function rollback(change: Change) {
    if (!(await confirm(tx("会安装旧版本 {from}（当前 {to}）。旧版本不在仓库或本机缓存里时无法回滚。", "Installs the old version {from} (now {to}). It fails when the old version is no longer in the repositories or the cache.", { from: change.from, to: change.to }), { title: tx("把 {name} 回滚到 {version}？", "Roll {name} back to {version}?", { name: change.name, version: change.from }), confirmLabel: tx("回滚", "Roll back"), destructive: true }))) return;
    setBusy(`rollback:${change.name}`);
    setOutput("");
    try {
      const response = await v8Api.call<{ output: string }>("POST", `${base(hostId)}/rollback`, { name: change.name, version: change.from });
      setOutput(response.output || "");
      toast(tx("已回滚", "Rolled back"), `${change.name} ${change.from}`);
      void history.reload();
    } catch (error) {
      setOutput(errorMessage(error, t));
      toast(tx("回滚失败", "Rollback failed"), errorMessage(error, t));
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
            {tx("可升级的软件包", "Available upgrades")}
            {updates.data && <Badge variant="secondary">{updates.data.updates.manager}</Badge>}
            {securityCount > 0 && <Badge variant="danger">{tx("{n} 个安全更新", "{n} security", { n: securityCount })}</Badge>}
            {updates.data?.updates.rebootRequired && <Badge variant="warning"><ShieldAlert className="mr-1 h-3 w-3" />{tx("需要重启", "Reboot needed")}</Badge>}
          </CardTitle>
          <CardDescription>{tx("检查会先刷新软件源（apt-get update / dnf check-update），可能需要几十秒。", "The check refreshes the package lists first (apt-get update / dnf check-update), which can take a minute.")}</CardDescription>
        </CardHeader>
        <CardContent className="space-y-3">
          <div className="flex flex-wrap items-center gap-2">
            <Button size="sm" variant="outline" disabled={updates.loading || Boolean(busy)} onClick={() => void check()}>{updates.loading ? <Loader2 className="h-4 w-4 animate-spin" /> : <RefreshCw className="h-4 w-4" />}{tx("检查更新", "Check for updates")}</Button>
            {items.length > 0 && <>
              <Button size="sm" disabled={Boolean(busy) || chosen.size === 0} onClick={() => void upgrade([...chosen])}>{busy === "upgrade" ? <Loader2 className="h-4 w-4 animate-spin" /> : <ArrowDownToLine className="h-4 w-4" />}{tx("升级选中的 ({n})", "Upgrade selected ({n})", { n: chosen.size })}</Button>
              <Button size="sm" variant="outline" disabled={Boolean(busy)} onClick={() => void upgrade("all")}>{tx("全部升级", "Upgrade all")}</Button>
              {securityCount > 0 && <Button size="sm" variant="outline" disabled={Boolean(busy)} onClick={() => setChosen(new Set(items.filter((item) => item.security).map((item) => item.name)))}>{tx("选中安全更新", "Select security")}</Button>}
              <Input value={filter} onChange={(event) => setFilter(event.target.value)} placeholder={tx("筛选软件包", "Filter packages")} className="ml-auto h-8 w-44 rounded-md border bg-background px-2 text-xs" />
            </>}
          </div>
          {updates.data?.updates.warning && <p className="text-xs text-warning">{updates.data.updates.warning}</p>}
          {updates.error !== undefined && <p role="alert" className="text-sm text-destructive">{errorMessage(updates.error, t)}</p>}
          {checked && updates.data && items.length === 0 && <p className="text-sm text-muted-foreground">{tx("所有软件包都是最新的。", "Everything is up to date.")}</p>}
          {!checked && !updates.data && <p className="text-sm text-muted-foreground">{tx("点「检查更新」列出可以升级的软件包。", "Choose Check for updates to list what can be upgraded.")}</p>}
          {shown.length > 0 && (
            <div className="max-h-96 overflow-auto rounded-md border">
              <Table wrapper={{ className: "overflow-visible rounded-none border-0" }} dense>
                <TableHeader className="sticky top-0 bg-muted"><TableRow>
                  <TableHead className="w-8"><Checkbox aria-label={tx("全选", "Select all")} checked={shown.every((item) => chosen.has(item.name))} onChange={(event) => setChosen(event.target.checked ? new Set([...chosen, ...shown.map((item) => item.name)]) : new Set([...chosen].filter((name) => !shown.some((item) => item.name === name))))} /></TableHead>
                  <TableHead>{tx("软件包", "Package")}</TableHead><TableHead>{tx("当前版本", "Installed")}</TableHead><TableHead>{tx("新版本", "Available")}</TableHead><TableHead />
                </TableRow></TableHeader>
                <TableBody>
                  {shown.map((item) => (
                    <TableRow key={item.name}>
                      <TableCell><Checkbox aria-label={item.name} checked={chosen.has(item.name)} onChange={(event) => { const next = new Set(chosen); if (event.target.checked) next.add(item.name); else next.delete(item.name); setChosen(next); }} /></TableCell>
                      <TableCell className="font-mono">{item.name}{item.security && <Badge variant="danger" className="ml-2">{tx("安全", "security")}</Badge>}</TableCell>
                      <TableCell className="font-mono text-muted-foreground">{item.current === "-" ? tx("（新依赖）", "(new dependency)") : item.current}</TableCell>
                      <TableCell className="font-mono">{item.candidate}</TableCell>
                      <TableCell className="text-right"><Button size="sm" variant="ghost" className="h-7 px-2 text-xs" disabled={Boolean(busy) || item.current === "-"} onClick={() => void upgrade([item.name])}>{tx("升级", "Upgrade")}</Button></TableCell>
                    </TableRow>
                  ))}
                </TableBody>
              </Table>
            </div>
          )}
          {output && <pre className="max-h-64 overflow-auto whitespace-pre-wrap break-all rounded-md bg-muted p-2 text-xs">{output}</pre>}
        </CardContent>
      </Card>
      <Card>
        <CardHeader>
          <CardTitle className="flex items-center gap-2"><History className="h-4 w-4" />{tx("版本变更记录", "Version history")}</CardTitle>
          <CardDescription>{tx("通过面板升级或回滚的软件包，记录在主机的 /var/lib/server-panel/package-history.tsv。", "Packages upgraded or rolled back through the panel, kept on the host in /var/lib/server-panel/package-history.tsv.")}</CardDescription>
        </CardHeader>
        <CardContent>
          {history.loading && !history.data ? <LoadingState className="py-6" /> : history.error ? <ErrorNotice error={history.error} onRetry={history.reload} compact /> : changes.length === 0 ? <p className="text-sm text-muted-foreground">{tx("还没有记录。", "Nothing recorded yet.")}</p> : (
            <div className="max-h-80 overflow-auto rounded-md border">
              <Table wrapper={{ className: "overflow-visible rounded-none border-0" }} dense>
                <TableHeader className="sticky top-0 bg-muted"><TableRow><TableHead>{tx("时间", "Time")}</TableHead><TableHead>{tx("软件包", "Package")}</TableHead><TableHead>{tx("变更", "Change")}</TableHead><TableHead /></TableRow></TableHeader>
                <TableBody>
                  {changes.map((change) => (
                    <TableRow key={`${change.at}:${change.name}`}>
                      <TableCell className="whitespace-nowrap">{formatTimestamp(new Date(change.at * 1000).toISOString())}</TableCell>
                      <TableCell className="font-mono">{change.name}</TableCell>
                      <TableCell className="font-mono">{change.from} → {change.to}</TableCell>
                      <TableCell className="text-right">{latest.has(`${change.at}:${change.name}`) && <Button size="sm" variant="ghost" className="h-7 px-2 text-xs" disabled={Boolean(busy)} onClick={() => void rollback(change)}>{busy === `rollback:${change.name}` ? <Loader2 className="h-3.5 w-3.5 animate-spin" /> : <RotateCcw className="h-3.5 w-3.5" />}{tx("回滚到 {v}", "Back to {v}", { v: change.from })}</Button>}</TableCell>
                    </TableRow>
                  ))}
                </TableBody>
              </Table>
            </div>
          )}
        </CardContent>
      </Card>
    </div>
  );
}

/** Versions of PHP, Python, Java, Node and Go, and the default between them. */
export function RuntimeVersions({ hostId }: { hostId: string }) {
  const { t, tx } = useI18n();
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
      toast(tx("已切换", "Switched"), path ? `${name} → ${path}` : tx("{name} 恢复自动选择", "{name} back to automatic", { name }));
    } catch (error) {
      toast(tx("切换失败", "Switch failed"), errorMessage(error, t));
    } finally {
      setBusy("");
    }
  }

  return (
    <Card>
      <CardHeader>
        <CardTitle className="flex items-center gap-2">{tx("运行环境版本", "Runtime versions")}<Button size="sm" variant="ghost" className="h-7 px-2" aria-label={t("common.refresh")} onClick={() => { setItems(null); void runtimes.reload(); }}><RefreshCw className="h-3.5 w-3.5" /></Button></CardTitle>
        <CardDescription>{tx("一台主机装了多个版本时，选一个作为默认（命令行里的 php、python3、java…）。通过 alternatives 切换，网站和服务里写死了路径的不受影响。", "With several versions installed, pick the default (php, python3, java… on the command line). It switches through alternatives; sites and services with a fixed path are not affected.")}</CardDescription>
      </CardHeader>
      <CardContent>
        {runtimes.loading && !runtimes.data ? <LoadingState className="py-6" /> : runtimes.error ? <ErrorNotice error={runtimes.error} onRetry={runtimes.reload} compact /> : list.length === 0 ? <p className="text-sm text-muted-foreground">{tx("没有找到 PHP、Python、Java、Node 或 Go。", "No PHP, Python, Java, Node or Go found.")}</p> : (
          <div className="space-y-3">
            {list.map((runtime) => (
              <div key={runtime.name} className="rounded-lg border p-3">
                <div className="flex flex-wrap items-center gap-2">
                  <span className="font-mono text-sm font-medium">{runtime.name}</span>
                  <span className="text-xs text-muted-foreground">{runtime.version}</span>
                  {runtime.managed ? <Badge variant="secondary">{runtime.manual ? tx("手动选择", "manual") : tx("自动（最高优先级）", "automatic")}</Badge> : <Badge variant="outline">{tx("只有一个版本", "single version")}</Badge>}
                  {busy === runtime.name && <Loader2 className="h-4 w-4 animate-spin" />}
                  {runtime.managed && runtime.manual && <Button size="sm" variant="ghost" className="ml-auto h-7 px-2 text-xs" disabled={Boolean(busy)} onClick={() => void choose(runtime.name, "")}>{tx("恢复自动", "Back to automatic")}</Button>}
                </div>
                {runtime.options.length > 0 && (
                  <ul className="mt-2 space-y-1">
                    {runtime.options.map((option) => {
                      const active = option.path === runtime.current;
                      return (
                        <li key={option.path} className={cn("flex flex-wrap items-center gap-2 rounded-md px-2 py-1 text-xs", active && "bg-primary/10")}>
                          <span className="font-mono">{option.path}</span>
                          <span className="text-muted-foreground">{option.version}</span>
                          {active ? <Badge variant="success" className="ml-auto">{tx("当前默认", "default")}</Badge> : runtime.managed && <Button size="sm" variant="outline" className="ml-auto h-6 px-2 text-xs" disabled={Boolean(busy)} onClick={() => void choose(runtime.name, option.path)}>{tx("设为默认", "Make default")}</Button>}
                        </li>
                      );
                    })}
                  </ul>
                )}
              </div>
            ))}
            <p className="text-xs text-muted-foreground">{tx("要安装其他版本，到「软件市场」安装对应的软件包（例如 php8.2、openjdk-17）。", "To add another version, install its package from the software market (php8.2, openjdk-17, …).")}</p>
          </div>
        )}
      </CardContent>
    </Card>
  );
}

/** Configuration files with a backup, a check and a reload. */
export function ConfigFiles({ hostId }: { hostId: string }) {
  const { t, tx } = useI18n();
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
        toast(tx("已载入备份", "Backup loaded"), tx("保存后才会生效", "Save to use it"));
      } else {
        setFile(response.file);
        setDraft(response.file.content || "");
        setApply(!response.file.restart);
      }
    } catch (error) {
      toast(tx("读取失败", "Read failed"), errorMessage(error, t));
    } finally {
      setLoading(false);
    }
  }

  async function save() {
    if (!file) return;
    if (apply && file.restart && !(await confirm(tx("重启期间服务会短暂不可用。", "The service is briefly unavailable while it restarts."), { title: tx("保存并重启 {name}？", "Save and restart {name}?", { name: file.title }), confirmLabel: tx("保存并重启", "Save and restart"), destructive: true }))) return;
    setSaving(true);
    setResult(null);
    try {
      const response = await v8Api.call<{ result: SaveResult; trial?: TrialRecord | null }>("PUT", `${base(hostId)}/configs/${encodeURIComponent(file.id)}`, { content: draft, apply, trial: trialPayload(trial, apply) });
      const value = response.result;
      const lines = [
        value.checked ? tx("检查通过", "Check passed") : tx("这个程序没有配置检查命令，已直接保存", "This program has no config check; saved as is"),
        value.check,
        apply ? (value.applied ? tx("已生效", "Applied") : tx("应用失败：", "Apply failed: ") + (value.apply || "")) : tx("已保存，重启或重载服务后生效", "Saved; reload or restart the service to use it"),
        tx("备份：{path}", "Backup: {path}", { path: value.backup }),
        trialLine(response.trial, trial.minutes),
      ].filter(Boolean);
      setResult({ ok: !apply || value.applied, text: lines.join("\n") });
      toast(tx("已保存", "Saved"), file.path);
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
        <CardTitle>{tx("配置文件", "Configuration files")}</CardTitle>
        <CardDescription>{tx("保存前自动备份（保留最近 5 份），保存后用程序自己的检查命令验证（nginx -t、mysqld --validate-config…），不通过会自动恢复原文件。", "Each save backs up first (last 5 kept) and is checked with the program's own validator (nginx -t, mysqld --validate-config…); a failed check puts the original back.")}</CardDescription>
      </CardHeader>
      <CardContent className="space-y-3">
        {confirmDialog}
        {configs.loading && !configs.data ? <LoadingState className="py-6" /> : configs.error ? <ErrorNotice error={configs.error} onRetry={configs.reload} compact /> : (
          <div className="flex flex-wrap gap-2">
            {items.map((item) => (
              <PlainButton key={item.id} type="button" disabled={!item.exists} onClick={() => void open(item.id)} title={item.exists ? item.path : tx("没有找到这个文件", "Not found on this host")} className={cn("rounded-lg border px-3 py-2 text-left text-sm disabled:opacity-40", selected === item.id && "border-primary bg-primary/10")}>
                <span className="block font-medium">{item.title}</span>
                <span className="block font-mono text-micro text-muted-foreground">{item.exists ? item.path : tx("未安装", "not installed")}</span>
              </PlainButton>
            ))}
          </div>
        )}
        {loading && <LoadingState className="py-6" />}
        {file && !loading && (
          <div className="space-y-2">
            <div className="flex flex-wrap items-center gap-2 text-xs">
              <span className="font-mono">{file.path}</span>
              {!file.checkable && <Badge variant="outline">{tx("无检查命令", "no checker")}</Badge>}
              {file.backups.length > 0 && (
                <Select className="w-auto ml-auto h-8 rounded-md border bg-background px-2 text-xs" value="" onChange={(event) => { if (event.target.value) void open(file.id, event.target.value); }} aria-label={tx("载入备份", "Load a backup")}>
                  <option value="">{tx("载入备份…", "Load a backup…")}</option>
                  {file.backups.map((backup) => <option key={backup} value={backup}>{backupTime(backup)}</option>)}
                </Select>
              )}
            </div>
            <Textarea value={draft} onChange={(event) => setDraft(event.target.value)} spellCheck={false} rows={22} aria-label={file.title} className="w-full resize-y rounded-lg border bg-muted/30 p-3 font-mono text-xs leading-relaxed outline-none focus:ring-2 focus:ring-ring" />
            <div className="flex flex-wrap items-center gap-3">
              <label className="flex items-center gap-2 text-sm"><Checkbox checked={apply} onChange={(event) => setApply(event.target.checked)} />{file.restart ? tx("保存后重启服务", "Restart the service after saving") : tx("保存后重新加载", "Reload after saving")}</label>
              <TrialOption value={trial} onChange={setTrial} takesEffect={apply} />
              <div className="ml-auto flex gap-2">
                <Button size="sm" variant="ghost" disabled={!changed || saving} onClick={() => setDraft(file.content || "")}>{tx("撤销修改", "Discard changes")}</Button>
                <Button size="sm" disabled={!changed || saving} onClick={() => void save()}>{saving ? <Loader2 className="h-4 w-4 animate-spin" /> : <Save className="h-4 w-4" />}{tx("检查并保存", "Check and save")}</Button>
              </div>
            </div>
            {result && <pre role={result.ok ? "status" : "alert"} className={cn("max-h-64 overflow-auto whitespace-pre-wrap break-all rounded-md border p-2 text-xs", result.ok ? "border-success/40 bg-success/5" : "border-destructive/40 bg-destructive/5 text-destructive")}>{result.text}</pre>}
          </div>
        )}
      </CardContent>
    </Card>
  );
}

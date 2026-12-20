import { useEffect, useMemo, useState } from "react";
import { BookMarked, Play, Plus, RefreshCw, Trash2, X } from "lucide-react";
import { v8Api } from "@/api/v8";
import { hostGroupApi } from "@/api/account";
import { Button } from "@/components/ui/button";
import { useI18n } from "@/i18n";
import { missingParams, placeholders, renderCommand, scriptsForHost } from "@/lib/batch-jobs";
import { Input } from "@/components/ui/input";
import { PlainButton } from "@/components/ui/plain-button";
import "@/i18n/pages/terminal-snippets";
import "@/i18n/pages/windows-workbench";

type Tx = (zh: string, en: string, values?: Record<string, string | number>) => string;
type Snippet = { name: string; command: string };
type LibraryScript = { id: string; name: string; description?: string; body: string; params: Array<{ name: string; label?: string; default?: string }>; hostTags?: string[] };
type Filling = { name: string; command: string; labels: Record<string, string>; values: Record<string, string>; run: boolean };

const snippetsKey = "server-panel-terminal-snippets-v1";
const windowsSnippetsKey = "server-panel-terminal-snippets-win-v1";

const defaultSnippets = (tx: Tx): Snippet[] => [
  { name: tx("系统负载", "Load"), command: "uptime" },
  { name: tx("资源占用 Top", "Top processes"), command: "top -bn1 | head -20" },
  { name: tx("磁盘空间", "Disk usage"), command: "df -h" },
  { name: tx("内存", "Memory"), command: "free -m" },
  { name: tx("监听端口", "Listening ports"), command: "ss -lntp" },
  { name: tx("失败的服务", "Failed services"), command: "systemctl --failed" },
  { name: tx("最近错误日志", "Recent errors"), command: "journalctl -p err -n 50 --no-pager" },
  { name: tx("服务日志", "Service log"), command: "journalctl -u {{service}} -n 100 --no-pager" },
  { name: tx("Docker 容器", "Docker containers"), command: "docker ps -a" },
];

const defaultWindowsSnippets = (t: (key: string) => string): Snippet[] => [
  { name: t("winWb.snipDrives"), command: "Get-PSDrive -PSProvider FileSystem | Format-Table Name,@{n='UsedGB';e={[math]::Round($_.Used/1GB,2)}},@{n='FreeGB';e={[math]::Round($_.Free/1GB,2)}} -AutoSize" },
  { name: t("winWb.snipTopProc"), command: "Get-Process | Sort-Object CPU -Descending | Select-Object -First 15 Name,Id,@{n='CPU(s)';e={[math]::Round($_.CPU,1)}},@{n='MemMB';e={[math]::Round($_.WS/1MB,1)}} | Format-Table -AutoSize" },
  { name: t("winWb.snipPorts"), command: "Get-NetTCPConnection -State Listen | Sort-Object LocalPort | Select-Object LocalAddress,LocalPort,OwningProcess | Format-Table -AutoSize" },
  { name: t("winWb.snipServices"), command: "Get-Service | Where-Object Status -eq Running | Sort-Object Name | Format-Table Name,Status,DisplayName -AutoSize" },
  { name: t("winWb.snipSysErrors"), command: "Get-WinEvent -FilterHashtable @{LogName='System';Level=1,2,3} -MaxEvents 30 | Format-Table TimeCreated,Id,ProviderName,Message -Wrap" },
  { name: t("winWb.snipRestartSvc"), command: "Restart-Service -Name '{{service}}' -Force; Get-Service -Name '{{service}}'" },
  { name: t("winWb.snipNetConfig"), command: "ipconfig /all" },
  { name: t("winWb.snipSchedTasks"), command: "Get-ScheduledTask | Where-Object State -ne Disabled | Select-Object -First 30 TaskName,TaskPath,State | Format-Table -AutoSize" },
  { name: t("winWb.snipWingetList"), command: "winget list" },
];

function loadSnippets(windowsHost: boolean, tx: Tx, t: (key: string) => string): Snippet[] {
  const key = windowsHost ? windowsSnippetsKey : snippetsKey;
  const fallback = windowsHost ? defaultWindowsSnippets(t) : defaultSnippets(tx);
  try {
    const stored = JSON.parse(window.localStorage.getItem(key) || "null") as Snippet[] | null;
    return Array.isArray(stored) ? stored.filter((item) => typeof item?.command === "string") : fallback;
  } catch {
    return fallback;
  }
}

/**
 * The terminal's snippet sidebar: this browser's own snippets and, for
 * administrators, the shared script library. {{name}} placeholders are
 * filled in before the command is typed.
 */
export function SnippetSidebar({ hostId, isAdmin, connected, windowsHost = false, onSend }: { hostId?: string; isAdmin: boolean; connected: boolean; windowsHost?: boolean; onSend: (text: string) => void }) {
  const { t, tx } = useI18n();
  const [snippets, setSnippets] = useState<Snippet[]>(() => loadSnippets(windowsHost, tx, t));
  useEffect(() => {
    setSnippets(loadSnippets(windowsHost, tx, t));
  }, [windowsHost]); // eslint-disable-line react-hooks/exhaustive-deps
  const [draft, setDraft] = useState({ name: "", command: "" });
  const [library, setLibrary] = useState<LibraryScript[] | null>(null);
  const [hostTags, setHostTags] = useState<string[]>([]);
  const [filling, setFilling] = useState<Filling | null>(null);

  useEffect(() => {
    try {
      window.localStorage.setItem(windowsHost ? windowsSnippetsKey : snippetsKey, JSON.stringify(snippets));
    } catch {
      /* snippets are optional */
    }
  }, [snippets, windowsHost]);

  useEffect(() => {
    if (!isAdmin) return;
    let live = true;
    v8Api.call<{ scripts: LibraryScript[] }>("GET", "/api/v8/batch-scripts").then((response) => { if (live) setLibrary(response.scripts || []); }).catch(() => { if (live) setLibrary([]); });
    return () => { live = false; };
  }, [isAdmin]);

  useEffect(() => {
    if (!isAdmin || !hostId) return;
    let live = true;
    hostGroupApi.list().then((response) => {
      if (live) setHostTags(response.hosts.find((item) => item.hostId === hostId)?.tags.map((tag) => tag.id) || []);
    }).catch(() => undefined);
    return () => { live = false; };
  }, [hostId, isAdmin]);

  const offered = useMemo(() => scriptsForHost(library || [], hostTags), [library, hostTags]);

  function use(name: string, command: string, run: boolean, params: LibraryScript["params"] = []) {
    const names = placeholders(command);
    if (!names.length) {
      onSend(command + (run ? "\r" : ""));
      return;
    }
    const labels = Object.fromEntries(params.map((param) => [param.name, param.label || param.name]));
    const values = Object.fromEntries(names.map((item) => [item, params.find((param) => param.name === item)?.default || ""]));
    setFilling({ name, command, labels, values, run });
  }

  function finish(run: boolean) {
    if (!filling || missingParams(filling.command, filling.values).length) return;
    onSend(renderCommand(filling.command, filling.values) + (run ? "\r" : ""));
    setFilling(null);
  }

  function add() {
    if (!draft.command.trim()) return;
    setSnippets((items) => [...items, { name: draft.name.trim() || draft.command.trim().slice(0, 24), command: draft.command.trim() }]);
    setDraft({ name: "", command: "" });
  }

  return (
    <aside className="flex w-64 shrink-0 flex-col border-l bg-muted/20">
      <p className="border-b px-3 py-2 text-xs font-medium">{t("terminalSnippets.snippets")}<span className="ml-1 font-normal text-muted-foreground">{t("terminalSnippets.clickInsertsShiftClick")}</span></p>
      {filling && (
        <form className="space-y-1.5 border-b bg-background p-2" onSubmit={(event) => { event.preventDefault(); finish(filling.run); }}>
          <div className="flex items-center gap-1 text-xs font-medium"><span className="min-w-0 flex-1 truncate">{filling.name}</span><PlainButton type="button" className="rounded p-0.5 hover:bg-muted" aria-label={t("terminalSnippets.cancel")} onClick={() => setFilling(null)}><X className="h-3 w-3" /></PlainButton></div>
          {Object.keys(filling.values).map((name, index) => (
            <label key={name} className="block space-y-0.5">
              <span className="text-micro text-muted-foreground">{filling.labels[name] || name}</span>
              <Input autoFocus={index === 0} value={filling.values[name]} maxLength={1000} onChange={(event) => setFilling({ ...filling, values: { ...filling.values, [name]: event.target.value } })} className="h-7 w-full rounded border bg-background px-2 font-mono text-xs" />
            </label>
          ))}
          <code className="block max-h-16 overflow-auto whitespace-pre-wrap break-all rounded bg-muted/60 px-1.5 py-1 font-mono text-micro">{renderCommand(filling.command, filling.values)}</code>
          <div className="flex gap-1">
            <Button type="button" size="sm" variant="outline" className="h-7 flex-1 text-xs" disabled={!connected || missingParams(filling.command, filling.values).length > 0} onClick={() => finish(false)}>{t("terminalSnippets.insert")}</Button>
            <Button type="button" size="sm" className="h-7 flex-1 text-xs" disabled={!connected || missingParams(filling.command, filling.values).length > 0} onClick={() => finish(true)}><Play className="h-3 w-3" />{t("terminalSnippets.run")}</Button>
          </div>
        </form>
      )}
      <div className="min-h-0 flex-1 space-y-1 overflow-y-auto p-2">
        {snippets.map((item, index) => (
          <div key={`${item.name}-${index}`} className="group flex items-start gap-1 rounded-md px-2 py-1.5 hover:bg-background">
            <PlainButton type="button" className="min-w-0 flex-1 text-left" onClick={(event) => use(item.name, item.command, event.shiftKey)} disabled={!connected}>
              <span className="block truncate text-xs font-medium">{item.name}</span>
              <code className="block truncate text-micro text-muted-foreground">{item.command}</code>
            </PlainButton>
            <PlainButton type="button" className="rounded p-0.5 text-destructive opacity-0 group-hover:opacity-100 focus:opacity-100" aria-label={t("terminalSnippets.delete")} onClick={() => setSnippets((items) => items.filter((_, position) => position !== index))}><Trash2 className="h-3 w-3" /></PlainButton>
          </div>
        ))}
        {isAdmin && (
          <div className="pt-2">
            <p className="flex items-center gap-1 px-2 pb-1 text-micro font-medium text-muted-foreground"><BookMarked className="h-3 w-3" />{t("terminalSnippets.scriptLibrary")}</p>
            {library === null ? <p className="px-2 text-micro text-muted-foreground">{t("terminalSnippets.loading")}</p> : !offered.length ? <p className="px-2 text-micro text-muted-foreground">{library.length ? t("terminalSnippets.noScriptsForThis") : t("terminalSnippets.noScriptsYetSave")}</p> : offered.map((script) => (
              <PlainButton key={script.id} type="button" disabled={!connected} title={script.description || script.body} className="block w-full rounded-md px-2 py-1.5 text-left hover:bg-background disabled:opacity-50" onClick={(event) => use(script.name, script.body, event.shiftKey, script.params)}>
                <span className="block truncate text-xs font-medium">{script.name}</span>
                <code className="block truncate text-micro text-muted-foreground">{script.body.split("\n")[0]}</code>
              </PlainButton>
            ))}
          </div>
        )}
      </div>
      <div className="space-y-1.5 border-t p-2">
        <Input value={draft.name} onChange={(event) => setDraft((value) => ({ ...value, name: event.target.value }))} placeholder={t("terminalSnippets.name")} className="h-7 w-full rounded border bg-background px-2 text-xs" />
        <Input value={draft.command} onChange={(event) => setDraft((value) => ({ ...value, command: event.target.value }))} onKeyDown={(event) => { if (event.key === "Enter") add(); }} placeholder={t("terminalSnippets.commandMayUse")} className="h-7 w-full rounded border bg-background px-2 font-mono text-xs" />
        <div className="flex gap-1"><Button size="sm" className="h-7 flex-1 text-xs" onClick={add} disabled={!draft.command.trim()}><Plus className="h-3 w-3" />{t("terminalSnippets.add")}</Button><Button size="sm" variant="ghost" className="h-7 text-xs" onClick={() => setSnippets(defaultSnippets(tx))} title={t("terminalSnippets.reset")}><RefreshCw className="h-3 w-3" /></Button></div>
      </div>
    </aside>
  );
}

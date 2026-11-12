import { useEffect, useRef, useState } from "react";
import { Database, Loader2, RefreshCw, Search, Trash2 } from "lucide-react";
import { v8Api } from "@/api/v8";
import { Badge } from "@/components/ui/badge";
import { Button } from "@/components/ui/button";
import { Card, CardContent, CardDescription, CardHeader, CardTitle } from "@/components/ui/card";
import { useConfirm } from "@/components/confirm-dialog";
import { useToast } from "@/components/ui/toast";
import { errorMessage } from "@/errors";
import { useI18n } from "@/i18n";
import { formatBytes, formatTimestamp } from "@/lib/formatters";
import { useSession } from "@/pages/k8s/k8s-data";
import { RedisBigKeys } from "@/pages/redis-bigkeys";
import { Input } from "@/components/ui/input";
import { PlainButton } from "@/components/ui/plain-button";
import { Select } from "@/components/ui/select";
import { Textarea } from "@/components/ui/textarea";

// password is only set for read-only accounts, which cannot store
// credentials; it stays in this page's memory and is never saved.
type Conn = { host: string; port: number; db: number; container: string; credentialId: string; password?: string };
type Info = { version: string; role: string; mode: string; uptimeSeconds: number; clients: number; usedMemory: number; peakMemory: number; maxMemory: number; evictionPolicy: string; opsPerSecond: number; hitRate: number; keyspace: Record<string, number>; aof: boolean; lastSave: number; lastSaveOk: boolean };
type Key = { name: string; type: string; ttlMs: number };
type Value = { type: string; ttlMs: number; length: number; value?: string; items?: unknown[] };
type SlowEntry = { id: number; time: number; durationUs: number; command: string[] };

const field = "h-9 rounded-md border bg-background px-3 text-sm";
const storageKey = (hostId: string) => `server-panel-redis:${hostId}`;

function readConn(hostId: string): Conn | null {
  try {
    const value = JSON.parse(window.localStorage.getItem(storageKey(hostId)) || "null") as Conn | null;
    return value && value.port ? value : null;
  } catch {
    return null;
  }
}

function ttlText(ms: number, tx: (zh: string, en: string, values?: Record<string, string | number>) => string) {
  if (ms < 0) return tx("永久", "no expiry");
  const seconds = Math.round(ms / 1000);
  if (seconds < 120) return tx("{n} 秒", "{n}s", { n: seconds });
  if (seconds < 7200) return tx("{n} 分钟", "{n} min", { n: Math.round(seconds / 60) });
  if (seconds < 172800) return tx("{n} 小时", "{n} h", { n: Math.round(seconds / 3600) });
  return tx("{n} 天", "{n} days", { n: Math.round(seconds / 86400) });
}

function pairs(items: unknown[] = []) {
  const out: Array<[string, string]> = [];
  for (let index = 0; index + 1 < items.length; index += 2) out.push([String(items[index]), String(items[index + 1])]);
  return out;
}

/** RedisManager: the Redis server on this host - summary, keys, values, slow queries. */
export function RedisManager({ hostId }: { hostId: string }) {
  const { tx, t } = useI18n();
  const { toast } = useToast();
  const [confirm, confirmDialog] = useConfirm();
  const session = useSession();
  const readOnly = (session.data as { user?: { role?: string } } | undefined)?.user?.role === "readonly";
  const [conn, setConn] = useState<Conn | null>(() => readConn(hostId));
  const [form, setForm] = useState({ host: "127.0.0.1", port: "6379", container: "", password: "" });
  const [connecting, setConnecting] = useState(false);
  const [info, setInfo] = useState<Info | null>(null);
  const [tab, setTab] = useState<"keys" | "slow" | "big">("keys");
  const [pattern, setPattern] = useState("*");
  const [keys, setKeys] = useState<Key[]>([]);
  const [cursor, setCursor] = useState("0");
  const [scanning, setScanning] = useState(false);
  const [selected, setSelected] = useState("");
  const [value, setValue] = useState<Value | null>(null);
  const [draft, setDraft] = useState<string | null>(null);
  const [slow, setSlow] = useState<SlowEntry[] | null>(null);
  const [error, setError] = useState("");

  const scope = useRef({ hostId, conn });
  if (scope.current.hostId !== hostId || scope.current.conn !== conn) scope.current = { hostId, conn };
  const readSequence = useRef(0);
  const scanSequence = useRef(0);
  const valueTarget = useRef<{ scope: typeof scope.current; key: string } | null>(null);
  const mounted = useRef(true);
  useEffect(() => { mounted.current = true; return () => { mounted.current = false; readSequence.current++; scanSequence.current++; }; }, []);
  const capture = () => { const current = scope.current; return () => mounted.current && scope.current === current; };

  useEffect(() => { setConn(readConn(hostId)); setInfo(null); setKeys([]); setSelected(""); setValue(null); setDraft(null); setSlow(null); setConnecting(false); }, [hostId]);

  async function call<T>(action: string, extra: Record<string, unknown> = {}, target: Conn | null = conn) {
    const response = await v8Api.call<{ result: T }>("POST", `/api/v8/hosts/${encodeURIComponent(hostId)}/redis`, { action, conn: target, ...extra });
    return response.result;
  }

  async function loadInfo(target: Conn | null = conn) {
    if (!target) return;
    const current = capture();
    setError("");
    try {
      const result = await call<Info>("info", {}, target);
      if (current()) setInfo(result);
    } catch (failure) {
      if (!current()) return;
      setInfo(null);
      setError(errorMessage(failure, t));
    }
  }

  async function scan(reset: boolean) {
    if (!conn) return;
    const current = capture();
    const scanId = ++scanSequence.current;
    const active = () => current() && scanId === scanSequence.current;
    setScanning(true);
    try {
      const page = await call<{ cursor: string; keys: Key[] }>("scan", { cursor: reset ? "0" : cursor, pattern: pattern.trim() || "*", count: 500 });
      if (!active()) return;
      setKeys((current) => (reset ? page.keys : [...current, ...page.keys.filter((key) => !current.some((item) => item.name === key.name))]));
      setCursor(page.cursor);
    } catch (failure) {
      if (!active()) return;
      toast(tx("读取失败", "Load failed"), errorMessage(failure, t));
    } finally {
      if (active()) setScanning(false);
    }
  }

  async function open(name: string) {
    const current = capture(), identity = scope.current;
    const sequence = ++readSequence.current;
    valueTarget.current = null;
    setSelected(name); setValue(null); setDraft(null);
    try {
      const result = await call<Value>("get", { key: name });
      if (!current() || sequence !== readSequence.current) return;
      valueTarget.current = { scope: identity, key: name };
      setValue(result);
    } catch (failure) {
      if (current() && sequence === readSequence.current) toast(tx("读取失败", "Load failed"), errorMessage(failure, t));
    }
  }

  async function edit(action: "delete" | "expire" | "set", extra: Record<string, unknown>, done: string) {
    const target = valueTarget.current;
    if (!target || target.scope !== scope.current || target.key !== selected) return;
    const current = capture(), sequence = readSequence.current;
    try {
      await call(action, { key: target.key, confirm: true, ...extra });
      if (!current() || sequence !== readSequence.current) return;
      toast(done, target.key);
      if (action === "delete") {
        valueTarget.current = null;
        setKeys((current) => current.filter((key) => key.name !== target.key));
        setSelected(""); setValue(null); setDraft(null);
      } else { await open(target.key); }
    } catch (failure) {
      if (current() && sequence === readSequence.current) toast(tx("操作失败", "Action failed"), errorMessage(failure, t));
    }
  }

  useEffect(() => {
    readSequence.current++; scanSequence.current++; valueTarget.current = null;
    setSelected(""); setValue(null); setDraft(null); setKeys([]); setCursor("0"); setSlow(null); setInfo(null); setScanning(false);
    if (conn) {
      void loadInfo(conn);
      void scan(true);
    }
    // eslint-disable-next-line react-hooks/exhaustive-deps
  }, [conn]);

  async function loadSlow() {
    const current = capture();
    try { const result = await call<SlowEntry[]>("slowlog"); if (current()) setSlow(result); }
    catch (failure) { if (current()) toast(tx("读取失败", "Load failed"), errorMessage(failure, t)); }
  }

  async function connect() {
    const port = Number(form.port);
    if (!Number.isInteger(port) || port < 1 || port > 65535) {
      toast(tx("端口无效", "Invalid port"));
      return;
    }
    const current = capture();
    setConnecting(true);
    try {
      let credentialId = "";
      if (form.password && !readOnly) {
        // The password is kept as a panel credential (encrypted), like the
        // MySQL login; the browser only remembers its id.
        const id = `db-redis-${hostId}`.replace(/[^A-Za-z0-9_.-]/g, "-").slice(0, 120);
        const payload = { id, username: "default", password: form.password };
        let stored: { credential?: { id?: string } } | undefined;
        try {
          stored = (await v8Api.updateCredential(id, payload)) as typeof stored;
        } catch (failure) {
          const status = (failure as { status?: number }).status;
          if (status !== 404 && status !== 403) throw failure;
          stored = (await v8Api.createCredential(payload)) as typeof stored;
        }
        credentialId = stored?.credential?.id || id;
      }
      const next: Conn = { host: form.host.trim() || "127.0.0.1", port, db: 0, container: form.container.trim(), credentialId, ...(readOnly && form.password ? { password: form.password } : {}) };
      if (!current()) return;
      await call<Info>("info", {}, next);
      if (!current()) return;
      const remembered: Conn = { ...next };
      delete remembered.password;
      try { window.localStorage.setItem(storageKey(hostId), JSON.stringify(remembered)); } catch { /* per-browser convenience only */ }
      setForm({ ...form, password: "" });
      setConn(next);
    } catch (failure) {
      if (!current()) return;
      toast(tx("连接失败", "Connection failed"), errorMessage(failure, t));
    } finally {
      if (current()) setConnecting(false);
    }
  }

  function disconnect() {
    scope.current = { hostId, conn: null }; readSequence.current++; scanSequence.current++; valueTarget.current = null; setDraft(null); setSlow(null);
    try { window.localStorage.removeItem(storageKey(hostId)); } catch { /* ignore */ }
    setConn(null);
    setInfo(null);
    setKeys([]);
    setValue(null);
    setSelected("");
  }

  const header = (
    <CardHeader>
      <div className="flex flex-wrap items-center justify-between gap-2">
        <div>
          <CardTitle className="flex items-center gap-2"><Database className="h-4 w-4 text-primary" />Redis</CardTitle>
          <CardDescription>{readOnly ? tx("通过主机上的 redis-cli 查看（Redis 在容器里时填容器名）。只读账号只能查看；密码只保留在本页，不会保存。", "Viewed with redis-cli on the host (give the container name when Redis runs in Docker). Read-only accounts can only look; the password stays on this page and is never saved.") : tx("通过主机上的 redis-cli 管理（Redis 在容器里时填容器名）。密码作为面板凭据加密保存。", "Managed with redis-cli on the host (give the container name when Redis runs in Docker). The password is kept as an encrypted panel credential.")}</CardDescription>
        </div>
        {conn && <div className="flex gap-2"><Button size="sm" variant="outline" onClick={() => { void loadInfo(); void scan(true); }}><RefreshCw className="h-3.5 w-3.5" />{tx("刷新", "Refresh")}</Button><Button size="sm" variant="ghost" onClick={disconnect}>{tx("断开", "Disconnect")}</Button></div>}
      </div>
    </CardHeader>
  );

  if (!conn) {
    return (
      <Card>
        {header}
        <CardContent>
          <div className="grid gap-2 sm:grid-cols-2 lg:grid-cols-5">
            <Input className={`w-auto ${field}`} value={form.host} onChange={(event) => setForm({ ...form, host: event.target.value })} placeholder="127.0.0.1" aria-label={tx("地址", "Address")} />
            <Input className={`w-auto ${field}`} value={form.port} onChange={(event) => setForm({ ...form, port: event.target.value })} placeholder="6379" aria-label={tx("端口", "Port")} />
            <Input className={`w-auto ${field}`} value={form.container} onChange={(event) => setForm({ ...form, container: event.target.value })} placeholder={tx("容器名（可选）", "Container (optional)")} />
            <Input className={`w-auto ${field}`} type="password" autoComplete="off" value={form.password} onChange={(event) => setForm({ ...form, password: event.target.value })} placeholder={tx("密码（没有可留空）", "Password (if any)")} />
            <Button disabled={connecting} onClick={() => void connect()}>{connecting && <Loader2 className="h-4 w-4 animate-spin" />}{tx("连接", "Connect")}</Button>
          </div>
        </CardContent>
      </Card>
    );
  }

  const databases = Object.keys(info?.keyspace || {}).sort((a, b) => Number(a.slice(2)) - Number(b.slice(2)));
  return (
    <Card>
      {confirmDialog}
      {header}
      <CardContent className="space-y-4">
        {error && <p className="text-sm text-destructive">{error}</p>}
        {info && (
          <div className="grid grid-cols-2 gap-2 text-sm sm:grid-cols-3 lg:grid-cols-6">
            {[
              [tx("版本", "Version"), `${info.version} · ${info.role}`],
              [tx("内存", "Memory"), `${formatBytes(info.usedMemory)}${info.maxMemory ? ` / ${formatBytes(info.maxMemory)}` : ""}`],
              [tx("客户端", "Clients"), String(info.clients)],
              [tx("每秒操作", "Ops/s"), String(info.opsPerSecond)],
              [tx("命中率", "Hit rate"), info.hitRate < 0 ? "—" : `${info.hitRate}%`],
              [tx("持久化", "Persistence"), `${info.aof ? "AOF" : "RDB"}${info.lastSave ? ` · ${formatTimestamp(new Date(info.lastSave * 1000).toISOString())}` : ""}${info.lastSaveOk ? "" : " ⚠"}`],
            ].map(([label, text]) => <div key={label} className="rounded-md border bg-muted/20 px-3 py-2"><p className="text-xs text-muted-foreground">{label}</p><p className="truncate font-medium" title={text}>{text}</p></div>)}
          </div>
        )}
        <div className="flex flex-wrap items-center gap-2">
          <span role="tablist" className="inline-flex gap-0.5 rounded-lg bg-muted p-0.5 text-sm">
            {(["keys", "big", "slow"] as const).map((value) => <PlainButton key={value} type="button" role="tab" aria-selected={tab === value} onClick={() => { setTab(value); if (value === "slow") void loadSlow(); }} className={`h-7 rounded-md px-3 ${tab === value ? "bg-card font-medium shadow-elev1" : "text-muted-foreground"}`}>{value === "keys" ? tx("键", "Keys") : value === "big" ? tx("大键分析", "Big keys") : tx("慢查询", "Slow log")}</PlainButton>)}
          </span>
          {tab === "keys" && <>
            <Select className={`w-auto ${field}`} value={conn.db} onChange={(event) => { const next = { ...conn, db: Number(event.target.value) }; scope.current = { hostId, conn: next }; readSequence.current++; valueTarget.current = null; setSelected(""); setValue(null); setDraft(null); setConn(next); }} aria-label={tx("数据库", "Database")}>
              {Array.from(new Set([0, conn.db, ...databases.map((name) => Number(name.slice(2)))])).sort((a, b) => a - b).map((db) => <option key={db} value={db}>db{db}{info?.keyspace[`db${db}`] !== undefined ? ` (${info.keyspace[`db${db}`]})` : ""}</option>)}
            </Select>
            <Input className={`${field} min-w-0 flex-1 font-mono`} value={pattern} onChange={(event) => setPattern(event.target.value)} onKeyDown={(event) => { if (event.key === "Enter") void scan(true); }} placeholder="user:*" aria-label={tx("匹配模式", "Pattern")} />
            <Button size="sm" variant="outline" disabled={scanning} onClick={() => void scan(true)}><Search className="h-3.5 w-3.5" />{tx("查找", "Find")}</Button>
          </>}
        </div>
        {tab === "keys" ? (
          <div className="grid gap-3 lg:grid-cols-[minmax(0,1fr)_minmax(0,1.4fr)]">
            <div className="space-y-2">
              <ul className="max-h-[28rem] divide-y overflow-y-auto rounded-md border text-sm">
                {keys.map((key) => (
                  <li key={key.name}>
                    <PlainButton type="button" className={`flex w-full items-center gap-2 px-3 py-1.5 text-left hover:bg-muted ${selected === key.name ? "bg-accent" : ""}`} onClick={() => void open(key.name)}>
                      <Badge variant="secondary" className="shrink-0 font-mono text-micro">{key.type}</Badge>
                      <span className="min-w-0 flex-1 truncate font-mono text-xs" title={key.name}>{key.name}</span>
                      <span className="shrink-0 text-micro text-muted-foreground">{ttlText(key.ttlMs, tx)}</span>
                    </PlainButton>
                  </li>
                ))}
                {!keys.length && !scanning && <li className="px-3 py-6 text-center text-xs text-muted-foreground">{tx("没有匹配的键", "No matching keys")}</li>}
              </ul>
              <div className="flex items-center justify-between text-xs text-muted-foreground">
                <span>{tx("已列出 {n} 个", "{n} listed", { n: keys.length })}</span>
                {cursor !== "0" && <Button size="sm" variant="ghost" disabled={scanning} onClick={() => void scan(false)}>{scanning && <Loader2 className="h-3.5 w-3.5 animate-spin" />}{tx("继续扫描", "Scan more")}</Button>}
              </div>
            </div>
            <div className="min-w-0 rounded-md border p-3">
              {!selected ? <p className="py-10 text-center text-sm text-muted-foreground">{tx("选择一个键查看内容", "Pick a key to see its value")}</p> : !value ? <Loader2 className="mx-auto my-10 h-5 w-5 animate-spin text-muted-foreground" /> : (
                <div className="space-y-2">
                  <div className="flex flex-wrap items-center gap-2">
                    <p className="min-w-0 flex-1 break-all font-mono text-sm font-medium">{selected}</p>
                    <Badge variant="secondary">{value.type}</Badge>
                    <span className="text-xs text-muted-foreground">{tx("长度 {n}", "length {n}", { n: value.length })} · {ttlText(value.ttlMs, tx)}</span>
                  </div>
                  <div className="flex flex-wrap gap-1.5">
                    {!readOnly && value.type === "string" && draft === null && value.length <= 4096 && <Button size="sm" variant="outline" onClick={() => setDraft(value.value || "")}>{tx("编辑", "Edit")}</Button>}
                    {!readOnly && <Button size="sm" variant="outline" onClick={() => { const input = window.prompt(tx("过期时间（秒），0 表示永不过期", "Expiry in seconds; 0 for none"), value.ttlMs > 0 ? String(Math.round(value.ttlMs / 1000)) : "0"); if (input !== null && /^\d+$/.test(input.trim())) void edit("expire", { seconds: Number(input.trim()) }, tx("已更新过期时间", "Expiry updated")); }}>{tx("过期时间", "Expiry")}</Button>}
                    {!readOnly && <Button size="sm" variant="ghost" className="text-destructive" onClick={async () => { if (await confirm(tx("删除键「{key}」？此操作无法撤销。", "Delete the key \"{key}\"? This cannot be undone.", { key: selected }), { destructive: true, confirmLabel: tx("删除", "Delete") })) void edit("delete", {}, tx("已删除", "Deleted")); }}><Trash2 className="h-3.5 w-3.5" />{tx("删除", "Delete")}</Button>}
                  </div>
                  {draft !== null ? (
                    <div className="space-y-2">
                      <Textarea className="min-h-40 w-full rounded-md border bg-background p-2 font-mono text-xs" value={draft} maxLength={4096} onChange={(event) => setDraft(event.target.value)} />
                      <div className="flex justify-end gap-2"><Button size="sm" variant="outline" onClick={() => setDraft(null)}>{tx("取消", "Cancel")}</Button><Button size="sm" onClick={() => void edit("set", { value: draft }, tx("已保存", "Saved"))}>{tx("保存", "Save")}</Button></div>
                    </div>
                  ) : value.type === "string" ? (
                    <pre className="max-h-96 overflow-auto whitespace-pre-wrap break-all rounded bg-muted/40 p-2 font-mono text-xs">{value.value}{value.length > 65536 ? `\n… ${tx("只显示前 64 KB", "first 64 KB shown")}` : ""}</pre>
                  ) : value.type === "hash" || value.type === "zset" ? (
                    <table className="w-full text-xs"><tbody>{pairs(value.items).map(([left, right], index) => <tr key={index} className="border-b align-top"><td className="break-all py-1 pr-3 font-mono font-medium">{value.type === "zset" ? right : left}</td><td className="break-all py-1 font-mono">{value.type === "zset" ? left : right}</td></tr>)}</tbody></table>
                  ) : value.type === "list" || value.type === "set" ? (
                    <ol className="max-h-96 space-y-0.5 overflow-auto font-mono text-xs">{(value.items || []).map((item, index) => <li key={index} className="break-all rounded bg-muted/30 px-2 py-0.5">{String(item)}</li>)}</ol>
                  ) : (
                    <pre className="max-h-96 overflow-auto whitespace-pre-wrap break-all rounded bg-muted/40 p-2 font-mono text-xs">{JSON.stringify(value.items, null, 2)}</pre>
                  )}
                  {value.type !== "string" && value.length > (value.items?.length || 0) / (value.type === "hash" || value.type === "zset" ? 2 : 1) && <p className="text-xs text-muted-foreground">{tx("只显示前一部分成员", "Only the first members are shown")}</p>}
                </div>
              )}
            </div>
          </div>
        ) : tab === "big" ? (
          <RedisBigKeys call={(action, extra) => call(action, extra)} scopeKey={`${hostId}:${conn.host}:${conn.port}:${conn.container || ""}:${conn.db}`} onOpen={(name) => { setTab("keys"); void open(name); }} />
        ) : (
          <div className="overflow-x-auto rounded-md border">
            {!slow ? <Loader2 className="mx-auto my-6 h-5 w-5 animate-spin text-muted-foreground" /> : !slow.length ? <p className="px-3 py-6 text-center text-sm text-muted-foreground">{tx("没有慢查询记录", "No slow queries recorded")}</p> : (
              <table className="w-full text-xs"><thead><tr className="border-b bg-muted/30 text-left"><th className="px-3 py-1.5">{tx("时间", "Time")}</th><th className="px-3 py-1.5 text-right">{tx("耗时", "Duration")}</th><th className="px-3 py-1.5">{tx("命令", "Command")}</th></tr></thead>
                <tbody>{slow.map((entry) => <tr key={entry.id} className="border-b"><td className="whitespace-nowrap px-3 py-1">{formatTimestamp(new Date(entry.time * 1000).toISOString())}</td><td className="px-3 py-1 text-right font-mono">{(entry.durationUs / 1000).toFixed(1)} ms</td><td className="break-all px-3 py-1 font-mono">{(entry.command || []).join(" ").slice(0, 300)}</td></tr>)}</tbody></table>
            )}
          </div>
        )}
      </CardContent>
    </Card>
  );
}

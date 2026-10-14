import { useState } from "react";
import { Check, Copy, KeyRound, Loader2, Plug, Plus, RefreshCw, Save, Trash2 } from "lucide-react";
import { v8Api } from "@/api/v8";
import { useV8Query } from "@/hooks/use-v8-query";
import { Badge } from "@/components/ui/badge";
import { Button } from "@/components/ui/button";
import { Card, CardContent, CardDescription, CardHeader, CardTitle } from "@/components/ui/card";
import { useToast } from "@/components/ui/toast";
import { useConfirm } from "@/components/confirm-dialog";
import { useI18n } from "@/i18n";
import { errorMessage } from "@/errors";
import { formatTimestamp } from "@/lib/formatters";
import { copyText } from "@/lib/clipboard";
import { cn } from "@/lib/utils";

type Token = { id: string; name: string; username?: string; scope: string; prefix: string; createdAt: string; expiresAt?: string; lastUsedAt?: string };
type Server = { id: string; name: string; url: string; enabled: boolean; allowChanges: boolean; headerNames: string[]; toolCount: number; lastError?: string; serverName?: string; toolNames?: string[]; checkedAt?: string };
type Draft = { id?: string; name: string; url: string; enabled: boolean; allowChanges: boolean; headers: Array<{ name: string; value: string; stored: boolean }> };

const field = "h-9 rounded-lg border bg-background px-2.5 text-sm";

/** The panel's own MCP endpoint (tokens for external clients). */
export function MCPAccessTokens() {
  const { tx, t } = useI18n();
  const { toast } = useToast();
  const [confirm, confirmDialog] = useConfirm();
  const tokens = useV8Query("mcp-tokens", () => v8Api.call<{ tokens: Token[]; endpoint: string }>("GET", "/api/v8/mcp/tokens"), [], { retry: 0 });
  const [name, setName] = useState("");
  const [scope, setScope] = useState("read");
  const [days, setDays] = useState("90");
  const [secret, setSecret] = useState("");
  const [copied, setCopied] = useState("");
  const endpoint = `${window.location.origin}${tokens.data?.endpoint || "/mcp"}`;
  async function create() {
    try {
      const response = await v8Api.call<{ secret: string }>("POST", "/api/v8/mcp/tokens", { name: name.trim(), scope, days: Number(days || 0) });
      setSecret(response.secret);
      setName("");
      tokens.reload();
    } catch (error) {
      toast(tx("创建失败", "Create failed"), errorMessage(error, t));
    }
  }
  async function remove(token: Token) {
    if (!(await confirm(tx("吊销令牌「{name}」？使用它的客户端会立即失去访问权限。", "Revoke \"{name}\"? Clients using it lose access at once.", { name: token.name }), { destructive: true, confirmLabel: tx("吊销", "Revoke") }))) return;
    await v8Api.call("DELETE", `/api/v8/mcp/tokens/${encodeURIComponent(token.id)}`).catch((error) => toast(tx("吊销失败", "Revoke failed"), errorMessage(error, t)));
    tokens.reload();
  }
  async function copy(value: string, key: string) {
    await copyText(value).catch(() => undefined);
    setCopied(key);
    window.setTimeout(() => setCopied(""), 1500);
  }
  const config = JSON.stringify({ mcpServers: { "server-panel": { type: "http", url: endpoint, headers: { Authorization: `Bearer ${secret || "<token>"}` } } } }, null, 2);
  return (
    <Card>
      {confirmDialog}
      <CardHeader>
        <CardTitle className="flex items-center gap-2 text-base"><KeyRound className="h-4 w-4 text-primary" />{tx("MCP 服务端：让外部 AI 使用面板", "MCP server: let external AI use the panel")}</CardTitle>
        <CardDescription>{tx("Claude Desktop、Cursor 等 MCP 客户端可通过 Streamable HTTP 连接面板，调用主机指标、体检、日志、告警、安全、拨测、备份等工具。只读令牌只能读取；“可操作”令牌可执行 L2 变更（由客户端负责确认），L3 高危操作一律拒绝，所有调用写入审计日志。", "MCP clients such as Claude Desktop or Cursor connect over Streamable HTTP and call the panel's tools. Read tokens only read; operate tokens may run L2 changes (the client confirms); L3 actions are always refused; every call is audited.")}</CardDescription>
      </CardHeader>
      <CardContent className="space-y-3">
        <div className="flex items-center gap-2 rounded-lg bg-muted/50 px-3 py-2 text-sm">
          <span className="text-muted-foreground">{tx("地址", "Endpoint")}</span>
          <code className="flex-1 truncate font-mono text-xs">{endpoint}</code>
          <Button size="icon" variant="ghost" className="h-7 w-7" onClick={() => void copy(endpoint, "endpoint")} aria-label={tx("复制", "Copy")}>{copied === "endpoint" ? <Check className="h-3.5 w-3.5" /> : <Copy className="h-3.5 w-3.5" />}</Button>
        </div>
        <div className="flex flex-wrap items-center gap-2">
          <input className={cn(field, "min-w-0 flex-1")} placeholder={tx("令牌名称，例如 cursor-笔记本", "Token name, e.g. cursor-laptop")} value={name} onChange={(event) => setName(event.target.value)} />
          <select className={field} value={scope} onChange={(event) => setScope(event.target.value)}>
            <option value="read">{tx("只读", "Read only")}</option>
            <option value="operate">{tx("可操作（L2）", "Operate (L2)")}</option>
          </select>
          <select className={field} value={days} onChange={(event) => setDays(event.target.value)}>
            <option value="30">{tx("30 天", "30 days")}</option>
            <option value="90">{tx("90 天", "90 days")}</option>
            <option value="365">{tx("1 年", "1 year")}</option>
            <option value="0">{tx("不过期", "No expiry")}</option>
          </select>
          <Button onClick={() => void create()} disabled={!name.trim()}><Plus className="h-4 w-4" />{tx("创建令牌", "Create token")}</Button>
        </div>
        {secret && (
          <div className="space-y-2 rounded-lg border border-warning/50 bg-warning/5 p-3 text-sm">
            <p className="font-medium">{tx("令牌只显示这一次，请立即复制保存：", "This token is shown only once. Copy it now:")}</p>
            <div className="flex items-center gap-2">
              <code className="flex-1 break-all rounded bg-background px-2 py-1 font-mono text-xs">{secret}</code>
              <Button size="sm" variant="outline" onClick={() => void copy(secret, "secret")}>{copied === "secret" ? <Check className="h-3.5 w-3.5" /> : <Copy className="h-3.5 w-3.5" />}{tx("复制", "Copy")}</Button>
            </div>
            <p className="text-xs text-muted-foreground">{tx("客户端配置示例：", "Client configuration example:")}</p>
            <pre className="overflow-x-auto rounded bg-background p-2 font-mono text-[11px]">{config}</pre>
            <Button size="sm" variant="ghost" onClick={() => setSecret("")}>{tx("我已保存", "I saved it")}</Button>
          </div>
        )}
        <div className="divide-y rounded-lg border">
          {tokens.loading && !tokens.data ? <div className="p-3"><Loader2 className="h-4 w-4 animate-spin" /></div> : null}
          {(tokens.data?.tokens || []).length === 0 && !tokens.loading ? <p className="p-3 text-sm text-muted-foreground">{tx("还没有令牌", "No tokens yet")}</p> : null}
          {(tokens.data?.tokens || []).map((token) => (
            <div key={token.id} className="flex flex-wrap items-center gap-2 px-3 py-2 text-sm">
              <span className="font-medium">{token.name}</span>
              <Badge variant={token.scope === "operate" ? "warning" : "secondary"}>{token.scope === "operate" ? tx("可操作", "Operate") : tx("只读", "Read")}</Badge>
              <code className="font-mono text-xs text-muted-foreground">{token.prefix}…</code>
              <span className="text-xs text-muted-foreground">{token.username} · {tx("最近使用", "Last used")} {token.lastUsedAt ? formatTimestamp(token.lastUsedAt) : tx("从未", "never")}{token.expiresAt ? ` · ${tx("到期", "Expires")} ${formatTimestamp(token.expiresAt)}` : ""}</span>
              <Button size="sm" variant="ghost" className="ml-auto text-destructive" onClick={() => void remove(token)}><Trash2 className="h-3.5 w-3.5" />{tx("吊销", "Revoke")}</Button>
            </div>
          ))}
        </div>
      </CardContent>
    </Card>
  );
}

/** External MCP servers whose tools the panel's AI may use. */
export function MCPExternalServers() {
  const { tx, t } = useI18n();
  const { toast } = useToast();
  const [confirm, confirmDialog] = useConfirm();
  const servers = useV8Query("mcp-servers", () => v8Api.call<{ servers: Server[] }>("GET", "/api/v8/mcp/servers"), [], { retry: 0 });
  const [draft, setDraft] = useState<Draft | null>(null);
  const [busy, setBusy] = useState("");
  function edit(server?: Server) {
    setDraft(server ? { id: server.id, name: server.name, url: server.url, enabled: server.enabled, allowChanges: server.allowChanges, headers: server.headerNames.map((name) => ({ name, value: "", stored: true })) } : { name: "", url: "", enabled: true, allowChanges: false, headers: [{ name: "Authorization", value: "", stored: false }] });
  }
  async function save() {
    if (!draft) return;
    setBusy("save");
    try {
      const headers: Record<string, string> = {};
      const keep: string[] = [];
      for (const header of draft.headers) {
        if (!header.name.trim()) continue;
        if (header.value) headers[header.name.trim()] = header.value;
        else if (header.stored) keep.push(header.name.trim());
      }
      const body = { name: draft.name, url: draft.url, enabled: draft.enabled, allowChanges: draft.allowChanges, headers, keepHeaders: keep };
      const response = await v8Api.call<{ server: Server }>(draft.id ? "PUT" : "POST", draft.id ? `/api/v8/mcp/servers/${encodeURIComponent(draft.id)}` : "/api/v8/mcp/servers", body);
      setDraft(null);
      await test(response.server.id);
    } catch (error) {
      toast(tx("保存失败", "Save failed"), errorMessage(error, t));
    } finally {
      setBusy("");
      servers.reload();
    }
  }
  async function test(id: string) {
    setBusy(id);
    try {
      const response = await v8Api.call<{ server: Server; error?: string }>("POST", `/api/v8/mcp/servers/${encodeURIComponent(id)}/test`);
      if (response.error) toast(tx("连接失败", "Connection failed"), response.error);
      else toast(tx("连接成功", "Connected"), tx("发现 {n} 个工具", "{n} tools found", { n: response.server.toolNames?.length || 0 }));
    } catch (error) {
      toast(tx("连接失败", "Connection failed"), errorMessage(error, t));
    } finally {
      setBusy("");
      servers.reload();
    }
  }
  async function remove(server: Server) {
    if (!(await confirm(tx("删除 MCP 服务器「{name}」？", "Delete MCP server \"{name}\"?", { name: server.name }), { destructive: true, confirmLabel: tx("删除", "Delete") }))) return;
    await v8Api.call("DELETE", `/api/v8/mcp/servers/${encodeURIComponent(server.id)}`).catch((error) => toast(tx("删除失败", "Delete failed"), errorMessage(error, t)));
    servers.reload();
  }
  const rows = servers.data?.servers || [];
  return (
    <Card>
      {confirmDialog}
      <CardHeader>
        <div className="flex flex-wrap items-start justify-between gap-2">
          <div>
            <CardTitle className="flex items-center gap-2 text-base"><Plug className="h-4 w-4 text-primary" />{tx("MCP 客户端：给 AI 接入外部工具", "MCP client: give the AI external tools")}</CardTitle>
            <CardDescription>{tx("接入外部 MCP 服务器（Streamable HTTP），其工具会出现在 AI 助手中。标记为只读的工具直接可用；其余工具仅在允许变更时提供给管理员，且每次调用都需要确认。请求头里的密钥加密保存，不会回显。", "Connect external MCP servers (Streamable HTTP); their tools appear in the assistant. Read-only tools run directly; others are offered to administrators only when changes are allowed, and each call needs approval. Header secrets are encrypted and never shown again.")}</CardDescription>
          </div>
          <Button size="sm" onClick={() => edit()}><Plus className="h-4 w-4" />{tx("添加服务器", "Add server")}</Button>
        </div>
      </CardHeader>
      <CardContent className="space-y-3">
        {draft && (
          <div className="space-y-2 rounded-xl border p-3">
            <div className="flex flex-wrap gap-2">
              <input className={cn(field, "w-40")} placeholder={tx("名称", "Name")} value={draft.name} onChange={(event) => setDraft({ ...draft, name: event.target.value })} />
              <input className={cn(field, "min-w-0 flex-1")} placeholder="https://example.com/mcp" value={draft.url} onChange={(event) => setDraft({ ...draft, url: event.target.value })} />
            </div>
            {draft.headers.map((header, index) => (
              <div key={index} className="flex gap-2">
                <input className={cn(field, "w-44")} placeholder={tx("请求头", "Header")} value={header.name} onChange={(event) => setDraft({ ...draft, headers: draft.headers.map((item, other) => (other === index ? { ...item, name: event.target.value } : item)) })} />
                <input type="password" autoComplete="off" className={cn(field, "min-w-0 flex-1")} placeholder={header.stored ? tx("已保存（留空不修改）", "Saved (leave blank to keep)") : tx("值，例如 Bearer xxx", "Value, e.g. Bearer xxx")} value={header.value} onChange={(event) => setDraft({ ...draft, headers: draft.headers.map((item, other) => (other === index ? { ...item, value: event.target.value } : item)) })} />
                <Button size="icon" variant="ghost" className="h-9 w-9" onClick={() => setDraft({ ...draft, headers: draft.headers.filter((_, other) => other !== index) })} aria-label={tx("移除", "Remove")}><Trash2 className="h-3.5 w-3.5" /></Button>
              </div>
            ))}
            <div className="flex flex-wrap items-center gap-4 text-sm">
              <Button size="sm" variant="ghost" onClick={() => setDraft({ ...draft, headers: [...draft.headers, { name: "", value: "", stored: false }] })}><Plus className="h-3.5 w-3.5" />{tx("请求头", "Header")}</Button>
              <label className="flex items-center gap-1.5"><input type="checkbox" checked={draft.enabled} onChange={(event) => setDraft({ ...draft, enabled: event.target.checked })} />{tx("启用", "Enabled")}</label>
              <label className="flex items-center gap-1.5"><input type="checkbox" checked={draft.allowChanges} onChange={(event) => setDraft({ ...draft, allowChanges: event.target.checked })} />{tx("允许非只读工具（需确认）", "Allow non-read-only tools (with approval)")}</label>
              <span className="ml-auto flex gap-2">
                <Button size="sm" variant="outline" onClick={() => setDraft(null)}>{tx("取消", "Cancel")}</Button>
                <Button size="sm" onClick={() => void save()} disabled={busy === "save" || !draft.name.trim() || !draft.url.trim()}>{busy === "save" ? <Loader2 className="h-3.5 w-3.5 animate-spin" /> : <Save className="h-3.5 w-3.5" />}{tx("保存并测试", "Save and test")}</Button>
              </span>
            </div>
          </div>
        )}
        {servers.loading && !servers.data ? <Loader2 className="h-4 w-4 animate-spin" /> : null}
        {rows.length === 0 && !servers.loading && !draft ? <p className="text-sm text-muted-foreground">{tx("还没有接入外部 MCP 服务器", "No external MCP servers yet")}</p> : null}
        {rows.map((server) => (
          <div key={server.id} className="rounded-xl border p-3 text-sm">
            <div className="flex flex-wrap items-center gap-2">
              <span className="font-medium">{server.name}</span>
              {!server.enabled ? <Badge variant="secondary">{tx("已停用", "Disabled")}</Badge> : server.lastError ? <Badge variant="danger">{tx("连接失败", "Failing")}</Badge> : <Badge variant="success">{tx("{n} 个工具", "{n} tools", { n: server.toolCount })}</Badge>}
              {server.allowChanges && <Badge variant="warning">{tx("允许变更", "Changes allowed")}</Badge>}
              <code className="truncate font-mono text-xs text-muted-foreground">{server.url}</code>
              <span className="ml-auto flex gap-1">
                <Button size="sm" variant="ghost" onClick={() => void test(server.id)} disabled={busy === server.id}>{busy === server.id ? <Loader2 className="h-3.5 w-3.5 animate-spin" /> : <RefreshCw className="h-3.5 w-3.5" />}{tx("测试", "Test")}</Button>
                <Button size="sm" variant="ghost" onClick={() => edit(server)}>{tx("编辑", "Edit")}</Button>
                <Button size="sm" variant="ghost" className="text-destructive" onClick={() => void remove(server)}><Trash2 className="h-3.5 w-3.5" /></Button>
              </span>
            </div>
            {server.lastError && <p className="mt-1 text-xs text-destructive">{server.lastError}</p>}
            {server.toolNames?.length ? <p className="mt-1 text-xs text-muted-foreground">{server.serverName ? `${server.serverName} · ` : ""}{server.toolNames.join(", ")}</p> : null}
          </div>
        ))}
      </CardContent>
    </Card>
  );
}

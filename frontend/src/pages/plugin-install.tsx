import { useState } from "react";
import { ArrowRight, FileUp, Loader2, ShieldAlert, ShieldCheck } from "lucide-react";
import { v8Api, type V8Plugin, type V8PluginResult } from "@/api/v8";
import type { V8PluginPreview } from "@/api/generated/v8";
import { Badge } from "@/components/ui/badge";
import { Button } from "@/components/ui/button";
import { Dialog, DialogContent, DialogDescription, DialogHeader, DialogTitle } from "@/components/ui/dialog";
import { useToast } from "@/components/ui/toast";
import { errorMessage } from "@/errors";
import { useI18n } from "@/i18n";
import { cn } from "@/lib/utils";
import { Input } from "@/components/ui/input";
import { Textarea } from "@/components/ui/textarea";

type Tx = (zh: string, en: string, values?: Record<string, string>) => string;

const permissionNouns: Record<string, [string, string]> = {
  host: ["主机", "hosts"], metrics: ["监控指标", "metrics"], monitoring: ["监控", "monitoring"], deploy: ["部署", "deployments"],
  docker: ["容器", "containers"], file: ["文件", "files"], files: ["文件", "files"], service: ["服务", "services"], website: ["网站", "websites"],
  database: ["数据库", "databases"], backup: ["备份", "backups"], k8s: ["Kubernetes", "Kubernetes"], network: ["网络", "network"], log: ["日志", "logs"], logs: ["日志", "logs"], alert: ["告警", "alerts"], alerts: ["告警", "alerts"],
};

/** Whether a permission only reads. Anything else can change something. */
export function readOnlyPermission(permission: string) {
  return /(^|[.:_-])(read|view|list|get|metrics|status)$/.test(permission.toLowerCase());
}

/** A permission in words: "读取主机" for host.read, "主机：deploy" when the verb is unknown. */
export function permissionLabel(permission: string, tx: Tx) {
  const [noun, ...rest] = permission.toLowerCase().split(/[.:]/);
  const verb = rest.join(".");
  const thing = permissionNouns[noun] ? tx(permissionNouns[noun][0], permissionNouns[noun][1]) : noun;
  if (!verb) return thing;
  if (/^(read|view|list|get)$/.test(verb)) return tx("读取{thing}", "Read {thing}", { thing });
  if (verb === "metrics") return tx("读取{thing}的监控指标", "Read {thing} metrics", { thing });
  if (/^(write|edit|update|manage)$/.test(verb)) return tx("修改{thing}", "Change {thing}", { thing });
  if (verb === "deploy") return tx("向{thing}部署", "Deploy to {thing}", { thing });
  if (/^(exec|execute|run|command)$/.test(verb)) return tx("在{thing}上执行命令", "Run commands on {thing}", { thing });
  return `${thing}：${verb}`;
}

/** Every permission a plugin declares, with what it allows; added ones stand out. */
export function PermissionList({ permissions, added = [] }: { permissions: string[]; added?: string[] }) {
  const { tx } = useI18n();
  if (!permissions.length) return <p className="text-xs text-muted-foreground">{tx("不需要任何权限", "Needs no permissions")}</p>;
  return (
    <ul className="space-y-1">
      {permissions.map((permission) => {
        const reads = readOnlyPermission(permission);
        const isNew = added.includes(permission);
        return <li key={permission} className={cn("flex items-center gap-2 rounded-md px-2 py-1 text-xs", isNew ? "bg-warning/10" : "bg-muted/40")}>
          {reads ? <ShieldCheck className="h-3.5 w-3.5 shrink-0 text-success" /> : <ShieldAlert className="h-3.5 w-3.5 shrink-0 text-warning" />}
          <span className="flex-1">{permissionLabel(permission, tx)}</span>
          <span className="font-mono text-muted-foreground">{permission}</span>
          {isNew && <Badge variant="warning">{tx("新增", "New")}</Badge>}
        </li>;
      })}
    </ul>
  );
}

function changeLabel(preview: V8PluginPreview, tx: Tx) {
  const from = preview.existing?.version || "";
  const to = preview.plugin.version;
  switch (preview.change) {
    case "upgrade": return tx("更新 {from} → {to}", "Update {from} → {to}", { from, to });
    case "downgrade": return tx("降级 {from} → {to}", "Downgrade {from} → {to}", { from, to });
    case "same": return tx("重新安装 {to}", "Reinstall {to}", { to });
    default: return tx("新安装 {to}", "New install {to}", { to });
  }
}

/** Paste or open a plugin manifest, see what it changes, then install or update. */
export function PluginInstallDialog({ open, onOpenChange, onInstalled }: { open: boolean; onOpenChange: (open: boolean) => void; onInstalled: (plugin: V8Plugin) => void }) {
  const { tx, t } = useI18n();
  const { toast } = useToast();
  const [text, setText] = useState("");
  const [preview, setPreview] = useState<V8PluginPreview>();
  const [problem, setProblem] = useState("");
  const [busy, setBusy] = useState(false);

  function parse(): Record<string, unknown> | undefined {
    try {
      const value = JSON.parse(text);
      if (value && typeof value === "object" && !Array.isArray(value)) return value as Record<string, unknown>;
    } catch { /* reported below */ }
    setProblem(tx("清单需要是一个 JSON 对象", "The manifest must be a JSON object"));
    return undefined;
  }

  async function check() {
    setPreview(undefined);
    setProblem("");
    const manifest = parse();
    if (!manifest) return;
    setBusy(true);
    try {
      setPreview(await v8Api.call<V8PluginPreview>("POST", "/api/v8/plugins/preview", { manifest }));
    } catch (cause) {
      setProblem(errorMessage(cause, t));
    } finally {
      setBusy(false);
    }
  }

  async function install() {
    const manifest = parse();
    if (!manifest || !preview) return;
    setBusy(true);
    try {
      const result = await v8Api.call<V8PluginResult & { held?: boolean }>("POST", "/api/v8/plugins", { manifest, replace: Boolean(preview.existing) });
      toast(preview.existing ? tx("插件已更新", "Plugin updated") : tx("插件已安装", "Plugin installed"), result.held ? tx("新版本需要更多权限，已先停用，确认后再启用", "The new version needs more permissions, so it is disabled until you enable it") : result.plugin.name);
      onInstalled(result.plugin);
      setText("");
      setPreview(undefined);
      onOpenChange(false);
    } catch (cause) {
      setProblem(errorMessage(cause, t));
    } finally {
      setBusy(false);
    }
  }

  async function openFile(file: File | undefined) {
    if (!file) return;
    if (file.size > 64 * 1024) { setProblem(tx("清单不能超过 64 KB", "A manifest is at most 64 KB")); return; }
    setText(await file.text());
    setPreview(undefined);
    setProblem("");
  }

  const builtIn = Boolean(preview?.existing?.builtIn);
  return (
    <Dialog open={open} onOpenChange={(value) => { if (!busy) onOpenChange(value); }}>
      <DialogContent className="max-w-2xl">
        <DialogHeader>
          <DialogTitle>{tx("安装或更新插件", "Install or update a plugin")}</DialogTitle>
          <DialogDescription>{tx("粘贴插件清单（JSON），先检查它要哪些权限、是不是更新已安装的插件，再决定是否安装。插件只是声明，不会在面板上运行任何代码。", "Paste a plugin manifest (JSON) and check which permissions it asks for and whether it updates an installed plugin before you install. Plugins are declarations; no code from them runs on the panel.")}</DialogDescription>
        </DialogHeader>
        <div className="space-y-3">
          <Textarea aria-label={tx("插件清单", "Plugin manifest")} rows={8} spellCheck={false} value={text} onChange={(event) => { setText(event.target.value); setPreview(undefined); setProblem(""); }} placeholder={'{\n  "id": "my-plugin",\n  "name": "My plugin",\n  "version": "1.0.0",\n  "type": "monitoring",\n  "permissions": ["host.read"]\n}'} className="w-full rounded-md border bg-background p-2 font-mono text-xs" />
          <div className="flex flex-wrap items-center gap-2">
            <label className="inline-flex h-8 cursor-pointer items-center gap-1.5 rounded-md border px-3 text-xs hover:bg-muted"><FileUp className="h-3.5 w-3.5" />{tx("打开文件", "Open a file")}<Input type="file" accept=".json,application/json" className="sr-only" onChange={(event) => { void openFile(event.target.files?.[0]); event.target.value = ""; }} /></label>
            <Button size="sm" variant="outline" disabled={busy || !text.trim()} onClick={() => void check()}>{busy && !preview ? <Loader2 className="h-3.5 w-3.5 animate-spin" /> : null}{tx("检查", "Check")}</Button>
          </div>
          {problem && <p role="alert" className="text-sm text-destructive">{problem}</p>}
          {preview && <div className="space-y-3 rounded-lg border p-3">
            <div className="flex flex-wrap items-center gap-2">
              <span className="font-medium">{preview.plugin.name}</span>
              <span className="font-mono text-xs text-muted-foreground">{preview.plugin.id}</span>
              <Badge variant={preview.change === "downgrade" ? "warning" : preview.change === "upgrade" ? "success" : "secondary"}>{changeLabel(preview, tx)}</Badge>
              {preview.existing?.enabled && <span className="text-xs text-muted-foreground">{tx("当前已启用", "Currently enabled")}</span>}
            </div>
            {preview.plugin.description && <p className="text-xs text-muted-foreground">{preview.plugin.description}</p>}
            {builtIn && <p className="text-sm text-destructive">{tx("这是面板内置插件，不能用清单替换。", "This is a built-in plugin and cannot be replaced by a manifest.")}</p>}
            {preview.change === "downgrade" && <p className="text-xs text-warning">{tx("要安装的版本比已安装的旧。", "This version is older than the one installed.")}</p>}
            <div>
              <p className="mb-1 text-xs font-medium">{tx("需要的权限", "Permissions")}</p>
              <PermissionList permissions={preview.plugin.permissions} added={preview.existing ? preview.addedPermissions : []} />
              {preview.removedPermissions.length > 0 && <p className="mt-1 text-xs text-muted-foreground">{tx("不再需要：{list}", "No longer needed: {list}", { list: preview.removedPermissions.join("、") })}</p>}
            </div>
            {(preview.plugin.tools.length > 0 || preview.removedTools.length > 0) && <div className="text-xs">
              <p className="mb-1 font-medium">{tx("提供给 AI 的只读工具", "Read-only tools for the AI")}</p>
              <p className="font-mono">{preview.plugin.tools.map((tool) => tool.name).join(", ") || "—"}</p>
              {preview.existing && preview.addedTools.length > 0 && <p className="text-warning">{tx("新增：{list}", "New: {list}", { list: preview.addedTools.join(", ") })}</p>}
              {preview.removedTools.length > 0 && <p className="text-muted-foreground">{tx("移除：{list}", "Removed: {list}", { list: preview.removedTools.join(", ") })}</p>}
            </div>}
            {preview.existing?.enabled && (preview.addedPermissions.length > 0 || preview.addedTools.length > 0) && <p className="text-xs text-warning">{tx("新版本要更多权限或工具，更新后会先停用，你确认后再手动启用。", "The new version asks for more permissions or tools, so it is disabled after the update until you enable it.")}</p>}
            <div className="flex justify-end gap-2">
              <Button variant="outline" size="sm" disabled={busy} onClick={() => onOpenChange(false)}>{t("common.cancel")}</Button>
              <Button size="sm" disabled={busy || builtIn} onClick={() => void install()}>{busy ? <Loader2 className="h-3.5 w-3.5 animate-spin" /> : <ArrowRight className="h-3.5 w-3.5" />}{preview.existing ? tx("更新", "Update") : tx("安装", "Install")}</Button>
            </div>
          </div>}
        </div>
      </DialogContent>
    </Dialog>
  );
}

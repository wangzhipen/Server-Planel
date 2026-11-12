// What the assistant may do on each host.
import { useEffect, useState } from "react";
import { Loader2 } from "lucide-react";
import { v8Api } from "@/api/v8";
import { useToast } from "@/components/ui/toast";
import { useI18n } from "@/i18n";
import { errorMessage } from "@/errors";
import { cn } from "@/lib/utils";
import { PlainButton } from "@/components/ui/plain-button";

export type HostRow = { id: string; name?: string; address?: string; connectionMode?: string };

const accessLevels: Array<{ value: string; zh: string; en: string; hint: [string, string] }> = [
  { value: "full", zh: "可修改", en: "Full", hint: ["可以查看；修改需要你确认", "Reads; changes need your approval"] },
  { value: "readonly", zh: "只读", en: "Read-only", hint: ["只能查看，任何修改都会被拒绝", "Reads only; every change is refused"] },
  { value: "off", zh: "关闭", en: "Off", hint: ["AI 完全不能访问这台主机", "The AI cannot reach this host at all"] },
];

/** Per-host AI access: full (changes with approval), read-only, or off. */
export function HostAccessTab() {
  const { tx, t } = useI18n();
  const { toast } = useToast();
  const [hosts, setHosts] = useState<HostRow[] | null>(null);
  const [policies, setPolicies] = useState<Record<string, string>>({});
  const [saving, setSaving] = useState("");
  useEffect(() => {
    Promise.all([v8Api.call<{ hosts: HostRow[] }>("GET", "/api/v8/hosts"), v8Api.call<{ policies: Record<string, string> }>("GET", "/api/v8/ai/host-policy")])
      .then(([hostList, policy]) => {
        setHosts(hostList.hosts || []);
        setPolicies(policy.policies || {});
      })
      .catch((error) => toast(tx("读取失败", "Load failed"), errorMessage(error, t)));
  }, [t, toast, tx]);
  async function change(hostId: string, value: string) {
    const next = { ...policies, [hostId]: value };
    if (value === "full") delete next[hostId];
    setSaving(hostId);
    try {
      const response = await v8Api.call<{ policies: Record<string, string> }>("PUT", "/api/v8/ai/host-policy", { policies: next });
      setPolicies(response.policies || {});
    } catch (error) {
      toast(tx("保存失败", "Save failed"), errorMessage(error, t));
    } finally {
      setSaving("");
    }
  }
  if (!hosts) return <Loader2 className="h-5 w-5 animate-spin text-muted-foreground" />;
  return (
    <div className="space-y-3">
      <p className="text-xs text-muted-foreground">{tx("按主机限制 AI：生产机建议设为「只读」或「关闭」。限制对 AI 助手、诊断、自动化和外部 MCP 客户端同样生效。", "Limit the AI per host; production hosts are best read-only or off. The limit applies to the assistant, diagnostics, automation and external MCP clients.")}</p>
      {!hosts.length && <p className="text-sm text-muted-foreground">{tx("还没有主机", "No hosts yet")}</p>}
      <div className="divide-y rounded-xl border">
        {hosts.map((host) => {
          const current = policies[host.id] || "full";
          return (
            <div key={host.id} className="flex flex-wrap items-center gap-3 px-3 py-2.5">
              <div className="min-w-0 flex-1">
                <p className="truncate text-sm font-medium">{host.name || host.address || host.id}</p>
                <p className="truncate text-xs text-muted-foreground">{host.address}{host.connectionMode ? ` · ${host.connectionMode}` : ""}</p>
              </div>
              <div role="radiogroup" aria-label={tx("AI 权限", "AI access")} className="inline-flex rounded-lg border bg-muted/40 p-0.5">
                {accessLevels.map((level) => (
                  <PlainButton key={level.value} type="button" role="radio" aria-checked={current === level.value} disabled={saving === host.id} title={tx(level.hint[0], level.hint[1])} onClick={() => current !== level.value && void change(host.id, level.value)} className={cn("h-7 rounded-md px-2.5 text-xs transition-colors", current === level.value ? (level.value === "off" ? "bg-destructive text-destructive-foreground" : level.value === "readonly" ? "bg-warning/90 text-background" : "bg-card text-foreground shadow-elev1") : "text-muted-foreground hover:text-foreground")}>
                    {tx(level.zh, level.en)}
                  </PlainButton>
                ))}
              </div>
            </div>
          );
        })}
      </div>
    </div>
  );
}

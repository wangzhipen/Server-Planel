// The Agent panel while the panel server cannot be reached (plan CA8): not a
// blank sheet but the recent conversations and runs kept on this computer,
// read-only, and a network check from this computer to the panel, so the
// question "is the panel down or is it my network?" has an answer.
import "@/i18n/pages/agent-offline";
import { statusText } from "@/i18n/status";
import { useMemo, useState } from "react";
import { ArrowLeft, CloudOff, Loader2, Network } from "lucide-react";
import { Button } from "@/components/ui/button";
import { PlainButton } from "@/components/ui/plain-button";
import { useI18n } from "@/i18n";
import { panelOrigin } from "@/lib/desktop";
import { cn } from "@/lib/utils";
import { readOffline, type OfflineConversation } from "@/lib/ai-offline-cache";
import { localToken, runNativeTool } from "@/desktop/shell/client-tool-host";

/** Where the check goes: the panel's host and port, never a path. */
export function panelTarget(origin: string) {
  try {
    const url = new URL(origin);
    const port = url.port || (url.protocol === "https:" ? "443" : "80");
    return { target: url.hostname, ports: [Number(port)] };
  } catch {
    return null;
  }
}

export function AgentOffline({ user }: { user: string }) {
  const { t } = useI18n();
  const cache = useMemo(() => readOffline(user), [user]);
  const [open, setOpen] = useState<OfflineConversation | null>(null);
  const [check, setCheck] = useState<{ busy: boolean; text: string; ok?: boolean }>({ busy: false, text: "" });
  const target = panelTarget(panelOrigin());
  async function runCheck() {
    if (!target) return;
    setCheck({ busy: true, text: "" });
    const outcome = await runNativeTool("local_net_check", localToken(), { ...target, trace: false });
    if (outcome.ok) setCheck({ busy: false, text: outcome.content || "", ok: true });
    else setCheck({ busy: false, text: outcome.error === "refused" ? t("agentOffline.refused") : t("agentOffline.failed", { error: outcome.error || "" }), ok: false });
  }
  const roleLabel = { user: t("agentOffline.you"), assistant: t("agentOffline.agent"), tool: t("agentOffline.tool"), note: "" };
  return (
    <div className="flex min-h-0 flex-1 flex-col overflow-y-auto p-3 text-xs" data-testid="agent-offline">
      <div className="rounded-lg border border-warning/40 bg-warning/5 p-3">
        <p className="flex items-center gap-1.5 text-sm font-semibold"><CloudOff className="h-4 w-4 text-warning" />{t("agentOffline.title")}</p>
        <p className="mt-1 text-muted-foreground">{t("agentOffline.hint")}</p>
        {target && (
          <div className="mt-2 space-y-1.5">
            <Button size="sm" variant="outline" disabled={check.busy} title={t("agentOffline.checkHint")} onClick={() => void runCheck()}>
              {check.busy ? <Loader2 className="h-3.5 w-3.5 animate-spin" /> : <Network className="h-3.5 w-3.5" />}{check.busy ? t("agentOffline.checking") : t("agentOffline.check")}
            </Button>
            {check.text && <pre className={cn("max-h-56 overflow-auto whitespace-pre-wrap break-words rounded-md border bg-background/80 p-2 font-mono text-micro leading-5", check.ok === false && "text-destructive")}>{check.text}</pre>}
          </div>
        )}
      </div>
      {open ? (
        <div className="mt-3 space-y-2">
          <PlainButton type="button" className="flex items-center gap-1 text-muted-foreground hover:text-foreground" onClick={() => setOpen(null)}><ArrowLeft className="h-3.5 w-3.5" />{t("agentOffline.back")}</PlainButton>
          <p className="text-sm font-medium">{open.title}</p>
          {open.messages.map((message, index) => (
            <div key={index} className={cn("rounded-lg px-2.5 py-2", message.role === "user" ? "bg-primary/10" : message.role === "tool" ? "border border-dashed text-muted-foreground" : "bg-muted/40")}>
              {roleLabel[message.role] && <p className="mb-0.5 text-micro font-medium text-muted-foreground">{roleLabel[message.role]}</p>}
              <p className="whitespace-pre-wrap break-words">{message.text}</p>
            </div>
          ))}
        </div>
      ) : (
        <>
          <p className="mt-3 font-medium">{t("agentOffline.conversations")}</p>
          {cache.conversations.length ? (
            <ul className="mt-1 space-y-0.5">
              {cache.conversations.map((item) => (
                <li key={item.id}><PlainButton type="button" className="w-full truncate rounded px-2 py-1.5 text-left hover:bg-muted" title={item.title} onClick={() => setOpen(item)}>{item.title || item.messages[0]?.text.slice(0, 60)}</PlainButton></li>
              ))}
            </ul>
          ) : <p className="mt-1 text-muted-foreground">{t("agentOffline.none")}</p>}
          {cache.runs.length > 0 && (
            <>
              <p className="mt-3 font-medium">{t("agentOffline.runs")}</p>
              <ul className="mt-1 space-y-0.5">
                {cache.runs.slice(0, 10).map((run) => <li key={run.id} className="flex items-center gap-2 px-2 py-1"><span className="min-w-0 flex-1 truncate" title={run.title}>{run.title}</span><span className="shrink-0 text-muted-foreground">{statusText(run.status, t)}</span></li>)}
              </ul>
            </>
          )}
        </>
      )}
    </div>
  );
}

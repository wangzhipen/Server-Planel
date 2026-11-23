// "Waiting for me" in the inbox (plan A2): the AI changes waiting for the
// signed-in user, wherever they were proposed. Each shows the same parts as
// the card in the conversation (action, host, risk, preview, undo) and is
// confirmed or declined here; a high-risk one asks a second time.
import "@/i18n/pages/ai-waiting";
import { useState } from "react";
import { Check, MessageSquare, ShieldAlert, X } from "lucide-react";
import { v8Api } from "@/api/v8";
import { Badge } from "@/components/ui/badge";
import { Button } from "@/components/ui/button";
import { PlainButton } from "@/components/ui/plain-button";
import { useConfirm } from "@/components/confirm-dialog";
import { useToast } from "@/components/ui/toast";
import { useServerText } from "@/components/ai-changes";
import { errorMessage } from "@/errors";
import { useI18n } from "@/i18n";
import { openAIConversation } from "@/lib/ask-ai";
import { decideInChat } from "@/lib/ai-card-decide";
import { inboxChanged } from "@/lib/inbox";
import { cn } from "@/lib/utils";

export type WaitingAction = {
  id: string;
  tool: string;
  hostId?: string;
  summary: string;
  risk: string;
  undo?: { available?: boolean; reason?: string };
  conversationId?: string;
  createdAt: string;
  expiresAt: string;
};

/** Opens the inbox on its waiting changes (the client's tray menu). */
export const OPEN_INBOX_EVENT = "server-panel:open-inbox";

export function loadWaiting(signal?: AbortSignal) {
  return v8Api.call<{ items?: WaitingAction[] }>("GET", "/api/v8/ai/waiting", undefined, { signal }).then((response) => response.items || []);
}

/** The time left before a waiting change is cancelled, coarse. */
export function waitingTimeLeft(expiresAt: string, now: number) {
  const minutes = Math.max(0, Math.round((Date.parse(expiresAt) - now) / 60000));
  return minutes >= 60 ? { unit: "hours" as const, n: Math.round(minutes / 60) } : { unit: "minutes" as const, n: minutes };
}

export function isHighRisk(item: Pick<WaitingAction, "risk">) {
  return item.risk.trim().toUpperCase() === "L3";
}

export function InboxWaiting({ items, hostName, highlight, onChanged, onOpen }: { items: WaitingAction[]; hostName: (id?: string) => string; highlight?: string; onChanged: () => void; onOpen: () => void }) {
  const { t } = useI18n();
  const { toast } = useToast();
  const serverText = useServerText();
  const [confirm, dialog] = useConfirm();
  const [busy, setBusy] = useState("");
  const now = Date.now();
  if (!items.length) return null;

  const settle = () => {
    inboxChanged();
    onChanged();
  };
  // The conversation open in this window answers its own card and carries
  // on (acceptance 2026-11-23, bugs 15 and 25); the chat asks again for a
  // high-risk change.
  const inChat = (item: WaitingAction, approve: boolean) => Boolean(item.conversationId) && decideInChat({ conversationId: item.conversationId || "", tool: item.tool, summary: item.summary, approve });
  const approve = async (item: WaitingAction) => {
    if (inChat(item, true)) {
      toast(t("aiWaiting.inChat"), serverText(item.summary));
      settle();
      return;
    }
    const highRisk = isHighRisk(item);
    if (highRisk && !(await confirm(t("aiWaiting.l3Message", { summary: serverText(item.summary) }), { title: t("aiWaiting.l3Title"), confirmLabel: t("aiWaiting.approve"), destructive: true, consequences: item.undo?.available === false ? [t("aiWaiting.l3Consequence")] : undefined }))) return;
    setBusy(item.id);
    try {
      const response = await v8Api.call<{ action?: { status?: string; error?: string } }>("POST", `/api/v8/ai/waiting/${encodeURIComponent(item.id)}/confirm`, { highRisk });
      const action = response.action || {};
      if (action.status === "success") toast(t("aiWaiting.done"), serverText(item.summary));
      else toast(t("aiWaiting.failed", { error: serverText(String(action.error || "")) }), serverText(item.summary));
    } catch (error) {
      toast(t("aiWaiting.gone"), errorMessage(error, t));
    } finally {
      setBusy("");
      settle();
    }
  };
  const decline = async (item: WaitingAction) => {
    if (inChat(item, false)) {
      toast(t("aiWaiting.rejected"), serverText(item.summary));
      // Declined by its own id too, should the chat have taken a look-alike card.
      window.setTimeout(() => { void v8Api.call("POST", `/api/v8/ai/waiting/${encodeURIComponent(item.id)}/reject`).catch(() => undefined).finally(settle); }, 1500);
      return;
    }
    setBusy(item.id);
    try {
      await v8Api.call("POST", `/api/v8/ai/waiting/${encodeURIComponent(item.id)}/reject`);
      toast(t("aiWaiting.rejected"), serverText(item.summary));
    } catch (error) {
      toast(t("aiWaiting.gone"), errorMessage(error, t));
    } finally {
      setBusy("");
      settle();
    }
  };
  return (
    <section aria-label={t("aiWaiting.title", { n: items.length })}>
      <p className="bg-warning/10 px-4 py-1.5 text-micro font-medium text-warning">{t("aiWaiting.title", { n: items.length })}</p>
      <ul className="divide-y">
        {items.slice(0, 5).map((item) => {
          const highRisk = isHighRisk(item);
          const left = waitingTimeLeft(item.expiresAt, now);
          const host = hostName(item.hostId);
          return (
            <li key={item.id} className={cn("space-y-1.5 px-4 py-2.5", highlight === item.id && "bg-warning/5")}>
              <div className="flex items-center gap-2 text-xs">
                <ShieldAlert className={cn("h-3.5 w-3.5 shrink-0", highRisk ? "text-destructive" : "text-warning")} aria-hidden />
                <span className="min-w-0 flex-1 truncate font-medium">{item.tool}{host ? ` · ${host}` : ""}</span>
                {highRisk ? <Badge variant="danger">{t("aiWaiting.l3")}</Badge> : <Badge variant="warning">{item.risk}</Badge>}
              </div>
              <pre className="max-h-28 overflow-auto whitespace-pre-wrap break-words rounded-md bg-muted/40 p-1.5 font-mono text-micro leading-4">{serverText(item.summary)}</pre>
              <p className="text-micro text-muted-foreground">
                {item.undo?.available === false && item.undo.reason ? t("aiWaiting.noUndo", { reason: serverText(item.undo.reason) }) : item.undo?.available ? t("aiWaiting.canUndo") : null}
                {item.undo ? " · " : ""}
                {t("aiWaiting.expiresIn", { time: t(`aiWaiting.${left.unit}`, { n: left.n }) })}
              </p>
              <div className="flex items-center gap-2">
                <Button size="sm" className="h-7 px-2 text-xs" variant={highRisk ? "destructive" : "default"} disabled={Boolean(busy)} onClick={() => void approve(item)}><Check className="h-3.5 w-3.5" />{t("aiWaiting.approve")}</Button>
                <Button size="sm" className="h-7 px-2 text-xs" variant="outline" disabled={Boolean(busy)} onClick={() => void decline(item)}><X className="h-3.5 w-3.5" />{t("aiWaiting.reject")}</Button>
                {item.conversationId && (
                  <PlainButton type="button" className="ml-auto inline-flex items-center gap-1 text-micro text-primary hover:underline" onClick={() => { onOpen(); openAIConversation(item.conversationId!); }}>
                    <MessageSquare className="h-3 w-3" />{t("aiWaiting.openConversation")}
                  </PlainButton>
                )}
              </div>
            </li>
          );
        })}
        {items.length > 5 && <li className="px-4 py-2 text-xs text-muted-foreground">{t("aiWaiting.more", { n: items.length - 5 })}</li>}
      </ul>
      {dialog}
    </section>
  );
}

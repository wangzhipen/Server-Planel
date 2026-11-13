// Agent task settings (plan A7): trigger, what a run may do, its token
// budget, saving results to the knowledge base and the webhook secret.
import "@/i18n/pages/agent-tasks";
import { useState } from "react";
import { Copy, KeyRound, Loader2 } from "lucide-react";
import { v8Api } from "@/api/v8";
import { Badge } from "@/components/ui/badge";
import { Button } from "@/components/ui/button";
import { Checkbox } from "@/components/ui/checkbox";
import { Input } from "@/components/ui/input";
import { Select } from "@/components/ui/select";
import { useToast } from "@/components/ui/toast";
import { useConfirm } from "@/components/confirm-dialog";
import { useI18n } from "@/i18n";
import { errorMessage } from "@/errors";
import { copyText } from "@/lib/clipboard";

export const taskTriggers = ["schedule", "manual", "task_failed", "deploy_done", "backup_failed", "cert_expiring", "host_added", "alert", "webhook"] as const;
export type TaskTrigger = (typeof taskTriggers)[number];
export type TaskAutonomy = "readonly" | "confirm" | "auto";

export type AgentFields = { trigger?: TaskTrigger; autonomy?: TaskAutonomy; maxTokens?: number; knowledge?: boolean; hasWebhook?: boolean };

/** What a task may do for a trigger: a webhook never runs changes by itself. */
export function allowedAutonomies(trigger: TaskTrigger): TaskAutonomy[] {
  return trigger === "webhook" ? ["readonly", "confirm"] : ["readonly", "confirm", "auto"];
}

/** Changes the trigger, lowering what the task may do when it no longer fits. */
export function withTrigger<T extends AgentFields>(draft: T, trigger: TaskTrigger): T {
  const autonomy = draft.autonomy || "readonly";
  return { ...draft, trigger, autonomy: allowedAutonomies(trigger).includes(autonomy) ? autonomy : "confirm" };
}

const field = "h-9 rounded-md border bg-background px-3 text-sm";

export function TaskAgentFields<T extends AgentFields>({ draft, onChange }: { draft: T; onChange: (next: T) => void }) {
  const { t } = useI18n();
  const trigger = draft.trigger || "schedule";
  const autonomies = allowedAutonomies(trigger);
  return (
    <div className="space-y-2 text-sm">
      <div className="flex flex-wrap items-center gap-2">
        <label className="inline-flex items-center gap-1.5">
          <span className="text-muted-foreground">{t("agentTasks.trigger")}</span>
          <Select className={field} value={trigger} onChange={(event) => onChange(withTrigger(draft, event.target.value as TaskTrigger))}>
            {taskTriggers.map((item) => <option key={item} value={item}>{t(`agentTasks.triggers.${item}`)}</option>)}
          </Select>
        </label>
        <label className="inline-flex items-center gap-1.5">
          <span className="text-muted-foreground">{t("agentTasks.autonomy")}</span>
          <Select className={field} value={draft.autonomy || "readonly"} onChange={(event) => onChange({ ...draft, autonomy: event.target.value as TaskAutonomy })}>
            {autonomies.map((item) => <option key={item} value={item}>{t(`agentTasks.autonomies.${item}`)}</option>)}
          </Select>
        </label>
        <label className="inline-flex items-center gap-1.5" title={t("agentTasks.maxTokensHint")}>
          <span className="text-muted-foreground">{t("agentTasks.maxTokens")}</span>
          <Input type="number" min={0} max={5000000} step={10000} className={`w-28 ${field}`} value={draft.maxTokens || 0} onChange={(event) => onChange({ ...draft, maxTokens: Math.max(0, Number(event.target.value) || 0) })} />
        </label>
        <label className="inline-flex items-center gap-1.5">
          <Checkbox checked={Boolean(draft.knowledge)} onChange={(event) => onChange({ ...draft, knowledge: event.target.checked })} />
          {t("agentTasks.knowledge")}
        </label>
      </div>
      {(draft.autonomy || "readonly") !== "readonly" && <p className="text-xs text-muted-foreground">{t("agentTasks.autonomyHint")}</p>}
    </div>
  );
}

/** The webhook secret of a saved webhook task: created on request and shown once. */
export function TaskWebhook({ taskId, hasWebhook, onCreated }: { taskId?: string; hasWebhook?: boolean; onCreated: () => void }) {
  const { t } = useI18n();
  const { toast } = useToast();
  const [confirm, confirmDialog] = useConfirm();
  const [busy, setBusy] = useState(false);
  const [issued, setIssued] = useState<{ secret: string; path: string } | null>(null);
  if (!taskId) return <p className="text-xs text-muted-foreground">{t("agentTasks.webhookSaveFirst")}</p>;
  async function create() {
    if (hasWebhook && !(await confirm(t("agentTasks.webhookRotateConfirm"), { destructive: true, confirmLabel: t("agentTasks.webhookRotate") }))) return;
    setBusy(true);
    try {
      const response = await v8Api.call<{ secret: string; path: string }>("POST", `/api/v8/ai/tasks/${encodeURIComponent(taskId || "")}/webhook`);
      setIssued({ secret: response.secret, path: response.path });
      onCreated();
    } catch (error) {
      toast(t("agentTasks.webhookCreate"), errorMessage(error, t));
    } finally {
      setBusy(false);
    }
  }
  const url = `${window.location.origin}${issued?.path || `/hooks/ai/${taskId}`}`;
  return (
    <div className="space-y-2 rounded-lg bg-muted/40 p-2 text-xs">
      {confirmDialog}
      <div className="flex flex-wrap items-center gap-2">
        {hasWebhook && !issued && <Badge variant="success">{t("agentTasks.webhookReady")}</Badge>}
        <Button size="sm" variant="outline" disabled={busy} onClick={() => void create()}>{busy ? <Loader2 className="h-3.5 w-3.5 animate-spin" /> : <KeyRound className="h-3.5 w-3.5" />}{hasWebhook || issued ? t("agentTasks.webhookRotate") : t("agentTasks.webhookCreate")}</Button>
      </div>
      {issued && (
        <div className="space-y-1">
          <p className="font-medium">{t("agentTasks.webhookOnce")}</p>
          <div className="flex items-center gap-2">
            <code className="min-w-0 flex-1 break-all rounded bg-background px-2 py-1">{issued.secret}</code>
            <Button size="sm" variant="ghost" onClick={() => void copyText(issued.secret).then(() => toast(t("agentTasks.copied")))}><Copy className="h-3.5 w-3.5" />{t("agentTasks.copy")}</Button>
            <Button size="sm" variant="ghost" onClick={() => setIssued(null)}>{t("agentTasks.close")}</Button>
          </div>
        </div>
      )}
      <p className="break-all text-muted-foreground">{t("agentTasks.webhookHow", { url })}</p>
    </div>
  );
}

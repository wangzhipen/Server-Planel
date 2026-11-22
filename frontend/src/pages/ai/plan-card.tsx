// The plan the assistant brings back in plan mode (plan_present, DA6/DA7):
// read it, edit it if you like, then go ahead (approve each or accept edits)
// with your version, or send it back to be rewritten.
import { useState } from "react";
import { Check, ClipboardList, FilePen, Pencil, Play, Undo2 } from "lucide-react";
import { useI18n } from "@/i18n";
import "@/i18n/pages/ai-permissions";
import { Badge } from "@/components/ui/badge";
import { Button } from "@/components/ui/button";
import { Textarea } from "@/components/ui/textarea";
import { AIMessageContent } from "@/components/ai-message/message-content";
import { record, type ToolCall } from "@/pages/ai/transcript";

/** The plan text to send with the approval: only a plan the person changed. */
export function editedPlan(original: string, draft: string | null): string | undefined {
  if (draft === null) return undefined;
  const text = draft.trim();
  return text && text !== original.trim() ? text : undefined;
}

export function PlanCard({ tool, latest, busy, onRun, onRefine }: { tool: ToolCall; latest: boolean; busy: boolean; onRun: (mode: "default" | "acceptEdits", plan?: string) => void; onRefine: () => void }) {
  const { t } = useI18n();
  const data = record(tool.result);
  const title = String(data.title || "") || t("aiPermissions.planTitle");
  const plan = String(data.plan || "");
  // null: not edited; a string: the person's version.
  const [draft, setDraft] = useState<string | null>(null);
  const [editing, setEditing] = useState(false);
  const changed = editedPlan(plan, draft);
  const shown = changed ?? plan;
  return (
    <div className="w-full max-w-2xl rounded-xl border border-info/40 bg-info/5 text-sm" data-testid="plan-card">
      <div className="flex items-center gap-2 px-3 py-2">
        <ClipboardList className="h-4 w-4 shrink-0 text-info" />
        <span className="min-w-0 flex-1 truncate font-medium">{title}</span>
        {changed && <Badge variant="outline">{t("aiPermissions.planEdited")}</Badge>}
        {latest && <Badge variant="secondary">{t("aiPermissions.planWaiting")}</Badge>}
      </div>
      <div className="max-h-[28rem] overflow-y-auto border-t border-info/20 px-3 py-2">
        {editing ? (
          <Textarea
            autoFocus
            aria-label={t("aiPermissions.planEdit")}
            data-testid="plan-editor"
            value={draft ?? plan}
            rows={Math.min(18, Math.max(6, (draft ?? plan).split("\n").length + 1))}
            onChange={(event) => setDraft(event.target.value)}
            onKeyDown={(event) => { if (event.key === "Escape") setEditing(false); }}
            className="w-full resize-y font-mono text-xs leading-5"
          />
        ) : (
          <AIMessageContent content={shown} bare />
        )}
      </div>
      {latest && (
        <div className="flex flex-wrap gap-2 border-t border-info/20 px-3 py-2">
          <Button size="sm" disabled={busy} onClick={() => { setEditing(false); onRun("default", changed); }}><Play className="h-3.5 w-3.5" />{t("aiPermissions.planRun")}</Button>
          <Button size="sm" variant="outline" disabled={busy} onClick={() => { setEditing(false); onRun("acceptEdits", changed); }}><FilePen className="h-3.5 w-3.5" />{t("aiPermissions.planRunEdits")}</Button>
          {editing ? (
            <Button size="sm" variant="outline" disabled={busy} onClick={() => setEditing(false)}><Check className="h-3.5 w-3.5" />{t("aiPermissions.planEditDone")}</Button>
          ) : (
            <Button size="sm" variant="outline" disabled={busy} data-testid="plan-edit" onClick={() => setEditing(true)}><Pencil className="h-3.5 w-3.5" />{t("aiPermissions.planEdit")}</Button>
          )}
          {changed && !editing && <Button size="sm" variant="ghost" disabled={busy} onClick={() => setDraft(null)}>{t("aiPermissions.planEditCancel")}</Button>}
          <Button size="sm" variant="ghost" disabled={busy} onClick={onRefine}><Undo2 className="h-3.5 w-3.5" />{t("aiPermissions.planRefine")}</Button>
        </div>
      )}
    </div>
  );
}

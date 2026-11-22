// The plan the assistant brings back in plan mode (plan_present, DA6): read
// it, then go ahead (approve each or accept edits) or ask for changes.
import { ClipboardList, FilePen, Pencil, Play } from "lucide-react";
import { useI18n } from "@/i18n";
import "@/i18n/pages/ai-permissions";
import { Badge } from "@/components/ui/badge";
import { Button } from "@/components/ui/button";
import { AIMessageContent } from "@/components/ai-message/message-content";
import { record, type ToolCall } from "@/pages/ai/transcript";

export function PlanCard({ tool, latest, busy, onRun, onRefine }: { tool: ToolCall; latest: boolean; busy: boolean; onRun: (mode: "default" | "acceptEdits") => void; onRefine: () => void }) {
  const { t } = useI18n();
  const data = record(tool.result);
  const title = String(data.title || "") || t("aiPermissions.planTitle");
  const plan = String(data.plan || "");
  return (
    <div className="w-full max-w-2xl rounded-xl border border-info/40 bg-info/5 text-sm" data-testid="plan-card">
      <div className="flex items-center gap-2 px-3 py-2">
        <ClipboardList className="h-4 w-4 shrink-0 text-info" />
        <span className="min-w-0 flex-1 truncate font-medium">{title}</span>
        {latest && <Badge variant="secondary">{t("aiPermissions.planWaiting")}</Badge>}
      </div>
      <div className="max-h-[28rem] overflow-y-auto border-t border-info/20 px-3 py-2">
        <AIMessageContent content={plan} bare />
      </div>
      {latest && (
        <div className="flex flex-wrap gap-2 border-t border-info/20 px-3 py-2">
          <Button size="sm" disabled={busy} onClick={() => onRun("default")}><Play className="h-3.5 w-3.5" />{t("aiPermissions.planRun")}</Button>
          <Button size="sm" variant="outline" disabled={busy} onClick={() => onRun("acceptEdits")}><FilePen className="h-3.5 w-3.5" />{t("aiPermissions.planRunEdits")}</Button>
          <Button size="sm" variant="ghost" disabled={busy} onClick={onRefine}><Pencil className="h-3.5 w-3.5" />{t("aiPermissions.planRefine")}</Button>
        </div>
      )}
    </div>
  );
}

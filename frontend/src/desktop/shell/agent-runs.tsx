// The Agent panel's run list (plan CA4): what the assistant is doing, what
// waits for a confirmation and what finished. Runs happen on the panel, so
// they continue while the window is closed; picking one opens its
// conversation in the panel.
import "@/i18n/pages/agent-dock";
import { useEffect, useState } from "react";
import { ChevronDown, ChevronRight } from "lucide-react";
import { v8Api } from "@/api/v8";
import { PlainButton } from "@/components/ui/plain-button";
import { useRunStatusText } from "@/components/ai-runs";
import { useV8Query } from "@/hooks/use-v8-query";
import { useI18n } from "@/i18n";
import { openAIConversation } from "@/lib/ask-ai";
import { groupRuns, parseRuns, runChecklist, type RunGroup } from "@/lib/ai-runs";
import { cn } from "@/lib/utils";
import { rememberRuns } from "@/lib/ai-offline-cache";

const shownKey = "server-panel:agent-runs-open";
const POLL_MS = 15_000;
const PER_GROUP = 6;

function storedOpen() {
  try { return window.localStorage.getItem(shownKey) !== "0"; } catch { return true; }
}

export function AgentRuns({ active, user }: { active: boolean; user: string }) {
  const { t } = useI18n();
  const statusText = useRunStatusText();
  const [open, setOpen] = useState(storedOpen);
  const [group, setGroup] = useState<RunGroup>("active");
  const [tick, setTick] = useState(0);
  useEffect(() => {
    try { window.localStorage.setItem(shownKey, open ? "1" : "0"); } catch { /* A convenience. */ }
  }, [open]);
  useEffect(() => {
    if (!active) return;
    const timer = window.setInterval(() => setTick((value) => value + 1), POLL_MS);
    return () => window.clearInterval(timer);
  }, [active]);
  // The same list as the task center's AI card, so the two share one request.
  const runs = useV8Query("ai-run-history", () => v8Api.call<unknown>("GET", "/api/v8/ai/run-history?limit=30").then(parseRuns), [], { refresh: tick, enabled: active, retry: 0 });
  // Kept for when the panel cannot be reached (plan CA8).
  useEffect(() => {
    if (runs.data) rememberRuns(user, runs.data.map((run) => ({ id: run.id, title: run.title, status: run.status, at: run.updatedAt || run.startedAt, conversationId: run.conversationId })));
  }, [runs.data, user]);
  const now = Date.now();
  const groups = groupRuns(runs.data || [], now);
  // Something waiting for the user comes first.
  useEffect(() => {
    if (groups.waiting.length && group === "active" && !groups.active.length) setGroup("waiting");
  }, [groups.waiting.length, groups.active.length, group]);
  const list = groups[group].slice(0, PER_GROUP);
  const tabs: Array<{ key: RunGroup; label: string }> = [
    { key: "active", label: t("agentDock.runs.active", { n: groups.active.length }) },
    { key: "waiting", label: t("agentDock.runs.waiting", { n: groups.waiting.length }) },
    { key: "done", label: t("agentDock.runs.done") },
  ];
  return (
    <section className="shrink-0 border-b border-border/70 text-xs" aria-label={t("agentDock.runs.title")}>
      <div className="flex h-8 items-center gap-1 px-2">
        <PlainButton type="button" aria-expanded={open} title={open ? t("agentDock.runs.hide") : t("agentDock.runs.show")} className="flex items-center gap-1 rounded px-1 py-0.5 font-medium hover:bg-muted" onClick={() => setOpen((value) => !value)}>
          {open ? <ChevronDown className="h-3.5 w-3.5" /> : <ChevronRight className="h-3.5 w-3.5" />}{t("agentDock.runs.title")}
        </PlainButton>
        <div role="tablist" className="ml-auto flex items-center gap-0.5">
          {tabs.map((tab) => (
            <PlainButton key={tab.key} type="button" role="tab" aria-selected={group === tab.key} className={cn("rounded px-1.5 py-0.5", group === tab.key ? "bg-primary/10 text-foreground" : "text-muted-foreground hover:text-foreground", tab.key === "waiting" && groups.waiting.length > 0 && "text-warning")} onClick={() => { setGroup(tab.key); setOpen(true); }}>{tab.label}</PlainButton>
          ))}
        </div>
      </div>
      {open && (
        <div className="max-h-44 overflow-auto px-2 pb-2">
          {list.length === 0 ? <p className="px-1 py-1 text-muted-foreground" title={t("agentDock.runs.background")}>{t("agentDock.runs.empty")}</p> : (
            <ul className="space-y-0.5">
              {list.map((run) => {
                const checklist = runChecklist(run);
                return (
                  <li key={run.id}>
                    <PlainButton type="button" disabled={!run.conversationId} title={t("agentDock.runs.open", { title: run.title || run.id })} className="flex w-full min-w-0 items-center gap-2 rounded px-1.5 py-1 text-left hover:bg-muted disabled:opacity-60" onClick={() => openAIConversation(run.conversationId || "")}>
                      <span className="min-w-0 flex-1 truncate">{run.title || run.id}</span>
                      {checklist && <span className="num shrink-0 text-muted-foreground">{checklist.done}/{checklist.total}</span>}
                      <span className="shrink-0 text-muted-foreground">{statusText(run, now)}</span>
                    </PlainButton>
                  </li>
                );
              })}
            </ul>
          )}
        </div>
      )}
    </section>
  );
}

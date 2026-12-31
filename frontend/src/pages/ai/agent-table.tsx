// Sub-agents (DA5): the agent_task card in the transcript (one row per
// sub-agent with its conclusion) and the work panel's live list, where a
// running one can be stopped on its own.
import "@/i18n/pages/ai-agents";
import "@/i18n/pages/ai-git";
import { useState } from "react";
import { Bot, ChevronDown, ChevronRight, GitBranch, Loader2, PencilLine, Square } from "lucide-react";
import { v8Api } from "@/api/v8";
import { Badge } from "@/components/ui/badge";
import { PlainButton } from "@/components/ui/plain-button";
import { useToast } from "@/components/ui/toast";
import { useServerText } from "@/components/ai-changes";
import { errorMessage } from "@/errors";
import { useI18n } from "@/i18n";
import { formatDuration } from "@/lib/formatters";
import { agentActive, agentResultRows, type AgentStatus, type PanelAgent } from "@/lib/ai-side-panel";
import { tokenLabel } from "@/pages/ai/transcript";

const statusVariant: Record<AgentStatus, "warning" | "danger" | "secondary" | "default"> = { queued: "secondary", running: "default", done: "secondary", failed: "danger", stopped: "secondary", over_budget: "warning", timeout: "danger" };

/** agent_task's result: each sub-agent's status and its conclusion. */
export function AgentTable({ result }: { result: unknown }) {
  const { t } = useI18n();
  const serverText = useServerText();
  const rows = agentResultRows(result);
  const [opened, setOpened] = useState<string | null>(rows.length === 1 ? rows[0].id : null);
  if (!rows.length) return null;
  const tokens = rows.reduce((sum, row) => sum + row.tokens, 0);
  return (
    <div className="space-y-1.5 border-t border-border/60 px-3 py-2" data-testid="agent-table">
      <p className="flex flex-wrap items-center gap-2 text-muted-foreground">
        <span className="font-medium text-foreground">{t("aiAgents.title", { total: rows.length })}</span>
        {rows.some((row) => row.truncated) && <Badge variant="secondary">{t("aiAgents.shortened")}</Badge>}
        <span className="ml-auto">{t("aiAgents.tokens", { tokens: tokenLabel(tokens) })}</span>
      </p>
      <ul className="divide-y divide-border/40">
        {rows.map((row) => {
          const open = opened === row.id;
          return (
            <li key={row.id} className="py-1">
              <PlainButton type="button" className="flex w-full min-w-0 items-center gap-2 rounded text-left hover:bg-muted/60 md:min-h-0" aria-expanded={open} onClick={() => setOpened(open ? null : row.id)}>
                {open ? <ChevronDown className="h-3.5 w-3.5 shrink-0 text-muted-foreground" /> : <ChevronRight className="h-3.5 w-3.5 shrink-0 text-muted-foreground" />}
                <Badge variant={statusVariant[row.status]} className="shrink-0">{t(`aiAgents.statuses.${row.status}`)}</Badge>
                <span className="shrink-0 font-mono text-micro text-muted-foreground">{row.agent}</span>
                <span className="min-w-0 flex-1 truncate" title={row.title}>{row.title}</span>
                <span className="shrink-0 tabular-nums text-micro text-muted-foreground">{tokenLabel(row.tokens)} · {formatDuration(row.elapsedMs / 1000)}</span>
              </PlainButton>
              {row.worktree && <p className="ml-5 mt-0.5 inline-flex items-center gap-1 text-micro text-muted-foreground" title={t("aiGit.agentWorktree")}><GitBranch className="h-3 w-3" /><span className="font-mono">{row.worktree.branch}</span></p>}
              {row.error && <p className="ml-5 mt-0.5 text-micro text-warning">{serverText(row.error)}</p>}
              {open && (
                <div className="ml-5 mt-1 rounded-md bg-muted/50 px-2 py-1.5">
                  <p className="max-h-72 overflow-auto whitespace-pre-wrap break-words text-xs leading-5">{row.answer || (!row.truncated && t("aiAgents.noAnswer"))}</p>
                </div>
              )}
            </li>
          );
        })}
      </ul>
    </div>
  );
}

/** The work panel's list of the latest run's sub-agents. */
export function PanelAgents({ agents, conversationId, onChanged, now }: { agents: PanelAgent[]; conversationId: string; onChanged: () => void; now: number }) {
  const { t } = useI18n();
  const { toast } = useToast();
  const serverText = useServerText();
  const [stopping, setStopping] = useState("");
  async function stop(agent: PanelAgent) {
    setStopping(agent.id);
    try {
      await v8Api.call("POST", `/api/v8/ai/conversations/${encodeURIComponent(conversationId)}/agents/${encodeURIComponent(agent.id)}/stop`);
      toast(t("aiAgents.stopped"), agent.title);
      onChanged();
    } catch (error) {
      toast(t("aiAgents.stopFailed"), errorMessage(error, t));
    } finally {
      setStopping("");
    }
  }
  return (
    <ul className="space-y-1.5 text-xs" data-testid="side-panel-agents">
      {agents.map((agent) => {
        const active = agentActive(agent);
        const started = Date.parse(agent.startedAt);
        const ended = agent.finishedAt ? Date.parse(agent.finishedAt) : now;
        const seconds = Number.isFinite(started) ? Math.max(0, (ended - started) / 1000) : 0;
        return (
          <li key={agent.id} className="rounded-md border border-border/60 px-2 py-1.5">
            <div className="flex min-w-0 items-center gap-1.5">
              {agent.status === "running" ? <Loader2 className="h-3.5 w-3.5 shrink-0 animate-spin text-primary" /> : <Bot className="h-3.5 w-3.5 shrink-0 text-muted-foreground" />}
              <span className="min-w-0 flex-1 truncate font-medium text-foreground/90" title={agent.title}>{agent.title}</span>
              {active && (
                <PlainButton type="button" className="inline-flex shrink-0 items-center gap-1 rounded px-1 text-muted-foreground hover:bg-muted hover:text-destructive md:min-h-0" title={t("aiAgents.stopTitle")} aria-label={t("aiAgents.stopTitle")} disabled={stopping === agent.id} onClick={() => void stop(agent)}>
                  <Square className="h-3 w-3" />{t("aiAgents.stop")}
                </PlainButton>
              )}
            </div>
            <div className="mt-1 flex flex-wrap items-center gap-x-2 gap-y-0.5 text-micro text-muted-foreground">
              <Badge variant={statusVariant[agent.status]}>{t(`aiAgents.statuses.${agent.status}`)}</Badge>
              <span className="font-mono">{agent.agent}</span>
              {agent.writes && <span className="inline-flex items-center gap-0.5"><PencilLine className="h-3 w-3" />{t("aiAgents.writes")}</span>}
              {agent.worktree && <span className="inline-flex min-w-0 items-center gap-0.5" title={t("aiGit.agentWorktree")}><GitBranch className="h-3 w-3 shrink-0" /><span className="truncate font-mono">{agent.worktree.branch}</span></span>}
              <span className="tabular-nums">{t("aiAgents.steps", { n: agent.tools })}</span>
              <span className="tabular-nums">{tokenLabel(agent.tokens)}{agent.budget > 0 ? ` / ${tokenLabel(agent.budget)}` : ""}</span>
              {agent.status !== "queued" && <span className="tabular-nums">{formatDuration(seconds)}</span>}
            </div>
            {active && agent.lastTool && <p className="mt-0.5 truncate font-mono text-micro text-muted-foreground">{t("aiAgents.doing", { tool: agent.lastTool })}</p>}
            {agent.error && <p className="mt-0.5 text-micro text-warning">{serverText(agent.error)}</p>}
          </li>
        );
      })}
    </ul>
  );
}

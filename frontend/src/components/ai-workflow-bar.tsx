import { useEffect, useState } from "react";
import { CheckCircle2, Download, Pause, Play, RefreshCw, RotateCcw, ShieldCheck } from "lucide-react";

import { v8Api } from "@/api/v8";
import { Badge } from "@/components/ui/badge";
import { Button } from "@/components/ui/button";
import { Checkbox } from "@/components/ui/checkbox";
import { useToast } from "@/components/ui/toast";
import { errorMessage } from "@/errors";
import { useV8Query } from "@/hooks/use-v8-query";
import { useI18n, translate } from "@/i18n";
import "@/i18n/pages/ai-workflow-bar";

type WorkflowStep = {
  index: number;
  id: string;
  title: string;
  tool?: string;
  risk: string;
  status: string;
  verifyStatus?: string;
  verifyNote?: string;
  error?: string;
};

type AgentWorkflow = {
  id: string;
  goal: string;
  scenario?: string;
  status: string;
  currentStep: number;
  contract: {
    approved: boolean;
    maxRisk: string;
    autoRollback: boolean;
  };
  steps: WorkflowStep[];
  updatedAt: string;
};

const ACTIVE_STATES = new Set(["planned", "waiting_approval", "running", "verifying", "paused"]);

function statusBadge(status: string) {
  switch (status) {
    case "waiting_approval":
      return <Badge variant="warning">{translate("ai-workflow-bar.awaitingApproval")}</Badge>;
    case "running":
      return <Badge variant="default">{translate("ai-workflow-bar.running")}</Badge>;
    case "verifying":
      return <Badge variant="outline">{translate("ai-workflow-bar.verifying")}</Badge>;
    case "paused":
      return <Badge variant="secondary">{translate("ai-workflow-bar.paused")}</Badge>;
    case "succeeded":
      return <Badge variant="success">{translate("ai-workflow-bar.succeeded")}</Badge>;
    case "rolled_back":
      return <Badge variant="warning">{translate("ai-workflow-bar.rolledBack")}</Badge>;
    case "failed":
      return <Badge variant="danger">{translate("ai-workflow-bar.failed")}</Badge>;
    default:
      return <Badge variant="secondary">{status}</Badge>;
  }
}

/**
 * Compact live control bar for durable AI Agent workflows (Stage 1):
 * shows active multi-step execution progress, post-action verification badges,
 * and 1-click Approve Contract / Pause / Resume / Rollback controls.
 * Renders nothing when there are no active workflows.
 */
export function AIWorkflowBar({ conversationId }: { conversationId?: string }) {
  const { t } = useI18n();
  const { toast } = useToast();
  const [busyId, setBusyId] = useState("");
  const [sandboxFirst, setSandboxFirst] = useState(false);
  const query = useV8Query(
    `ai-workflows:${conversationId || "all"}`,
    async (signal) =>
      (
        await v8Api.call<{ workflows: AgentWorkflow[] }>("GET", "/api/v8/ai/workflows", undefined, {
          signal,
          query: conversationId ? { conversationId } : undefined,
        })
      ).workflows || [],
    [conversationId],
  );

  const active = (query.data || []).find((wf) => ACTIVE_STATES.has(wf.status));
  const isLive = Boolean(active && (active.status === "running" || active.status === "verifying"));
  useEffect(() => {
    if (!isLive) return;
    const timer = window.setInterval(() => {
      query.reload();
    }, 4000);
    return () => window.clearInterval(timer);
  }, [isLive, query]);
  if (!active) return null;

  const doneCount = active.steps.filter((s) => s.status === "succeeded" || s.status === "skipped").length;
  const runAction = async (action: "approve" | "pause" | "resume" | "rollback") => {
    setBusyId(active.id);
    try {
      const body =
        action === "approve"
          ? { maxRisk: "L2", autoRollback: true, sandboxFirst, timeoutSeconds: 900 }
          : action === "rollback"
            ? { reason: "operator requested rollback" }
            : undefined;
      await v8Api.call("POST", `/api/v8/ai/workflows/${encodeURIComponent(active.id)}/${action}`, body);
      toast(
        action === "approve"
          ? translate("ai-workflow-bar.approvedExecutionContractMax")
          : action === "pause"
            ? translate("ai-workflow-bar.workflowPaused")
            : action === "resume"
              ? translate("ai-workflow-bar.workflowResumed")
              : translate("ai-workflow-bar.workflowRolledBack"),
      );
      query.reload();
    } catch (reason) {
      toast(errorMessage(reason, t), "error");
    } finally {
      setBusyId("");
    }
  };

  const exportEval = async () => {
    setBusyId(active.id);
    try {
      const res = await v8Api.call<{ scenario: unknown }>(
        "POST",
        `/api/v8/ai/workflows/${encodeURIComponent(active.id)}/export-eval`,
        {},
      );
      const blob = new Blob([JSON.stringify(res.scenario, null, 2)], { type: "application/json;charset=utf-8" });
      const url = URL.createObjectURL(blob);
      const a = document.createElement("a");
      a.href = url;
      a.download = `aieval-${active.id.slice(0, 8)}.json`;
      a.click();
      URL.revokeObjectURL(url);
      toast(translate("ai-workflow-bar.exportedScrubbedRegressionEval"));
    } catch (reason) {
      toast(errorMessage(reason, t), "error");
    } finally {
      setBusyId("");
    }
  };

  return (
    <div className="shrink-0 space-y-1.5 border-b border-border/70 bg-primary/5 px-3 py-2 text-xs">
      <div className="flex flex-wrap items-center gap-1.5">
        {statusBadge(active.status)}
        <span className="min-w-0 flex-1 truncate font-medium" title={active.goal}>
          {active.goal}
        </span>
        <span className="num text-micro text-muted-foreground">
          {doneCount}/{active.steps.length}
        </span>
        <Button size="sm" variant="ghost" className="h-6 w-6 p-0" onClick={query.reload} aria-label={translate("ai-workflow-bar.refresh")}>
          <RefreshCw className="h-3 w-3" />
        </Button>
      </div>
      <div className="flex flex-wrap items-center gap-1">
        {active.steps.map((step) => (
          <span
            key={step.id}
            title={step.verifyNote || step.title}
            className={`inline-flex items-center gap-1 rounded px-1.5 py-0.5 text-micro ${
              step.status === "succeeded"
                ? "bg-success/15 text-success"
                : step.status === "failed"
                  ? "bg-destructive/15 text-destructive"
                  : step.status === "running" || step.status === "verifying"
                    ? "bg-primary/15 text-primary font-medium"
                    : "bg-muted text-muted-foreground"
            }`}
          >
            {step.verifyStatus === "passed" && <CheckCircle2 className="h-3 w-3" />}
            {step.index + 1}. {step.title}
          </span>
        ))}
      </div>
      <div className="flex flex-wrap items-center gap-1.5">
        {active.status === "waiting_approval" && (
          <>
            <label className="inline-flex cursor-pointer items-center gap-1 text-micro text-muted-foreground">
              <Checkbox checked={sandboxFirst} onChange={(e) => setSandboxFirst(e.target.checked)} />
              <span>{translate("ai-workflow-bar.sandboxFirst")}</span>
            </label>
            <Button size="sm" className="h-6 px-2 text-micro" disabled={busyId === active.id} onClick={() => runAction("approve")}>
              <ShieldCheck className="h-3 w-3" />
              {translate("ai-workflow-bar.approveRun")}
            </Button>
          </>
        )}
        {(active.status === "running" || active.status === "verifying") && (
          <Button size="sm" variant="outline" className="h-6 px-2 text-micro" disabled={busyId === active.id} onClick={() => runAction("pause")}>
            <Pause className="h-3 w-3" />
            {translate("ai-workflow-bar.pause")}
          </Button>
        )}
        {active.status === "paused" && (
          <Button size="sm" variant="outline" className="h-6 px-2 text-micro" disabled={busyId === active.id} onClick={() => runAction("resume")}>
            <Play className="h-3 w-3" />
            {translate("ai-workflow-bar.resume")}
          </Button>
        )}
        <Button size="sm" variant="ghost" className="h-6 px-2 text-micro" disabled={busyId === active.id} onClick={exportEval}>
          <Download className="h-3 w-3" />
          {translate("ai-workflow-bar.exportEval")}
        </Button>
        <Button size="sm" variant="ghost" className="ml-auto h-6 px-2 text-micro text-destructive" disabled={busyId === active.id} onClick={() => runAction("rollback")}>
          <RotateCcw className="h-3 w-3" />
          {translate("ai-workflow-bar.rollback")}
        </Button>
      </div>
    </div>
  );
}

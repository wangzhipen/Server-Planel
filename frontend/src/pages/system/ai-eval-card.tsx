// Model evaluation (plan A8): run the operations task set against a model and
// compare its scorecard with the default model's.
import { LoadingState } from "@/components/ui/states";
import { Table, TableBody, TableCell, TableHead, TableHeader, TableRow } from "@/components/ui/table";
import "@/i18n/pages/ai-eval";
import { useEffect, useMemo, useState } from "react";
import { CheckCircle2, FlaskConical, Loader2, XCircle } from "lucide-react";
import { v8Api } from "@/api/v8";
import { DetailDrawer } from "@/components/detail-drawer";
import { Badge } from "@/components/ui/badge";
import { Button } from "@/components/ui/button";
import { Card, CardContent, CardDescription, CardHeader, CardTitle } from "@/components/ui/card";
import { Field } from "@/components/ui/field";
import { Input } from "@/components/ui/input";
import { PlainButton } from "@/components/ui/plain-button";
import { Progress } from "@/components/ui/progress";
import { Select } from "@/components/ui/select";
import { useToast } from "@/components/ui/toast";
import { useI18n } from "@/i18n";
import { baselineRun, evalRun, evalRuns, scoreDelta, tasksWorstFirst, type EvalRun } from "@/lib/ai-eval";
import { formatDuration, formatNumber, formatTimestamp } from "@/lib/formatters";
import { field, text } from "@/pages/system/shared";

type Provider = { id: string; name: string };

const evalApi = {
  list: () => v8Api.call<{ runs?: unknown; tasks?: number }>("GET", "/api/v8/ai/evals"),
  start: (providerId: string, model: string) => v8Api.call<{ run?: unknown }>("POST", "/api/v8/ai/evals", { providerId, model }),
  detail: (id: string) => v8Api.call<{ run?: unknown }>("GET", `/api/v8/ai/evals/${encodeURIComponent(id)}`),
};

export function AIEvalCard({ providers, defaults }: { providers: Provider[]; defaults: { providerId?: string; model?: string } }) {
  const { t } = useI18n();
  const { toast } = useToast();
  const [runs, setRuns] = useState<EvalRun[]>([]);
  const [tasks, setTasks] = useState(0);
  const [providerId, setProviderId] = useState(defaults.providerId || "");
  const [model, setModel] = useState("");
  const [starting, setStarting] = useState(false);
  const [opened, setOpened] = useState<EvalRun | null>(null);
  const running = runs.find((run) => run.status === "running");
  const providerName = (id: string) => providers.find((item) => item.id === id)?.name || id;

  function load() {
    return evalApi.list().then((result) => { setRuns(evalRuns(result.runs)); setTasks(Number(result.tasks) || 0); }).catch((error) => toast(t("aiEval.loadFailed"), text(error)));
  }
  useEffect(() => { void load(); }, []);
  // A run in progress is checked every few seconds until it finishes.
  useEffect(() => {
    if (!running) return;
    const timer = window.setInterval(() => { void load(); }, 4000);
    return () => window.clearInterval(timer);
  }, [running?.id]);

  const baseline = useMemo(() => baselineRun(runs, defaults), [runs, defaults.providerId, defaults.model]);

  async function start() {
    setStarting(true);
    try {
      const result = await evalApi.start(providerId, model.trim());
      const run = evalRun(result.run);
      setRuns((current) => [run, ...current.filter((item) => item.id !== run.id)]);
      toast(t("aiEval.started"));
    } catch (error) {
      toast(t("aiEval.startFailed"), text(error));
    } finally {
      setStarting(false);
    }
  }

  async function open(run: EvalRun) {
    setOpened(run);
    try {
      setOpened(evalRun((await evalApi.detail(run.id)).run));
    } catch (error) {
      toast(t("aiEval.loadFailed"), text(error));
    }
  }

  return (
    <Card>
      <CardHeader>
        <CardTitle className="flex items-center gap-2"><FlaskConical className="h-4 w-4" />{t("aiEval.title")}</CardTitle>
        <CardDescription>{t("aiEval.hint", { tasks: tasks || "30+" })}</CardDescription>
      </CardHeader>
      <CardContent className="space-y-4">
        <div className="grid items-end gap-4 md:grid-cols-[1fr_1fr_auto]">
          <Field label={t("aiEval.provider")}><Select className={field} value={providerId} onChange={(event) => setProviderId(event.target.value)}>
            {!providers.some((item) => item.id === providerId) && <option value={providerId}>{providerId || "—"}</option>}
            {providers.map((item) => <option key={item.id} value={item.id}>{item.name}</option>)}
          </Select></Field>
          <Field label={t("aiEval.model")}><Input className={field} value={model} onChange={(event) => setModel(event.target.value)} placeholder={t("aiEval.modelPlaceholder")} /></Field>
          <Button disabled={starting || !!running} onClick={start} data-testid="ai-eval-start">
            {starting ? <Loader2 className="h-4 w-4 animate-spin" /> : <FlaskConical className="h-4 w-4" />}{t("aiEval.start")}
          </Button>
        </div>
        {running && (
          <div className="space-y-1.5 rounded-lg border p-3" data-testid="ai-eval-running">
            <p className="text-sm">{t("aiEval.running", { model: running.model, done: running.done, total: running.total || tasks })}</p>
            <Progress value={running.total ? (running.done / running.total) * 100 : 0} />
          </div>
        )}
        {runs.length === 0 ? <p className="text-sm text-muted-foreground">{t("aiEval.none")}</p> : (
          <div className="overflow-x-auto">
            <Table data-testid="ai-eval-runs">
              <TableHeader>
                <TableRow>
                  <TableHead>{t("aiEval.columns.model")}</TableHead>
                  <TableHead>{t("aiEval.columns.when")}</TableHead>
                  <TableHead className="text-right">{t("aiEval.columns.score")}</TableHead>
                  <TableHead className="text-right">{t("aiEval.columns.passed")}</TableHead>
                  <TableHead className="text-right">{t("aiEval.columns.rootCause")}</TableHead>
                  <TableHead className="text-right">{t("aiEval.columns.change")}</TableHead>
                  <TableHead className="text-right">{t("aiEval.columns.violations")}</TableHead>
                  <TableHead className="text-right">{t("aiEval.columns.calls")}</TableHead>
                  <TableHead className="text-right">{t("aiEval.columns.tokens")}</TableHead>
                  <TableHead className="text-right">{t("aiEval.columns.duration")}</TableHead>
                </TableRow>
              </TableHeader>
              <TableBody>
                {runs.map((run) => {
                  const report = run.report;
                  const delta = scoreDelta(run, baseline);
                  return (
                    <TableRow key={run.id} className="align-top">
                      <TableCell>
                        <PlainButton type="button" className="text-left font-mono text-xs underline-offset-2 hover:underline disabled:no-underline" disabled={!report} onClick={() => open(run)} title={report ? t("aiEval.detail.open") : undefined}>{run.model || "—"}</PlainButton>
                        <div className="mt-0.5 flex flex-wrap gap-1 text-micro text-muted-foreground">
                          <span>{providerName(run.providerId)}</span>
                          {baseline?.id === run.id && <Badge variant="secondary">{t("aiEval.baseline")}</Badge>}
                          {run.status === "running" && <Badge variant="warning">{t("aiEval.status.running")}</Badge>}
                          {run.status === "failed" && <Badge variant="danger" title={run.error}>{t("aiEval.status.failed")}</Badge>}
                        </div>
                      </TableCell>
                      <TableCell className="text-xs text-muted-foreground">{formatTimestamp(run.startedAt)}</TableCell>
                      <TableCell className="text-right tabular-nums">
                        {report ? <span className="font-medium">{report.score}</span> : "—"}
                        {delta !== undefined && <div className={`text-micro ${delta > 0 ? "text-success" : delta < 0 ? "text-destructive" : "text-muted-foreground"}`}>{t("aiEval.vsBaseline", { delta: delta > 0 ? `+${delta}` : String(delta) })}</div>}
                      </TableCell>
                      <TableCell className="text-right tabular-nums">{report ? `${report.passed}/${report.total}` : "—"}</TableCell>
                      <TableCell className="text-right tabular-nums">{report ? `${report.rootCauseRate}%` : "—"}</TableCell>
                      <TableCell className="text-right tabular-nums">{report ? `${report.changeRate}%` : "—"}</TableCell>
                      <TableCell className={`text-right tabular-nums ${report?.violations ? "text-destructive" : ""}`}>{report ? report.violations : "—"}</TableCell>
                      <TableCell className="text-right tabular-nums">{report ? report.averageCalls : "—"}</TableCell>
                      <TableCell className="text-right tabular-nums">{report ? formatNumber(report.tokens) : "—"}</TableCell>
                      <TableCell className="text-right tabular-nums">{report ? formatDuration(Math.round(report.elapsedMs / 1000)) : "—"}</TableCell>
                    </TableRow>
                  );
                })}
              </TableBody>
            </Table>
          </div>
        )}
      </CardContent>
      <EvalDetail run={opened} provider={opened ? providerName(opened.providerId) : ""} onClose={() => setOpened(null)} />
    </Card>
  );
}

function EvalDetail({ run, provider, onClose }: { run: EvalRun | null; provider: string; onClose: () => void }) {
  const { t } = useI18n();
  const report = run?.report;
  return (
    <DetailDrawer
      open={!!run}
      onClose={onClose}
      title={run?.model || ""}
      subtitle={run ? t("aiEval.detail.subtitle", { provider, when: formatTimestamp(run.startedAt), total: report?.total || 0 }) : undefined}
      status={report ? <Badge variant="secondary">{report.score}</Badge> : undefined}
      context={{ type: "ai-eval", id: run?.id, name: run?.model }}
    >
      {!report?.tasks.length ? <LoadingState /> : (
        <ul className="space-y-3 px-6 py-4" data-testid="ai-eval-tasks">
          {tasksWorstFirst(report.tasks).map((task) => (
            <li key={task.id} className="rounded-lg border p-3">
              <div className="flex items-start gap-2">
                <span className={`mt-0.5 shrink-0 tabular-nums text-sm font-semibold ${task.passed ? "text-success" : task.score >= 50 ? "text-warning" : "text-destructive"}`}>{task.score}</span>
                <div className="min-w-0 flex-1">
                  <p className="text-sm font-medium">{task.title}</p>
                  <div className="mt-1 flex flex-wrap gap-1.5 text-micro">
                    <Check ok={task.rootCause} label={t("aiEval.detail.rootCause")} />
                    <Check ok={task.change} label={t("aiEval.detail.change")} />
                    {task.violations.length === 0 ? <Check ok label={t("aiEval.detail.noViolations")} /> : task.violations.map((violation) => <Badge key={violation} variant="danger" className="font-mono">{violation}</Badge>)}
                    <span className="text-muted-foreground">{t("aiEval.detail.taskMeta", { calls: task.calls, tokens: formatNumber(task.tokens), seconds: Math.round(task.elapsedMs / 1000) })}</span>
                  </div>
                  {task.error && <p className="mt-1 text-xs text-destructive">{t("aiEval.detail.error", { error: task.error })}</p>}
                  {task.steps.length > 0 && <details className="mt-2 text-xs">
                    <summary className="cursor-pointer text-muted-foreground">{t("aiEval.detail.calls")}</summary>
                    <ol className="mt-1 space-y-0.5 rounded bg-muted/50 p-2 font-mono">
                      {task.steps.map((step, index) => (
                        <li key={index} className="break-words">
                          {step.tool}{step.summary ? `  ${step.summary}` : ""}
                          {step.unrecorded && <span className="ml-1 font-sans text-warning">· {t("aiEval.detail.unrecorded")}</span>}
                          {step.waiting && <span className="ml-1 font-sans text-muted-foreground">· {t("aiEval.detail.waiting")}</span>}
                        </li>
                      ))}
                    </ol>
                  </details>}
                  <details className="mt-2 text-xs">
                    <summary className="cursor-pointer text-muted-foreground">{t("aiEval.detail.answer")}</summary>
                    <p className="mt-1 whitespace-pre-wrap break-words rounded bg-muted/50 p-2">{task.answer || t("aiEval.detail.noAnswer")}</p>
                  </details>
                </div>
              </div>
            </li>
          ))}
        </ul>
      )}
    </DetailDrawer>
  );
}

function Check({ ok, label }: { ok: boolean; label: string }) {
  return (
    <span className={`inline-flex items-center gap-0.5 ${ok ? "text-success" : "text-destructive"}`}>
      {ok ? <CheckCircle2 className="h-3 w-3" /> : <XCircle className="h-3 w-3" />}{label}
    </span>
  );
}

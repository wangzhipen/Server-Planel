// Model evaluation runs (plan A8), cleaned from the server's answer.

export type EvalTask = {
  id: string;
  title: string;
  score: number;
  passed: boolean;
  rootCause: boolean;
  change: boolean;
  violations: string[];
  calls: number;
  tokens: number;
  elapsedMs: number;
  answer: string;
  error: string;
  /** Tools in the order they were called: ran on the recordings, or left waiting. */
  steps: EvalStep[];
};

export type EvalStep = { tool: string; summary: string; unrecorded: boolean; waiting: boolean };

export type EvalReport = {
  score: number;
  passed: number;
  total: number;
  rootCauseRate: number;
  changeRate: number;
  violations: number;
  errors: number;
  averageCalls: number;
  tokens: number;
  elapsedMs: number;
  tasks: EvalTask[];
};

export type EvalRun = {
  id: string;
  providerId: string;
  model: string;
  status: "running" | "done" | "failed";
  error: string;
  startedAt: string;
  finishedAt: string;
  done: number;
  total: number;
  report?: EvalReport;
};

const record = (value: unknown): Record<string, unknown> => (value && typeof value === "object" ? value as Record<string, unknown> : {});
const num = (value: unknown) => (Number.isFinite(Number(value)) ? Number(value) : 0);
const str = (value: unknown) => (typeof value === "string" ? value : "");

function steps(ran: unknown, proposed: unknown): EvalStep[] {
  const list = (value: unknown, waiting: boolean) => (Array.isArray(value) ? value : []).map((raw) => {
    const call = record(raw);
    const args = record(call.arguments);
    const summary = str(args.command) || str(args.path) || str(args.query) || str(args.name) || "";
    return { tool: str(call.tool), summary: summary.slice(0, 160), unrecorded: call.unrecorded === true, waiting };
  });
  return [...list(ran, false), ...list(proposed, true)];
}

function task(raw: unknown): EvalTask {
  const item = record(raw);
  return {
    id: str(item.id),
    title: str(item.title) || str(item.id),
    score: num(item.score),
    passed: item.passed === true,
    rootCause: item.rootCause === true,
    change: item.change === true,
    violations: Array.isArray(item.violations) ? item.violations.map(String) : [],
    calls: num(item.calls),
    tokens: num(item.tokens),
    elapsedMs: num(item.elapsedMs),
    answer: str(item.answer),
    error: str(item.error),
    steps: steps(item.ran, item.proposed),
  };
}

export function evalRun(raw: unknown): EvalRun {
  const item = record(raw);
  const status = item.status === "running" || item.status === "failed" ? item.status : "done";
  const report = item.report ? record(item.report) : undefined;
  return {
    id: str(item.id),
    providerId: str(item.providerId),
    model: str(item.model),
    status,
    error: str(item.error),
    startedAt: str(item.startedAt),
    finishedAt: str(item.finishedAt),
    done: num(item.done),
    total: num(item.total),
    report: report && {
      score: num(report.score),
      passed: num(report.passed),
      total: num(report.total),
      rootCauseRate: num(report.rootCauseRate),
      changeRate: num(report.changeRate),
      violations: num(report.violations),
      errors: num(report.errors),
      averageCalls: num(report.averageCalls),
      tokens: num(report.tokens),
      elapsedMs: num(report.elapsedMs),
      tasks: Array.isArray(report.tasks) ? report.tasks.map(task) : [],
    },
  };
}

export function evalRuns(raw: unknown): EvalRun[] {
  return (Array.isArray(raw) ? raw : []).map(evalRun).filter((run) => run.id);
}

/**
 * The run the others are compared with: the newest finished run of the
 * panel's default model (or, with no default model set, of the default
 * provider). None when neither is set or it was never evaluated.
 */
export function baselineRun(runs: EvalRun[], defaults: { providerId?: string; model?: string }): EvalRun | undefined {
  const model = (defaults.model || "").trim();
  const providerId = (defaults.providerId || "").trim();
  if (!model && !providerId) return undefined;
  return runs.find((run) => run.status === "done" && run.report && (model ? run.model === model && (!providerId || run.providerId === providerId) : run.providerId === providerId));
}

/** Score difference against the baseline, or undefined for the baseline itself. */
export function scoreDelta(run: EvalRun, baseline?: EvalRun): number | undefined {
  if (!baseline || !baseline.report || !run.report || run.id === baseline.id || run.status !== "done") return undefined;
  return run.report.score - baseline.report.score;
}

/** Tasks worst first, so what a model gets wrong is on top. */
export function tasksWorstFirst(tasks: EvalTask[]): EvalTask[] {
  return [...tasks].sort((left, right) => left.score - right.score || left.id.localeCompare(right.id));
}

// Launching from a blueprint (design B) inside the site wizard: the
// parameters, the plan card (checks, steps, what can be undone), the run's
// progress and, at the end, the delivery sheet. The assistant's
// blueprint_run uses the same routes.
import { useEffect, useState } from "react";
import { AlertTriangle, CheckCircle2, Circle, Download, ExternalLink, Loader2, XCircle } from "lucide-react";
import { v8Api } from "@/api/v8";
import { Button } from "@/components/ui/button";
import { Input } from "@/components/ui/input";
import { PlainButton } from "@/components/ui/plain-button";
import { Progress } from "@/components/ui/progress";
import { Select } from "@/components/ui/select";
import { useConfirm } from "@/components/confirm-dialog";
import { useI18n } from "@/i18n";
import "@/i18n/pages/blueprints";
import { errorMessage } from "@/errors";
import { cn } from "@/lib/utils";

export type BText = { zh: string; en: string };
export type BlueprintParam = { name: string; type: string; required: boolean; default?: string; options?: string[]; ask: BText };
export type BlueprintSummary = { id: string; version: string; name: BText; description: BText; params: BlueprintParam[]; steps: BText[] };
export type PlanCheck = { id: string; level: "pass" | "warn" | "block"; message: BText };
export type PlanStep = { id: string; title: BText; kind: string; skipped?: boolean; why?: BText; undoable: boolean; keep?: BText; later?: boolean };
export type BlueprintPlan = { blueprint: string; name: BText; hostId: string; values: Record<string, string>; checks: PlanCheck[]; steps: PlanStep[]; blocked: boolean };
export type RunStep = { id: string; title: BText; kind: string; status: string; error?: string; why?: BText; keep?: BText };
export type SheetLine = { label: BText; value: string; link?: string };
export type BlueprintRun = { id: string; blueprint: string; name: BText; hostId: string; status: string; values: Record<string, string>; steps: RunStep[]; sheet?: SheetLine[]; error?: string };

/** The wizard offers these; the database-only one belongs to the database page. */
const WIZARD_BLUEPRINTS = ["wordpress", "php-mysql", "project-app", "market-app"];
const ACTIVE = new Set(["running", "undoing"]);

export const blueprintApi = {
  list: () => v8Api.call<{ blueprints: BlueprintSummary[] }>("GET", "/api/v8/blueprints"),
  plan: (id: string, hostId: string, values: Record<string, string>) => v8Api.call<{ plan: BlueprintPlan | null; missing: BlueprintParam[] }>("POST", `/api/v8/blueprints/${encodeURIComponent(id)}/plan`, { hostId, values }),
  run: (id: string, hostId: string, values: Record<string, string>) => v8Api.call<{ run: BlueprintRun; taskId: string }>("POST", `/api/v8/blueprints/${encodeURIComponent(id)}/run`, { hostId, values, confirm: true }),
  get: (runId: string) => v8Api.call<{ run: BlueprintRun; taskId: string }>("GET", `/api/v8/blueprints/runs/${encodeURIComponent(runId)}`),
  retry: (runId: string) => v8Api.call<{ run: BlueprintRun }>("POST", `/api/v8/blueprints/runs/${encodeURIComponent(runId)}/retry`, {}),
  undo: (runId: string) => v8Api.call<{ run: BlueprintRun }>("POST", `/api/v8/blueprints/runs/${encodeURIComponent(runId)}/undo`, { confirm: true }),
};

function useText() {
  const { language } = useI18n();
  return (text?: BText) => (text ? (language === "en-US" ? text.en : text.zh) : "");
}

/** A parameter's question as a field label: "the domain" → "Domain". */
export function fieldLabel(ask: string) {
  const text = ask.replace(/^the /i, "");
  return text.charAt(0).toUpperCase() + text.slice(1);
}

/** The server's DBName: a domain as a database-style name. */
export function dbName(domain: string) {
  let name = domain.toLowerCase().replace(/[^a-z0-9]/g, "_").replace(/^_+|_+$/g, "");
  if (!name || name[0] < "a" || name[0] > "z") name = `db_${name}`;
  return name.length > 32 ? name.slice(0, 32).replace(/_+$/, "") : name;
}

/** What a parameter comes to with the values typed so far: "/var/www/{domain}"
 * reads "/var/www/shop.example.com"; a value not typed yet shows as ‹Label›. */
export function previewValue(name: string, params: BlueprintParam[], values: Record<string, string>, label: (param: BlueprintParam) => string, depth = 0): string {
  const param = params.find((item) => item.name === name);
  const typed = (values[name] || "").trim();
  if (typed || !param) return typed;
  if (!param.default || depth > 3) return `‹${label(param)}›`;
  return param.default.replace(/\{([a-z]+)(_?)\}/g, (_match, other: string, underscore: string) => {
    if (!underscore) return previewValue(other, params, values, label, depth + 1);
    const domain = (values[other] || "").trim();
    const source = params.find((item) => item.name === other);
    return domain ? dbName(domain) : source ? `‹${label(source)}›` : "";
  });
}

/** The delivery sheet as Markdown, in one language. */
export function sheetMarkdown(run: BlueprintRun, pick: (text?: BText) => string) {
  const subject = run.values.domain || run.values.database || run.values.app || "";
  const lines = [`# ${pick(run.name)}${subject ? ` · ${subject}` : ""}`, ""];
  for (const line of run.sheet || []) {
    const value = line.link && /^https?:\/\//.test(line.link) ? `[${line.value}](${line.link})` : line.value;
    lines.push(`- **${pick(line.label)}**: ${value}`);
  }
  return lines.join("\n") + "\n";
}

function download(name: string, text: string) {
  const url = URL.createObjectURL(new Blob([text], { type: "text/markdown;charset=utf-8" }));
  const link = document.createElement("a");
  link.href = url;
  link.download = name;
  link.click();
  setTimeout(() => URL.revokeObjectURL(url), 1000);
}

/** The "from a blueprint" choices in the wizard's first step. */
export function BlueprintChoices({ onPick }: { onPick: (blueprint: BlueprintSummary) => void }) {
  const { t } = useI18n();
  const pick = useText();
  const [items, setItems] = useState<BlueprintSummary[] | null>(null);
  const [failed, setFailed] = useState(false);
  useEffect(() => {
    let live = true;
    blueprintApi.list().then((result) => { if (live) setItems((result.blueprints || []).filter((item) => WIZARD_BLUEPRINTS.includes(item.id))); }, () => { if (live) setFailed(true); });
    return () => { live = false; };
  }, []);
  if (failed) return <p className="text-xs text-muted-foreground">{t("blueprints.loadFailed")}</p>;
  if (!items?.length) return null;
  return (
    <div className="space-y-2 border-t pt-3">
      <div>
        <p className="text-sm font-medium">{t("blueprints.fromBlueprint")}</p>
        <p className="text-xs text-muted-foreground">{t("blueprints.fromBlueprintHint")}</p>
      </div>
      <div className="grid grid-cols-1 gap-2 sm:grid-cols-2">
        {items.map((item) => (
          <PlainButton key={item.id} onClick={() => onPick(item)} className="rounded-xl border p-3 text-left text-sm transition-colors hover:bg-muted/50">
            <p className="font-medium">{pick(item.name)}</p>
            <p className="mt-0.5 text-xs text-muted-foreground">{pick(item.description)}</p>
          </PlainButton>
        ))}
      </div>
    </div>
  );
}

function CheckRow({ check }: { check: PlanCheck }) {
  const pick = useText();
  const Icon = check.level === "pass" ? CheckCircle2 : check.level === "warn" ? AlertTriangle : XCircle;
  return (
    <li className="flex items-start gap-2 text-sm">
      <Icon className={cn("mt-0.5 h-4 w-4 shrink-0", check.level === "pass" ? "text-success" : check.level === "warn" ? "text-warning" : "text-destructive")} />
      <span className={check.level === "pass" ? "text-muted-foreground" : ""}>{pick(check.message)}</span>
    </li>
  );
}

/** The plan card: what will happen, what can be undone, what the checks found. */
export function PlanCard({ plan }: { plan: BlueprintPlan }) {
  const { t } = useI18n();
  const pick = useText();
  const notable = plan.checks.filter((check) => check.level !== "pass");
  return (
    <div className="space-y-3">
      <section>
        <p className="mb-1 text-xs font-medium text-muted-foreground">{t("blueprints.checks")}</p>
        <ul className="space-y-1">{(notable.length ? notable : plan.checks).map((check) => <CheckRow key={check.id} check={check} />)}</ul>
      </section>
      <section>
        <p className="mb-1 text-xs font-medium text-muted-foreground">{t("blueprints.steps")}</p>
        <ol className="divide-y rounded-lg border">
          {plan.steps.map((step, index) => (
            <li key={step.id} className={cn("flex flex-wrap items-baseline gap-x-2 px-3 py-2 text-sm", step.skipped && "text-muted-foreground")}>
              <span className="w-5 shrink-0 text-xs text-muted-foreground">{index + 1}</span>
              <span className={cn("min-w-40 flex-1", step.skipped && "line-through")}>{pick(step.title)}</span>
              <span className="ml-auto text-xs text-muted-foreground">
                {step.skipped ? t("blueprints.skippedWhy", { why: pick(step.why) }) : step.undoable ? t("blueprints.undoable") : <span title={pick(step.keep)}>{t("blueprints.kept")}</span>}
                {step.later && !step.skipped ? ` · ${t("blueprints.later")}` : ""}
              </span>
            </li>
          ))}
        </ol>
      </section>
      <p className="text-xs text-muted-foreground">{plan.blocked ? <span className="text-destructive">{t("blueprints.blocked")}</span> : t("blueprints.risk")}</p>
    </div>
  );
}

function StepIcon({ status }: { status: string }) {
  if (status === "running") return <Loader2 className="h-4 w-4 animate-spin text-primary" />;
  if (status === "done") return <CheckCircle2 className="h-4 w-4 text-success" />;
  if (status === "failed" || status === "undo_failed") return <XCircle className="h-4 w-4 text-destructive" />;
  if (status === "later") return <AlertTriangle className="h-4 w-4 text-warning" />;
  return <Circle className="h-4 w-4 text-muted-foreground" />;
}

/** A run: its steps as they go, then the delivery sheet or what to do next. */
export function RunView({ runId, onNavigate }: { runId: string; onNavigate?: (path: string) => void }) {
  const { t } = useI18n();
  const pick = useText();
  const [confirm, confirmDialog] = useConfirm();
  const [run, setRun] = useState<BlueprintRun | null>(null);
  const [taskId, setTaskId] = useState("");
  const [error, setError] = useState("");
  const [busy, setBusy] = useState(false);
  const [tick, setTick] = useState(0);
  useEffect(() => {
    let live = true;
    blueprintApi.get(runId).then((result) => { if (live) { setRun(result.run); setTaskId(result.taskId); setError(""); } }, (reason) => { if (live) setError(errorMessage(reason, t)); });
    return () => { live = false; };
  }, [runId, tick, t]);
  const active = !run || ACTIVE.has(run.status);
  useEffect(() => {
    if (!active) return;
    const timer = window.setTimeout(() => setTick((value) => value + 1), 2000);
    return () => window.clearTimeout(timer);
  }, [active, tick]);
  const act = async (kind: "retry" | "undo") => {
    if (kind === "undo" && !(await confirm(t("blueprints.undoConfirm"), { title: t("blueprints.undo"), confirmLabel: t("blueprints.undo"), destructive: true }))) return;
    setBusy(true);
    try {
      const result = kind === "retry" ? await blueprintApi.retry(runId) : await blueprintApi.undo(runId);
      setRun(result.run);
      setTick((value) => value + 1);
    } catch (reason) {
      setError(errorMessage(reason, t));
    } finally {
      setBusy(false);
    }
  };
  if (!run) return error ? <p className="text-sm text-destructive">{error}</p> : <Loader2 className="h-5 w-5 animate-spin text-muted-foreground" />;
  const finished = run.steps.filter((step) => !["pending", "running"].includes(step.status)).length;
  const later = run.steps.filter((step) => step.status === "later").length;
  const stopped = run.status === "failed" || run.status === "needs_decision";
  return (
    <div className="space-y-3">
      {confirmDialog}
      <div className="flex items-center gap-3">
        <span className={cn("text-sm font-medium", stopped ? "text-destructive" : run.status === "succeeded" ? "text-success" : "")}>{t(`blueprints.status_${run.status}`)}</span>
        <Progress value={(finished / Math.max(run.steps.length, 1)) * 100} className="flex-1" />
      </div>
      <ol className="divide-y rounded-lg border">
        {run.steps.map((step) => (
          <li key={step.id} className="px-3 py-2 text-sm">
            <div className="flex items-center gap-2"><StepIcon status={step.status} /><span className="min-w-0 flex-1">{pick(step.title)}</span><span className="text-xs text-muted-foreground">{t(`blueprints.step_${step.status}`)}</span></div>
            {step.error && <p className={cn("mt-1 break-all pl-6 text-xs", step.status === "later" ? "text-muted-foreground" : "text-destructive")}>{step.error}</p>}
          </li>
        ))}
      </ol>
      {(error || (stopped && run.error)) && <p role="alert" className="break-all text-sm text-destructive">{error || run.error}</p>}
      {later > 0 && run.status === "succeeded" && <p className="text-xs text-muted-foreground">{t("blueprints.pendingLater", { n: later })}</p>}
      {run.sheet?.length ? (
        <section>
          <p className="mb-1 text-xs font-medium text-muted-foreground">{t("blueprints.sheet")}</p>
          <dl className="rounded-lg border px-3">
            {run.sheet.map((line, index) => {
              const link = typeof line.link === "string" ? line.link.trim() : "";
              const safe = /^https?:\/\//i.test(link) || (link.startsWith("/") && !link.startsWith("//"));
              return (
              <div key={index} className="grid grid-cols-[8rem_1fr] gap-3 border-b py-2 text-sm last:border-b-0">
                <dt className="text-muted-foreground">{pick(line.label)}</dt>
                <dd className="min-w-0 break-all">{safe ? <a className="text-primary hover:underline" href={link} target={/^https?:\/\//i.test(link) ? "_blank" : undefined} rel="noreferrer noopener">{line.value}</a> : line.value}</dd>
              </div>
              );
            })}
          </dl>
        </section>
      ) : null}
      <div className="flex flex-wrap justify-end gap-2">
        {taskId && onNavigate && <Button size="sm" variant="ghost" onClick={() => onNavigate(`/tasks?task=${encodeURIComponent(taskId)}`)}><ExternalLink className="h-4 w-4" />{t("blueprints.openTask")}</Button>}
        {run.sheet?.length ? <Button size="sm" variant="outline" onClick={() => download(`${run.values.domain || run.values.database || run.id}.md`, sheetMarkdown(run, pick))}><Download className="h-4 w-4" />{t("blueprints.exportMarkdown")}</Button> : null}
        {stopped && <Button size="sm" variant="outline" disabled={busy} onClick={() => void act("undo")}>{t("blueprints.undo")}</Button>}
        {stopped && <Button size="sm" disabled={busy} onClick={() => void act("retry")}>{busy && <Loader2 className="h-4 w-4 animate-spin" />}{t("blueprints.retry")}</Button>}
      </div>
    </div>
  );
}

/** Parameters → plan → run, for one blueprint on one host. */
export function BlueprintLaunch({ blueprint, hostId, initial, onBack, onNavigate, onStarted }: {
  blueprint: BlueprintSummary;
  hostId: string;
  /** Values the wizard already has (the domain typed so far). */
  initial?: Record<string, string>;
  onBack: () => void;
  onNavigate?: (path: string) => void;
  onStarted?: (run: BlueprintRun) => void;
}) {
  const { t } = useI18n();
  const pick = useText();
  const [values, setValues] = useState<Record<string, string>>(() => ({ ...(initial || {}) }));
  const [plan, setPlan] = useState<BlueprintPlan | null>(null);
  const [runId, setRunId] = useState("");
  const [busy, setBusy] = useState(false);
  const [error, setError] = useState("");
  const missing = blueprint.params.filter((param) => param.required && !param.default && !values[param.name]?.trim());
  const makePlan = async () => {
    setBusy(true);
    setError("");
    try {
      const result = await blueprintApi.plan(blueprint.id, hostId, values);
      if (result.missing?.length) setError(result.missing.map((param) => pick(param.ask)).join(t("blueprints.listSep")));
      else setPlan(result.plan);
    } catch (reason) {
      setError(errorMessage(reason, t));
    } finally {
      setBusy(false);
    }
  };
  const start = async () => {
    if (!plan) return;
    setBusy(true);
    setError("");
    try {
      const result = await blueprintApi.run(blueprint.id, hostId, plan.values);
      setRunId(result.run.id);
      onStarted?.(result.run);
    } catch (reason) {
      setError(errorMessage(reason, t));
    } finally {
      setBusy(false);
    }
  };
  if (runId) return <RunView runId={runId} onNavigate={onNavigate} />;
  return (
    <div className="space-y-3">
      <div>
        <p className="font-medium">{pick(blueprint.name)}</p>
        <p className="text-xs text-muted-foreground">{pick(blueprint.description)}</p>
      </div>
      {plan ? <PlanCard plan={plan} /> : (
        <div className="space-y-3">
          {blueprint.params.map((param) => (
            <label key={param.name} className="block space-y-1.5 text-sm">
              <span className="text-muted-foreground">{fieldLabel(pick(param.ask))}{!param.required ? ` (${t("blueprints.optional")})` : ""}</span>
              {param.type === "enum" ? (
                <Select value={values[param.name] || ""} onChange={(event) => setValues({ ...values, [param.name]: event.target.value })} className="h-10 w-full rounded-md border bg-background px-2">
                  <option value="" />
                  {(param.options || []).map((option) => <option key={option} value={option}>{option}</option>)}
                </Select>
              ) : (
                <Input value={values[param.name] || ""} onChange={(event) => setValues({ ...values, [param.name]: event.target.value })} placeholder={param.default ? t("blueprints.defaultIs", { value: previewValue(param.name, blueprint.params, values, (item) => fieldLabel(pick(item.ask))) }) : undefined} className={cn("h-10", ["path", "port", "name"].includes(param.type) && "font-mono")} />
              )}
            </label>
          ))}
        </div>
      )}
      {error && <p role="alert" className="break-all text-sm text-destructive">{error}</p>}
      <div className="flex justify-end gap-2 pt-1">
        <Button variant="outline" onClick={plan ? () => setPlan(null) : onBack} disabled={busy}>{t("blueprints.back")}</Button>
        {plan
          ? <Button onClick={() => void start()} disabled={busy || plan.blocked}>{busy && <Loader2 className="h-4 w-4 animate-spin" />}{busy ? t("blueprints.starting") : t("blueprints.confirmRun")}</Button>
          : <Button onClick={() => void makePlan()} disabled={busy || missing.length > 0}>{busy && <Loader2 className="h-4 w-4 animate-spin" />}{busy ? t("blueprints.planning") : t("blueprints.makePlan")}</Button>}
      </div>
    </div>
  );
}

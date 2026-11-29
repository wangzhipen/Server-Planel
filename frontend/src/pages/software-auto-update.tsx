// A host's scheduled system updates (internal/autoupdate).
import { useEffect, useState } from "react";
import { CalendarClock, Loader2, Play } from "lucide-react";
import { v8Api } from "@/api/v8";
import { useConfirm } from "@/components/confirm-dialog";
import { Badge } from "@/components/ui/badge";
import { Button } from "@/components/ui/button";
import { Card, CardContent, CardDescription, CardHeader, CardTitle } from "@/components/ui/card";
import { Checkbox } from "@/components/ui/checkbox";
import { Field } from "@/components/ui/field";
import { Input } from "@/components/ui/input";
import { Select } from "@/components/ui/select";
import { useToast } from "@/components/ui/toast";
import { errorMessage } from "@/errors";
import { useI18n } from "@/i18n";
import { formatTimestamp } from "@/lib/formatters";
import "@/i18n/pages/batch465";

type Policy = { enabled: boolean; days: number[]; at: string; securityOnly: boolean; exclude: string[] };
type Run = { id: string; slot: string; state: "running" | "done" | "failed" | "missed"; startedAt: string; changes: { name: string; from: string; to: string }[]; brokenServices: string[]; rebootRequired: boolean; error?: string; log?: string };
type Answer = { policy: Policy; runs: Run[]; zone: string };

const variants = { running: "secondary", done: "success", failed: "danger", missed: "warning" } as const;

export function AutoUpdateCard({ hostId, onFinished }: { hostId: string; onFinished?: () => void }) {
  const { t } = useI18n();
  const { toast } = useToast();
  const [confirm, confirmDialog] = useConfirm();
  const [data, setData] = useState<Answer | null>(null);
  const [draft, setDraft] = useState<Policy | null>(null);
  const [exclude, setExclude] = useState("");
  const [busy, setBusy] = useState("");
  const [problem, setProblem] = useState("");
  const path = `/api/v8/hosts/${encodeURIComponent(hostId)}/software/auto-update`;
  const show = (next: Answer) => { setData(next); setDraft(next.policy); setExclude(next.policy.exclude.join(" ")); };
  useEffect(() => {
    const controller = new AbortController();
    v8Api.call<Answer>("GET", path, undefined, { signal: controller.signal }).then(show).catch((error) => {
      if (!controller.signal.aborted) setProblem(errorMessage(error, t));
    });
    return () => controller.abort();
  }, [path]);

  const running = Boolean(data?.runs.some((run) => run.state === "running"));
  useEffect(() => {
    if (!running) return;
    const controller = new AbortController();
    const timer = window.setInterval(() => {
      // What is being edited stays; only the runs are refreshed.
      v8Api.call<Answer>("GET", path, undefined, { signal: controller.signal }).then((next) => {
        setData(next);
        if (!next.runs.some((run) => run.state === "running")) onFinished?.();
      }).catch(() => undefined);
    }, 15_000);
    return () => { controller.abort(); window.clearInterval(timer); };
  }, [running, path]);

  async function act(kind: string, work: () => Promise<Answer>, done: string) {
    setBusy(kind);
    setProblem("");
    try {
      const next = await work();
      if (kind === "save") show(next); else setData(next);
      toast(done);
    } catch (error) {
      setProblem(errorMessage(error, t));
    } finally {
      setBusy("");
    }
  }
  const save = () => act("save", () => v8Api.call<Answer>("PUT", path, { ...draft, exclude: exclude.split(/[\s,，]+/).filter(Boolean) }), t("autoUpdate.saved"));
  const run = async () => {
    if (await confirm(t("autoUpdate.runText"), { title: t("autoUpdate.runTitle"), confirmLabel: t("autoUpdate.run") })) await act("run", () => v8Api.call<Answer>("POST", `${path}/run`, {}), t("autoUpdate.started"));
  };

  return (
    <Card>
      {confirmDialog}
      <CardHeader>
        <CardTitle className="flex items-center gap-2"><CalendarClock className="h-4 w-4" />{t("autoUpdate.title")}</CardTitle>
        <CardDescription>{t("autoUpdate.description")}</CardDescription>
      </CardHeader>
      <CardContent className="space-y-4">
        {!draft && !problem && <Loader2 className="h-4 w-4 animate-spin" />}
        {draft && data && (
          <>
            <label className="flex items-center gap-2 text-sm">
              <Checkbox checked={draft.enabled} onChange={(event) => setDraft({ ...draft, enabled: event.target.checked })} />{t("autoUpdate.enabled")}
            </label>
            <div className="grid items-start gap-4 sm:grid-cols-2">
              <Field label={t("autoUpdate.at")} hint={t("autoUpdate.atHint", { zone: data.zone })}>
                <Input type="time" value={draft.at} onChange={(event) => setDraft({ ...draft, at: event.target.value })} />
              </Field>
              <Field label={t("autoUpdate.scope")}>
                <Select value={draft.securityOnly ? "security" : "all"} onChange={(event) => setDraft({ ...draft, securityOnly: event.target.value === "security" })}>
                  <option value="security">{t("autoUpdate.security")}</option>
                  <option value="all">{t("autoUpdate.all")}</option>
                </Select>
              </Field>
              <fieldset className="space-y-1.5">
                <legend className="text-sm font-medium">{t("autoUpdate.days")}</legend>
                <div className="flex flex-wrap gap-x-3 gap-y-2">
                  {[1, 2, 3, 4, 5, 6, 0].map((day) => (
                    <label key={day} className="flex items-center gap-1.5 text-sm">
                      <Checkbox checked={draft.days.includes(day)} onChange={(event) => setDraft({ ...draft, days: event.target.checked ? [...draft.days, day] : draft.days.filter((value) => value !== day) })} />{t(`autoUpdate.day${day}`)}
                    </label>
                  ))}
                </div>
                <p className="text-xs text-muted-foreground">{t("autoUpdate.daysHint")}</p>
              </fieldset>
              <Field label={t("autoUpdate.exclude")} hint={t("autoUpdate.excludeHint")}>
                <Input value={exclude} maxLength={500} autoComplete="off" spellCheck={false} onChange={(event) => setExclude(event.target.value)} />
              </Field>
            </div>
            <div className="flex flex-wrap gap-2">
              <Button disabled={Boolean(busy) || !draft.at} onClick={() => void save()}>{busy === "save" && <Loader2 className="h-4 w-4 animate-spin" />}{t("autoUpdate.save")}</Button>
              <Button variant="outline" disabled={Boolean(busy) || running} onClick={() => void run()}>{busy === "run" ? <Loader2 className="h-4 w-4 animate-spin" /> : <Play className="h-4 w-4" />}{t("autoUpdate.run")}</Button>
            </div>
          </>
        )}
        {problem && <p role="alert" className="text-sm text-destructive">{problem}</p>}
        {data && (
          <div className="space-y-2">
            <h4 className="text-sm font-medium">{t("autoUpdate.runs")}</h4>
            {data.runs.length === 0 && <p className="text-sm text-muted-foreground">{t("autoUpdate.none")}</p>}
            <ul className="divide-y text-sm empty:hidden">
              {data.runs.slice(0, 10).map((item) => (
                <li key={item.id} className="space-y-1 py-2">
                  <div className="flex flex-wrap items-center gap-2">
                    <Badge variant={variants[item.state]}>{t(`autoUpdate.${item.state}`)}</Badge>
                    <span className="text-muted-foreground">{formatTimestamp(item.startedAt)}</span>
                    {item.slot.startsWith("manual-") && <span className="text-xs text-muted-foreground">{t("autoUpdate.manual")}</span>}
                    {item.state === "done" && <span>{item.changes.length ? t("autoUpdate.changes", { count: item.changes.length }) : t("autoUpdate.nothing")}</span>}
                    {item.rebootRequired && <Badge variant="warning">{t("autoUpdate.reboot")}</Badge>}
                  </div>
                  {item.brokenServices.length > 0 && <p className="text-destructive">{t("autoUpdate.broken", { names: item.brokenServices.join(", ") })}</p>}
                  {item.error && <p className="break-words text-muted-foreground">{item.error}</p>}
                  {(item.changes.length > 0 || item.log) && (
                    <details>
                      <summary className="cursor-pointer text-xs text-muted-foreground">{t("autoUpdate.details")}</summary>
                      <pre className="mt-1 max-h-60 overflow-auto whitespace-pre-wrap rounded-md bg-muted p-2 text-xs">{[...item.changes.map((change) => `${change.name}  ${change.from} → ${change.to}`), item.log || ""].filter(Boolean).join("\n")}</pre>
                    </details>
                  )}
                </li>
              ))}
            </ul>
          </div>
        )}
      </CardContent>
    </Card>
  );
}

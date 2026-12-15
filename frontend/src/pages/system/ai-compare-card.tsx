// Model comparison: one question, two models, answers side by side.
import "@/i18n/pages/ai-compare";
import "@/i18n/pages/ai-eval";
import { useState } from "react";
import { Columns2, Loader2 } from "lucide-react";
import { v8Api } from "@/api/v8";
import { AIMessageContent } from "@/components/ai-message/message-content";
import { Button } from "@/components/ui/button";
import { Card, CardContent, CardDescription, CardHeader, CardTitle } from "@/components/ui/card";
import { Field } from "@/components/ui/field";
import { Input } from "@/components/ui/input";
import { Select } from "@/components/ui/select";
import { Textarea } from "@/components/ui/textarea";
import { useToast } from "@/components/ui/toast";
import { useI18n } from "@/i18n";
import { formatNumber } from "@/lib/formatters";
import { field, text } from "@/pages/system/shared";

type Provider = { id: string; name: string };
type Target = { providerId: string; model: string };
type Answer = Target & { answer?: string; error?: string; elapsedMs: number; tokens?: number };

export function AICompareCard({ providers, defaults }: { providers: Provider[]; defaults: { providerId?: string; model?: string } }) {
  const { t } = useI18n();
  const { toast } = useToast();
  const [question, setQuestion] = useState("");
  const [targets, setTargets] = useState<Target[]>([
    { providerId: defaults.providerId || providers[0]?.id || "", model: defaults.model || "" },
    { providerId: defaults.providerId || providers[0]?.id || "", model: "" },
  ]);
  const [running, setRunning] = useState(false);
  const [answers, setAnswers] = useState<Answer[]>([]);
  const providerName = (id: string) => providers.find((item) => item.id === id)?.name || id;
  const update = (index: number, patch: Partial<Target>) => setTargets((current) => current.map((item, at) => (at === index ? { ...item, ...patch } : item)));

  async function run() {
    setRunning(true);
    setAnswers([]);
    try {
      const result = await v8Api.call<{ answers?: Answer[] }>("POST", "/api/v8/ai/compare", { question, targets: targets.map((item) => ({ providerId: item.providerId, model: item.model.trim() })) });
      setAnswers(Array.isArray(result.answers) ? result.answers : []);
    } catch (error) {
      toast(t("aiCompare.failed"), text(error));
    } finally {
      setRunning(false);
    }
  }

  return (
    <Card>
      <CardHeader>
        <CardTitle className="flex items-center gap-2"><Columns2 className="h-4 w-4" />{t("aiCompare.title")}</CardTitle>
        <CardDescription>{t("aiCompare.hint")}</CardDescription>
      </CardHeader>
      <CardContent className="space-y-4">
        <Field label={t("aiCompare.question")}>
          <Textarea className="min-h-20 w-full rounded-lg border bg-background p-2.5 text-sm" value={question} maxLength={4000} placeholder={t("aiCompare.questionPlaceholder")} onChange={(event) => setQuestion(event.target.value)} data-testid="ai-compare-question" />
        </Field>
        <div className="grid gap-4 md:grid-cols-2">
          {targets.map((target, index) => (
            <div key={index} className="grid gap-2 rounded-lg border p-3 sm:grid-cols-2">
              <p className="text-xs font-medium text-muted-foreground sm:col-span-2">{t("aiCompare.side", { n: index + 1 })}</p>
              <Select className={field} value={target.providerId} onChange={(event) => update(index, { providerId: event.target.value })} aria-label={t("aiEval.provider")}>
                {!providers.some((item) => item.id === target.providerId) && <option value={target.providerId}>{target.providerId || "—"}</option>}
                {providers.map((item) => <option key={item.id} value={item.id}>{item.name}</option>)}
              </Select>
              <Input className={field} value={target.model} onChange={(event) => update(index, { model: event.target.value })} placeholder={t("aiEval.modelPlaceholder")} aria-label={t("aiEval.model")} />
            </div>
          ))}
        </div>
        <div className="flex items-center gap-3">
          <Button disabled={running || !question.trim() || targets.some((item) => !item.providerId)} onClick={() => void run()} data-testid="ai-compare-run">
            {running ? <Loader2 className="h-4 w-4 animate-spin" /> : <Columns2 className="h-4 w-4" />}{t("aiCompare.run")}
          </Button>
          {running && <span className="text-sm text-muted-foreground">{t("aiCompare.running")}</span>}
        </div>
        {answers.length > 0 && (
          <div className="grid gap-4 md:grid-cols-2" data-testid="ai-compare-answers">
            {answers.map((answer, index) => (
              <div key={index} className="min-w-0 space-y-2 rounded-lg border p-3">
                <div className="flex flex-wrap items-baseline justify-between gap-2">
                  <p className="min-w-0 truncate font-mono text-xs" title={`${providerName(answer.providerId)} · ${answer.model}`}>{providerName(answer.providerId)} · {answer.model}</p>
                  <p className="shrink-0 text-xs text-muted-foreground">
                    {t("aiCompare.elapsed", { seconds: (answer.elapsedMs / 1000).toFixed(1) })}
                    {answer.tokens ? ` · ${t("aiCompare.tokens", { tokens: formatNumber(answer.tokens) })}` : ""}
                  </p>
                </div>
                {answer.error
                  ? <p className="text-sm text-destructive">{t("aiCompare.error", { message: answer.error })}</p>
                  : answer.answer ? <div className="max-h-[32rem] overflow-auto text-sm"><AIMessageContent content={answer.answer} /></div> : <p className="text-sm text-muted-foreground">{t("aiCompare.empty")}</p>}
              </div>
            ))}
          </div>
        )}
      </CardContent>
    </Card>
  );
}

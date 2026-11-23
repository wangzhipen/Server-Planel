// review_findings in the transcript (DA10): a code review's problems, most
// severe first, each with where it is, why and how to fix it, and a button
// that asks the assistant to fix that one.
import "@/i18n/pages/ai-git";
import { ClipboardCheck, Wrench } from "lucide-react";
import { Badge } from "@/components/ui/badge";
import { Button } from "@/components/ui/button";
import { useI18n } from "@/i18n";
import { findingPlace, fixAllPrompt, fixPrompt, parseReview, type FindingSeverity, type FixWords } from "@/lib/ai-review-findings";

const TONE: Record<FindingSeverity, "danger" | "warning" | "secondary"> = { high: "danger", medium: "warning", low: "secondary" };

export function ReviewFindings({ result, onAsk, busy }: { result: unknown; onAsk?: (text: string) => void; busy?: boolean }) {
  const { t } = useI18n();
  const review = parseReview(result);
  if (!review) return null;
  const severity: Record<FindingSeverity, string> = { high: t("aiGit.severityHigh"), medium: t("aiGit.severityMedium"), low: t("aiGit.severityLow") };
  const words: FixWords = { one: t("aiGit.fixOnePrompt"), all: t("aiGit.fixAllPrompt"), severity };
  const fixable = review.counts.high + review.counts.medium;
  return (
    <div className="space-y-2 border-t border-border/60 px-3 py-2" data-testid="review-findings">
      <p className="flex flex-wrap items-center gap-2">
        <ClipboardCheck className="h-3.5 w-3.5 shrink-0 text-primary" />
        <span className="font-medium text-foreground">{t("aiGit.reviewTitle")}</span>
        {review.scope && <span className="min-w-0 truncate text-muted-foreground">{review.scope}</span>}
        <span className="ml-auto tabular-nums text-muted-foreground">{review.findings.length ? t("aiGit.reviewCount", review.counts) : t("aiGit.reviewNone")}</span>
      </p>
      {review.summary && <p className="text-xs leading-5 text-foreground/85">{review.summary}</p>}
      {review.findings.length > 0 && (
        <ul className="space-y-1.5">
          {review.findings.map((finding, index) => (
            <li key={index} className="rounded-md border border-border/60 px-2 py-1.5">
              <div className="flex min-w-0 items-start gap-2">
                <Badge variant={TONE[finding.severity]} className="mt-px shrink-0">{severity[finding.severity]}</Badge>
                <div className="min-w-0 flex-1">
                  <p className="text-xs font-medium leading-5">{finding.title}</p>
                  {findingPlace(finding) && <p className="truncate font-mono text-micro text-muted-foreground" title={findingPlace(finding)}>{findingPlace(finding)}</p>}
                  {finding.detail && <p className="mt-0.5 whitespace-pre-wrap break-words text-xs leading-5 text-muted-foreground">{finding.detail}</p>}
                  {finding.fix && <p className="mt-0.5 whitespace-pre-wrap break-words text-xs leading-5 text-foreground/80">→ {finding.fix}</p>}
                </div>
                {onAsk && <Button size="sm" variant="ghost" className="h-7 shrink-0 px-2 text-xs" disabled={busy} onClick={() => onAsk(fixPrompt(finding, words))}><Wrench className="h-3.5 w-3.5" />{t("aiGit.fixOne")}</Button>}
              </div>
            </li>
          ))}
        </ul>
      )}
      {onAsk && fixable > 1 && <Button size="sm" variant="outline" className="h-7 text-xs" disabled={busy} onClick={() => onAsk(fixAllPrompt(review.findings, words))}><Wrench className="h-3.5 w-3.5" />{t("aiGit.fixAll")}</Button>}
    </div>
  );
}

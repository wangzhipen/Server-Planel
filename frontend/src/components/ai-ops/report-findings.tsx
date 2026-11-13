// A report's findings (plan I10): each with a button to the place in the
// panel and "let AI handle it"; the report itself can be followed up.
import "@/i18n/pages/ai-reports";
import { ArrowUpRight, MessageSquareText, Sparkles } from "lucide-react";
import { Badge } from "@/components/ui/badge";
import { Button } from "@/components/ui/button";
import { useI18n } from "@/i18n";
import { askAI, clip } from "@/lib/ask-ai";
import { openPanelLink, panelLinkPath } from "@/lib/panel-links";
import type { Report } from "@/components/ai-ops/shared";

export type Finding = { title: string; severity: string; hostId?: string; evidence?: string; fix?: string; link?: string };

/** Where a finding's button goes: its own panel link, else its host. */
export function findingTarget(finding: Finding): string | undefined {
  if (finding.link && panelLinkPath(`panel:${finding.link}`)) return `panel:${finding.link}`;
  if (finding.hostId && /^[A-Za-z0-9._-]{1,80}$/.test(finding.hostId)) return `panel:/hosts/${encodeURIComponent(finding.hostId)}`;
  return undefined;
}

export function findingText(finding: Finding) {
  return [finding.title, finding.hostId ? `host: ${finding.hostId}` : "", finding.evidence ? `evidence: ${finding.evidence}` : "", finding.fix ? `fix: ${finding.fix}` : ""].filter(Boolean).join("\n");
}

function fenced(text: string, limit: number) {
  return "\n\n```text\n" + clip(text, limit).replace(/```/g, "``​`") + "\n```";
}

const severityVariant: Record<string, "danger" | "warning" | "secondary"> = { critical: "danger", warning: "warning", info: "secondary" };

export function ReportActions({ report }: { report: Report & { findings?: Finding[] } }) {
  const { t } = useI18n();
  const findings = report.findings || [];
  const hosts = Array.from(new Set(findings.map((item) => item.hostId).filter(Boolean)));
  return (
    <div className="mt-4 space-y-2">
      {findings.length > 0 && (
        <section className="space-y-1.5 rounded-xl border p-3">
          <div className="flex flex-wrap items-center gap-2">
            <p className="text-sm font-medium">{t("aiReports.findings", { n: findings.length })}</p>
            <Button size="sm" variant="outline" className="ml-auto h-7 text-xs" onClick={() => askAI({ prompt: t("aiReports.handleAllPrompt", { title: report.title }) + fenced(findings.map(findingText).join("\n\n"), 8000), hostId: hosts.length === 1 ? hosts[0] : undefined })}><Sparkles className="h-3.5 w-3.5" />{t("aiReports.handleAll")}</Button>
          </div>
          <ul className="divide-y">
            {findings.map((finding, index) => {
              const target = findingTarget(finding);
              return (
                <li key={index} className="flex flex-wrap items-start gap-2 py-2 text-sm">
                  <Badge variant={severityVariant[finding.severity] || "warning"} className="mt-0.5 shrink-0">{t(`aiReports.severity.${severityVariant[finding.severity] ? finding.severity : "warning"}`)}</Badge>
                  <div className="min-w-0 flex-1 basis-64">
                    <p className="break-words font-medium">{finding.title}</p>
                    {finding.evidence && <p className="break-words text-xs text-muted-foreground">{t("aiReports.evidence", { text: finding.evidence })}</p>}
                    {finding.fix && <p className="break-words text-xs text-muted-foreground">{t("aiReports.fix", { text: finding.fix })}</p>}
                  </div>
                  <div className="flex shrink-0 gap-1">
                    {target && <Button size="sm" variant="ghost" className="h-7 px-2 text-xs" onClick={() => openPanelLink(target)}><ArrowUpRight className="h-3.5 w-3.5" />{t("aiReports.open")}</Button>}
                    <Button size="sm" variant="outline" className="h-7 px-2 text-xs" onClick={() => askAI({ prompt: t("aiReports.handlePrompt", { title: report.title }) + fenced(findingText(finding), 3000), hostId: finding.hostId })}><Sparkles className="h-3.5 w-3.5" />{t("aiReports.handle")}</Button>
                  </div>
                </li>
              );
            })}
          </ul>
        </section>
      )}
      {report.content && <Button size="sm" variant="outline" onClick={() => askAI({ prompt: t("aiReports.followUpPrompt", { title: report.title }) + fenced(report.content, 6000) + "\n\n", hostId: report.hostId })}><MessageSquareText className="h-3.5 w-3.5" />{t("aiReports.followUp")}</Button>}
    </div>
  );
}

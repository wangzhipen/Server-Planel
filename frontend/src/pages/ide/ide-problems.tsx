// The bottom panel's lists: the project's problems from the running
// language services, and the references found with Shift+F12. A tap opens
// the file at the line.
import { AlertTriangle, Info, Loader2, XCircle } from "lucide-react";
import { PlainButton } from "@/components/ui/plain-button";
import { useI18n } from "@/i18n";
import { problemCounts, type LSPPlace, type LSPProblem } from "@/lib/ai-lsp";
import { cn } from "@/lib/utils";

const ICON = { error: XCircle, warning: AlertTriangle, info: Info, hint: Info } as const;
const TONE = { error: "text-destructive", warning: "text-warning", info: "text-primary", hint: "text-muted-foreground" } as const;

export function IDEProblems({ problems, running, truncated, onOpen }: { problems: LSPProblem[] | null; running: boolean; truncated: boolean; onOpen: (path: string, line: number, column: number) => void }) {
  const { t } = useI18n();
  if (!running) return <p className="p-3 text-xs text-muted-foreground">{t("ide.problemsNeedsLsp")}</p>;
  if (problems === null) return <p className="flex items-center gap-2 p-3 text-xs text-muted-foreground"><Loader2 className="h-3.5 w-3.5 animate-spin" />{t("ide.loading")}</p>;
  if (problems.length === 0) return <p className="p-3 text-xs text-muted-foreground">{t("ide.problemsNone")}</p>;
  const counts = problemCounts(problems);
  return (
    <div className="flex h-full min-h-0 flex-col text-xs" data-testid="ide-problems">
      <p className="shrink-0 px-3 py-1 text-muted-foreground">{t("ide.problemsCount", counts)}{truncated ? ` · ${t("ide.problemsTruncated")}` : ""}</p>
      <ul className="min-h-0 flex-1 overflow-y-auto px-1 pb-2">
        {problems.map((problem, index) => {
          const Icon = ICON[problem.severity] || Info;
          return (
            <li key={`${problem.path}:${problem.line}:${problem.column}:${index}`}>
              <PlainButton type="button" className="flex w-full items-start gap-2 rounded px-2 py-0.5 text-left hover:bg-muted md:min-h-0" onClick={() => onOpen(problem.path, problem.line, problem.column)}>
                <Icon className={cn("mt-0.5 h-3.5 w-3.5 shrink-0", TONE[problem.severity])} />
                <span className="min-w-0 flex-1 break-words">{problem.message}{problem.source ? <span className="text-muted-foreground"> · {problem.source}</span> : null}</span>
                <span className="shrink-0 font-mono text-muted-foreground">{problem.path}:{problem.line}</span>
              </PlainButton>
            </li>
          );
        })}
      </ul>
    </div>
  );
}

export type ReferenceList = { word: string; places: LSPPlace[] | null; truncated?: boolean };

export function IDEReferences({ list, onOpen }: { list: ReferenceList | null; onOpen: (path: string, line: number, column: number) => void }) {
  const { t } = useI18n();
  if (!list) return <p className="p-3 text-xs text-muted-foreground">{t("ide.referencesHint")}</p>;
  if (list.places === null) return <p className="flex items-center gap-2 p-3 text-xs text-muted-foreground"><Loader2 className="h-3.5 w-3.5 animate-spin" />{t("ide.loading")}</p>;
  if (list.places.length === 0) return <p className="p-3 text-xs text-muted-foreground">{t("ide.referencesNone")}</p>;
  return (
    <div className="flex h-full min-h-0 flex-col text-xs" data-testid="ide-references">
      <p className="shrink-0 px-3 py-1 text-muted-foreground">{t("ide.referencesTitle", { word: list.word, n: list.places.length })}{list.truncated ? " …" : ""}</p>
      <ul className="min-h-0 flex-1 overflow-y-auto px-1 pb-2">
        {list.places.map((place, index) => (
          <li key={`${place.path}:${place.line}:${place.column}:${index}`}>
            <PlainButton type="button" className="flex w-full gap-2 rounded px-2 py-0.5 text-left hover:bg-muted md:min-h-0" onClick={() => onOpen(place.path, place.line, place.column)}>
              <span className="shrink-0 font-mono text-muted-foreground">{place.path}:{place.line}</span>
              <span className="min-w-0 flex-1 truncate font-mono">{place.text || ""}</span>
            </PlainButton>
          </li>
        ))}
      </ul>
    </div>
  );
}

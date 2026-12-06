// Search in the project's files (rg on the host, grep where rg is missing):
// text or a regular expression, optionally only some files; a hit opens the
// file at its line.
import { useState } from "react";
import { FileText, Loader2, Search } from "lucide-react";
import { v8Api } from "@/api/v8";
import { Checkbox } from "@/components/ui/checkbox";
import { Input } from "@/components/ui/input";
import { PlainButton } from "@/components/ui/plain-button";
import { errorMessage } from "@/errors";
import { useI18n } from "@/i18n";
import { groupHits, ideBase, parseSearch, type SearchHit } from "@/lib/ide";

export function IDESearch({ workspaceId, onOpen }: { workspaceId: string; onOpen: (path: string, line: number) => void }) {
  const { t } = useI18n();
  const [query, setQuery] = useState("");
  const [glob, setGlob] = useState("");
  const [regex, setRegex] = useState(false);
  const [matchCase, setMatchCase] = useState(false);
  const [busy, setBusy] = useState(false);
  const [result, setResult] = useState<{ hits: SearchHit[]; truncated: boolean } | null>(null);
  const [failed, setFailed] = useState("");

  async function run() {
    if (!query.trim()) return;
    setBusy(true);
    setFailed("");
    try {
      const params = new URLSearchParams({ q: query, ...(glob.trim() ? { glob: glob.trim() } : {}), ...(regex ? { regex: "1" } : {}), ...(matchCase ? { case: "1" } : {}) });
      const response = await v8Api.call<{ result?: { matches?: string; truncated?: boolean } }>("GET", `${ideBase(workspaceId)}/search?${params.toString()}`);
      setResult({ hits: parseSearch(response.result?.matches || ""), truncated: Boolean(response.result?.truncated) });
    } catch (error) {
      setResult(null);
      setFailed(errorMessage(error, t));
    } finally {
      setBusy(false);
    }
  }

  const groups = result ? groupHits(result.hits) : [];
  return (
    <div className="flex min-h-0 flex-1 flex-col" data-testid="ide-search">
      <form className="grid shrink-0 gap-1.5 px-2 pb-2" onSubmit={(event) => { event.preventDefault(); void run(); }}>
        <Input value={query} onChange={(event) => setQuery(event.target.value)} placeholder={t("ide.searchPlaceholder")} aria-label={t("ide.search")} spellCheck={false} className="h-8 font-mono text-xs" autoFocus />
        <Input value={glob} onChange={(event) => setGlob(event.target.value)} placeholder={t("ide.searchGlob")} aria-label={t("ide.searchGlob")} spellCheck={false} className="h-8 font-mono text-xs" />
        <div className="flex items-center gap-3 text-xs">
          <label className="flex items-center gap-1"><Checkbox checked={regex} onChange={(event) => setRegex(event.target.checked)} />{t("ide.searchRegex")}</label>
          <label className="flex items-center gap-1"><Checkbox checked={matchCase} onChange={(event) => setMatchCase(event.target.checked)} />{t("ide.searchCase")}</label>
          <PlainButton type="submit" disabled={busy || !query.trim()} className="ml-auto rounded p-1 text-muted-foreground hover:bg-muted md:min-h-0 md:min-w-0" aria-label={t("ide.search")}>{busy ? <Loader2 className="h-3.5 w-3.5 animate-spin" /> : <Search className="h-3.5 w-3.5" />}</PlainButton>
        </div>
      </form>
      <div className="min-h-0 flex-1 overflow-y-auto px-1 pb-3 text-xs">
        {busy && <p className="px-2 text-muted-foreground">{t("ide.searching")}</p>}
        {failed && <p className="px-2 text-destructive">{failed}</p>}
        {!busy && result && (
          <>
            <p className="px-2 pb-1 text-muted-foreground">{result.hits.length === 0 ? t("ide.searchNone") : t("ide.searchCount", { files: groups.length, n: result.hits.length })}{result.truncated ? ` · ${t("ide.searchTruncated")}` : ""}</p>
            <ul>
              {groups.map((group) => (
                <li key={group.path} className="pb-1">
                  <p className="flex items-center gap-1 truncate px-2 py-0.5 font-medium" title={group.path}><FileText className="h-3.5 w-3.5 shrink-0 text-muted-foreground" />{group.path}</p>
                  <ul>
                    {group.hits.map((hit) => (
                      <li key={`${hit.line}:${hit.text.slice(0, 20)}`}>
                        <PlainButton type="button" className="flex w-full gap-2 rounded px-2 py-0.5 pl-6 text-left hover:bg-muted md:min-h-0" onClick={() => onOpen(hit.path, hit.line)}>
                          <span className="w-8 shrink-0 text-right tabular-nums text-muted-foreground">{hit.line}</span>
                          <span className="min-w-0 flex-1 truncate font-mono">{hit.text.trim()}</span>
                        </PlainButton>
                      </li>
                    ))}
                  </ul>
                </li>
              ))}
            </ul>
          </>
        )}
      </div>
    </div>
  );
}

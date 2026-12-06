// Search in the project's files (rg on the host, grep where rg is missing):
// text or a regular expression, optionally only some files; a hit opens the
// file at its line. Replace all rewrites the files listed, each checked
// against the version read so nobody's newer change is lost; files with
// unsaved edits in a tab are skipped.
import { useState } from "react";
import { FileText, Loader2, Replace, Search } from "lucide-react";
import { v8Api } from "@/api/v8";
import { useConfirm } from "@/components/confirm-dialog";
import { Button } from "@/components/ui/button";
import { useToast } from "@/components/ui/toast";
import { Checkbox } from "@/components/ui/checkbox";
import { Input } from "@/components/ui/input";
import { PlainButton } from "@/components/ui/plain-button";
import { errorMessage } from "@/errors";
import { useI18n } from "@/i18n";
import { groupHits, ideBase, parseSearch, replaceAllIn, searchPattern, type SearchHit } from "@/lib/ide";

export function IDESearch({ workspaceId, onOpen, dirty, onReplaced }: { workspaceId: string; onOpen: (path: string, line: number) => void; dirty?: (path: string) => boolean; onReplaced?: (paths: string[]) => void }) {
  const { t } = useI18n();
  const { toast } = useToast();
  const [confirm, confirmDialog] = useConfirm();
  const [replacement, setReplacement] = useState("");
  const [replacing, setReplacing] = useState(false);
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

  async function replaceAll() {
    if (!result || result.hits.length === 0) return;
    const pattern = searchPattern(query, { regex, matchCase });
    if (!pattern) return toast(t("ide.replaceBadRegex"));
    const paths = groupHits(result.hits).map((group) => group.path);
    const ask = `${t("ide.replaceConfirm", { files: paths.length, n: result.hits.length })}${result.truncated ? ` ${t("ide.replaceTruncated")}` : ""}`;
    if (!(await confirm(ask))) return;
    setReplacing(true);
    const base = ideBase(workspaceId);
    const changed: string[] = [];
    let count = 0;
    let skipped = 0;
    try {
      for (const path of paths) {
        if (dirty?.(path)) {
          skipped += 1;
          continue;
        }
        const response = await v8Api.call<{ file: { content: string; hash: string; binary?: boolean } }>("GET", `${base}/file?${new URLSearchParams({ path }).toString()}`);
        if (response.file.binary) continue;
        const next = replaceAllIn(response.file.content || "", pattern, replacement, regex);
        if (next.count === 0) continue;
        await v8Api.call("PUT", `${base}/file`, { path, content: next.text, expectedHash: response.file.hash });
        changed.push(path);
        count += next.count;
      }
      toast(t("ide.replaceDone", { files: changed.length, n: count }), skipped ? t("ide.replaceSkipped", { n: skipped }) : undefined);
    } catch (error) {
      toast(t("ide.replaceFailed"), errorMessage(error, t));
    } finally {
      setReplacing(false);
      if (changed.length) onReplaced?.(changed);
      void run();
    }
  }

  const groups = result ? groupHits(result.hits) : [];
  return (
    <div className="flex min-h-0 flex-1 flex-col" data-testid="ide-search">
      <form className="grid shrink-0 gap-1.5 px-2 pb-2" onSubmit={(event) => { event.preventDefault(); void run(); }}>
        <Input value={query} onChange={(event) => setQuery(event.target.value)} placeholder={t("ide.searchPlaceholder")} aria-label={t("ide.search")} spellCheck={false} className="h-8 font-mono text-xs" autoFocus />
        <div className="flex items-center gap-1">
          <Input value={replacement} onChange={(event) => setReplacement(event.target.value)} placeholder={t("ide.replacePlaceholder")} aria-label={t("ide.replacePlaceholder")} spellCheck={false} className="h-8 flex-1 font-mono text-xs" />
          <Button type="button" size="sm" variant="outline" className="h-8 shrink-0 px-2" disabled={!result || result.hits.length === 0 || busy || replacing} loading={replacing} title={t("ide.replaceAll")} aria-label={t("ide.replaceAll")} onClick={() => void replaceAll()} data-testid="ide-replace-all"><Replace className="h-3.5 w-3.5" /></Button>
        </div>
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
      {confirmDialog}
    </div>
  );
}

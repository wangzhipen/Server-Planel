// Search in the project's files (rg on the host, grep where rg is missing):
// text or a regular expression, optionally only some files; a hit opens the
// file at its line. Replace all rewrites the files listed, each checked
// against the version read so nobody's newer change is lost; files with
// unsaved edits in a tab are skipped.
import { useEffect, useMemo, useRef, useState, type ReactNode } from "react";
import { ChevronDown, ChevronRight, FileText, Loader2, Replace, Search, X } from "lucide-react";
import { v8Api } from "@/api/v8";
import { useConfirm } from "@/components/confirm-dialog";
import { Button } from "@/components/ui/button";
import { useToast } from "@/components/ui/toast";
import { Checkbox } from "@/components/ui/checkbox";
import { Input } from "@/components/ui/input";
import { PlainButton } from "@/components/ui/plain-button";
import { errorMessage } from "@/errors";
import { useI18n } from "@/i18n";
import { countMatches, groupHits, ideBase, matchesIn, parseSearch, replaceAllIn, searchPattern, type SearchHit } from "@/lib/ide";

/** One result line with its matches marked. */
function marked(text: string, pattern: RegExp | null): ReactNode {
  const trimmed = text.replace(/^\s+/, "");
  const shift = text.length - trimmed.length;
  const found = pattern ? matchesIn(text, pattern) : [];
  if (found.length === 0) return trimmed;
  const out: ReactNode[] = [];
  let at = shift;
  for (const [index, match] of found.entries()) {
    if (match.column < at) continue;
    out.push(text.slice(at, match.column));
    out.push(<mark key={index} className="rounded-sm bg-warning/30 px-px text-foreground">{text.slice(match.column, match.column + match.length)}</mark>);
    at = match.column + match.length;
  }
  out.push(text.slice(at));
  return out;
}

export function IDESearch({ workspaceId, onOpen, dirty, onReplaced, focusSignal = 0 }: { workspaceId: string; onOpen: (path: string, line: number, column?: number, length?: number) => void; dirty?: (path: string) => boolean; onReplaced?: (paths: string[]) => void; focusSignal?: number }) {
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
  const [searched, setSearched] = useState<{ query: string; regex: boolean; matchCase: boolean } | null>(null);
  const [folded, setFolded] = useState<Set<string>>(() => new Set());
  const [elapsed, setElapsed] = useState(0);
  const controller = useRef<AbortController | null>(null);
  const input = useRef<HTMLInputElement>(null);
  useEffect(() => {
    if (focusSignal) { input.current?.focus(); input.current?.select(); }
  }, [focusSignal]);
  useEffect(() => () => controller.current?.abort(), []);
  // A long search shows how long it has taken, with a way to stop it.
  useEffect(() => {
    if (!busy) return;
    const started = Date.now();
    setElapsed(0);
    const timer = window.setInterval(() => setElapsed(Math.round((Date.now() - started) / 1000)), 1000);
    return () => window.clearInterval(timer);
  }, [busy]);
  const pattern = useMemo(() => (searched ? searchPattern(searched.query, searched) : null), [searched]);

  async function run() {
    if (!query.trim()) return;
    controller.current?.abort();
    const mine = new AbortController();
    controller.current = mine;
    setBusy(true);
    setFailed("");
    try {
      const params = new URLSearchParams({ q: query, ...(glob.trim() ? { glob: glob.trim() } : {}), ...(regex ? { regex: "1" } : {}), ...(matchCase ? { case: "1" } : {}) });
      const response = await v8Api.call<{ result?: { matches?: string; truncated?: boolean } }>("GET", `${ideBase(workspaceId)}/search?${params.toString()}`, undefined, { signal: mine.signal });
      if (mine.signal.aborted) return;
      setResult({ hits: parseSearch(response.result?.matches || ""), truncated: Boolean(response.result?.truncated) });
      setSearched({ query, regex, matchCase });
      setFolded(new Set());
    } catch (error) {
      if (mine.signal.aborted) return;
      setResult(null);
      setFailed(errorMessage(error, t));
    } finally {
      if (controller.current === mine) {
        controller.current = null;
        setBusy(false);
      }
    }
  }
  function stop() {
    controller.current?.abort();
    controller.current = null;
    setBusy(false);
  }

  async function replaceAll() {
    if (!result || result.hits.length === 0) return;
    const pattern = searchPattern(query, { regex, matchCase });
    if (!pattern) return toast(t("ide.replaceBadRegex"));
    const paths = groupHits(result.hits).map((group) => group.path);
    const ask = `${t("ide.replaceConfirm", { files: paths.length, n: countMatches(result.hits, pattern) })}${result.truncated ? ` ${t("ide.replaceTruncated")}` : ""}`;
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
        <Input ref={input} value={query} onChange={(event) => setQuery(event.target.value)} placeholder={t("ide.searchPlaceholder")} aria-label={t("ide.search")} spellCheck={false} className="h-8 font-mono text-xs" autoFocus />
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
        {busy && (
          <p className="flex items-center gap-2 px-2 text-muted-foreground" role="status">
            <Loader2 className="h-3.5 w-3.5 animate-spin" />
            <span className="flex-1">{t("ide.searching")}{elapsed >= 2 ? ` · ${t("ide.searchElapsed", { n: elapsed })}` : ""}</span>
            <PlainButton type="button" className="flex items-center gap-0.5 rounded px-1 hover:bg-muted md:min-h-0" onClick={stop}><X className="h-3 w-3" />{t("ide.searchStop")}</PlainButton>
          </p>
        )}
        {busy && elapsed >= 5 && <p className="px-2 pt-1 text-micro text-muted-foreground">{t("ide.searchSlowHint")}</p>}
        {failed && <p className="px-2 text-destructive">{failed}</p>}
        {!busy && result && (
          <>
            <p className="px-2 pb-1 text-muted-foreground">{result.hits.length === 0 ? t("ide.searchNone") : t("ide.searchCount", { files: groups.length, n: countMatches(result.hits, pattern) })}{result.truncated ? ` · ${t("ide.searchTruncated")}` : ""}</p>
            <ul>
              {groups.map((group) => (
                <li key={group.path} className="pb-1">
                  <PlainButton type="button" className="flex w-full items-center gap-1 rounded px-1 py-0.5 text-left font-medium hover:bg-muted md:min-h-0" title={group.path} aria-expanded={!folded.has(group.path)} onClick={() => setFolded((set) => { const next = new Set(set); if (next.has(group.path)) next.delete(group.path); else next.add(group.path); return next; })}>
                    {folded.has(group.path) ? <ChevronRight className="h-3 w-3 shrink-0" /> : <ChevronDown className="h-3 w-3 shrink-0" />}
                    <FileText className="h-3.5 w-3.5 shrink-0 text-muted-foreground" />
                    <span className="truncate">{group.path.split("/").pop()}</span>
                    <span className="min-w-0 flex-1 truncate text-micro font-normal text-muted-foreground">{group.path.split("/").slice(0, -1).join("/")}</span>
                    <span className="shrink-0 rounded-full bg-muted px-1.5 text-micro tabular-nums text-muted-foreground">{countMatches(group.hits, pattern)}</span>
                  </PlainButton>
                  {!folded.has(group.path) && (
                    <ul>
                      {group.hits.map((hit) => {
                        const first = pattern ? matchesIn(hit.text, pattern)[0] : undefined;
                        return (
                          <li key={`${hit.line}:${hit.text.slice(0, 20)}`}>
                            <PlainButton type="button" className="flex w-full gap-2 rounded px-2 py-0.5 pl-6 text-left hover:bg-muted md:min-h-0" onClick={() => onOpen(hit.path, hit.line, first ? first.column + 1 : 1, first?.length)}>
                              <span className="w-8 shrink-0 text-right tabular-nums text-muted-foreground">{hit.line}</span>
                              <span className="min-w-0 flex-1 truncate font-mono">{marked(hit.text, pattern)}</span>
                            </PlainButton>
                          </li>
                        );
                      })}
                    </ul>
                  )}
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

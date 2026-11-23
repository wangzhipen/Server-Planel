// "@" in the composer (DA9): a menu of the workspace's files and folders,
// its terminals and the last error; what is picked shows as a chip and is
// read and attached when the message is sent.
import { useEffect, useMemo, useRef, useState, type KeyboardEvent, type RefObject } from "react";
import { File, Folder, SquareTerminal, TriangleAlert, X } from "lucide-react";
import { v8Api } from "@/api/v8";
import { PlainButton } from "@/components/ui/plain-button";
import { useI18n } from "@/i18n";
import "@/i18n/pages/ai-extensions";
import { AT_FILE_LIMIT, AT_MAX, AT_TERMINAL_LIMIT, atFolder, atQuery, lastError, placeReference, referenceBlock, tail, withReferences, type AtReference, type ReferenceWords } from "@/lib/ai-at-references";
import { parseTerminalRead, parseTerminals, type PanelTerminal, type PanelWorkspace } from "@/lib/ai-side-panel";
import { parseTree, type TreeEntry } from "@/lib/ai-workspace";
import { cn } from "@/lib/utils";

const wsBase = (id: string) => `/api/v8/ai/workspaces/${encodeURIComponent(id)}`;

type AtEntry = { key: string; kind: "file" | "dir" | "terminal" | "error"; label: string; detail?: string; reference: AtReference };

type Items = Parameters<typeof lastError>[0];

export function useAtMenu({ input, setInput, inputRef, workspaces, items, references, setReferences, toast, sample }: {
  input: string;
  setInput: (value: string) => void;
  inputRef: RefObject<HTMLTextAreaElement | null>;
  workspaces: PanelWorkspace[];
  items: Items;
  references: AtReference[];
  setReferences: (update: (current: AtReference[]) => AtReference[]) => void;
  toast: (title: string, detail?: string) => void;
  sample?: { tree: Record<string, string>; terminals: PanelTerminal[] };
}) {
  const { t } = useI18n();
  const caret = inputRef.current?.selectionStart ?? input.length;
  const found = atQuery(input, caret);
  const [closedAt, setClosedAt] = useState("");
  const open = found !== null && closedAt !== input;
  const workspace = workspaces[0];
  const folder = found ? atFolder(found.query) : { dir: ".", name: "" };
  const [trees, setTrees] = useState<Record<string, TreeEntry[]>>({});
  const [terminals, setTerminals] = useState<PanelTerminal[]>([]);
  const [active, setActive] = useState(0);
  const loadedTerminals = useRef("");
  const treeKey = workspace ? workspace.id + "|" + folder.dir : "";
  useEffect(() => {
    if (!open || !workspace || trees[treeKey]) return;
    let cancelled = false;
    const load = sample ? Promise.resolve(sample.tree[folder.dir] || "") : v8Api.call<{ tree: { tree?: string } }>("GET", `${wsBase(workspace.id)}/tree?${new URLSearchParams({ path: folder.dir, depth: "1" }).toString()}`).then((response) => response.tree?.tree || "");
    load.then((text) => { if (!cancelled) setTrees((current) => ({ ...current, [treeKey]: parseTree(text, folder.dir) })); }).catch(() => { if (!cancelled) setTrees((current) => ({ ...current, [treeKey]: [] })); });
    return () => { cancelled = true; };
  }, [open, treeKey, workspace, folder.dir, trees, sample]);
  const ids = workspaces.map((ws) => ws.id).join(",");
  useEffect(() => {
    if (!open || loadedTerminals.current === ids) return;
    loadedTerminals.current = ids;
    if (sample) {
      setTerminals(sample.terminals);
      return;
    }
    let cancelled = false;
    const controller = new AbortController();
    void (async () => {
      const list: PanelTerminal[] = [];
      for (const id of ids.split(",").filter(Boolean)) {
        if (cancelled) return;
        try {
          list.push(...parseTerminals(id, await v8Api.call<unknown>("GET", `${wsBase(id)}/terminals`, undefined, { signal: controller.signal })));
        } catch {
          // A workspace whose computer is offline has no terminals to offer.
        }
      }
      if (!cancelled) setTerminals(list);
    })();
    return () => {
      cancelled = true;
      controller.abort();
    };
  }, [open, ids, sample]);
  const errorText = useMemo(() => lastError(items), [items]);
  const entries = useMemo<AtEntry[]>(() => {
    if (!found) return [];
    const needle = folder.name.toLowerCase();
    const out: AtEntry[] = [];
    if (!found.query && errorText) out.push({ key: "error", kind: "error", label: t("aiExtensions.atError"), detail: errorText.split("\n", 1)[0], reference: { kind: "error", text: errorText, label: t("aiExtensions.atError") } });
    const files = (trees[treeKey] || []).filter((entry) => !needle || entry.name.toLowerCase().includes(needle));
    files.sort((left, right) => Number(right.name.toLowerCase().startsWith(needle)) - Number(left.name.toLowerCase().startsWith(needle)));
    for (const entry of files.slice(0, 30)) {
      if (!workspace) break;
      out.push({ key: "f:" + entry.path, kind: entry.dir ? "dir" : "file", label: entry.path + (entry.dir ? "/" : ""), detail: entry.size, reference: { kind: entry.dir ? "dir" : "file", workspaceId: workspace.id, path: entry.path, label: entry.path + (entry.dir ? "/" : "") } });
    }
    for (const terminal of terminals) {
      if (needle && !terminal.name.toLowerCase().includes(needle)) continue;
      const label = `${t("aiExtensions.atTerminals")}:${terminal.name}`;
      out.push({ key: "t:" + terminal.workspaceId + terminal.id, kind: "terminal", label: terminal.name, detail: terminal.dir, reference: { kind: "terminal", workspaceId: terminal.workspaceId, termId: terminal.id, label } });
    }
    return out;
  }, [found, folder.name, errorText, trees, treeKey, terminals, workspace, t]);
  const shown = Math.min(active, Math.max(0, entries.length - 1));

  function place(label: string, keepOpen = false) {
    if (!found) return;
    const next = placeReference(input, found.start, caret, label);
    const text = keepOpen ? next.text.replace(/ $/, "") : next.text;
    setInput(text);
    window.setTimeout(() => { const element = inputRef.current; if (element) { element.focus(); const at = keepOpen ? next.caret - 1 : next.caret; element.setSelectionRange(at, at); } }, 0);
  }
  function pick(entry: AtEntry) {
    setActive(0);
    if (references.length >= AT_MAX) {
      toast(t("aiExtensions.atTooMany", { n: AT_MAX }));
      return;
    }
    if (!references.some((item) => item.label === entry.reference.label)) setReferences((current) => [...current, entry.reference]);
    place(entry.reference.label);
  }
  /** The composer's keys while the menu shows; true when used here. */
  function onKeyDown(event: KeyboardEvent<HTMLTextAreaElement>): boolean {
    if (!open || event.nativeEvent.isComposing) return false;
    const count = entries.length;
    if (event.key === "Escape") { event.preventDefault(); setClosedAt(input); return true; }
    if (!count) return false;
    if (event.key === "ArrowDown") { event.preventDefault(); setActive((shown + 1) % count); return true; }
    if (event.key === "ArrowUp") { event.preventDefault(); setActive((shown - 1 + count) % count); return true; }
    const entry = entries[shown];
    if (event.key === "Tab" && entry.kind === "dir") { event.preventDefault(); setActive(0); place(entry.label, true); return true; }
    if (event.key === "Enter" || event.key === "Tab") { event.preventDefault(); pick(entry); return true; }
    return false;
  }
  const menu = open ? (
    <div role="listbox" aria-label={t("aiExtensions.atMenu")} data-testid="at-menu" className="absolute bottom-full left-0 right-0 z-20 mb-2 max-h-72 overflow-y-auto rounded-xl border bg-card text-card-foreground shadow-elev2">
      {!workspace && <p className="px-3 py-2 text-xs text-muted-foreground">{t("aiExtensions.atNoWorkspace")}</p>}
      {entries.length === 0 && workspace && <p className="px-3 py-2.5 text-xs text-muted-foreground">{t("aiExtensions.atNone")}</p>}
      {entries.map((entry, index) => {
        const Icon = entry.kind === "dir" ? Folder : entry.kind === "terminal" ? SquareTerminal : entry.kind === "error" ? TriangleAlert : File;
        return (
          <PlainButton key={entry.key} type="button" role="option" aria-selected={index === shown} onMouseDown={(event) => event.preventDefault()} onClick={() => pick(entry)} className={cn("flex w-full items-center gap-2 px-3 py-1.5 text-left text-sm", index === shown ? "bg-primary/10" : "hover:bg-muted")}>
            <Icon className={cn("h-3.5 w-3.5 shrink-0", entry.kind === "error" ? "text-destructive" : entry.kind === "dir" ? "text-primary/70" : "text-muted-foreground")} />
            <span className={cn("min-w-0 truncate", entry.kind === "file" || entry.kind === "dir" ? "font-mono text-xs" : "")}>{entry.label}</span>
            {entry.detail && <span className="ml-auto min-w-0 max-w-[45%] shrink truncate text-micro text-muted-foreground">{entry.detail}</span>}
          </PlainButton>
        );
      })}
      <p className="border-t px-3 py-1.5 text-micro text-muted-foreground">{t("aiExtensions.atHint")}</p>
    </div>
  ) : null;
  return { open, onKeyDown, menu };
}

export function ReferenceChips({ references, onRemove }: { references: AtReference[]; onRemove: (label: string) => void }) {
  const { t } = useI18n();
  if (!references.length) return null;
  return (
    <div className="flex flex-wrap gap-1.5 px-3 pt-2" data-testid="at-chips">
      {references.map((reference) => {
        const Icon = reference.kind === "dir" ? Folder : reference.kind === "terminal" ? SquareTerminal : reference.kind === "error" ? TriangleAlert : File;
        return (
          <span key={reference.label} className="inline-flex max-w-[16rem] items-center gap-1 rounded-md border border-border/70 bg-muted/60 py-0.5 pl-1.5 pr-0.5 text-micro">
            <Icon className="h-3 w-3 shrink-0 text-muted-foreground" />
            <span className="min-w-0 truncate font-mono">{reference.label}</span>
            <PlainButton type="button" aria-label={t("aiExtensions.atRemove", { label: reference.label })} title={t("aiExtensions.atRemove", { label: reference.label })} onClick={() => onRemove(reference.label)} className="grid h-4 w-4 place-items-center rounded text-muted-foreground hover:bg-background hover:text-foreground md:min-h-0"><X className="h-3 w-3" /></PlainButton>
          </span>
        );
      })}
    </div>
  );
}

/** The message with the attachments read now; any that cannot be read is
 * left out and reported. */
export async function attachReferences(message: string, references: AtReference[], t: ReturnType<typeof useI18n>["t"], toast: (title: string) => void): Promise<string> {
  if (!references.length) return message;
  const words: ReferenceWords = { file: t("aiExtensions.refFile"), dir: t("aiExtensions.refDir"), terminal: t("aiExtensions.refTerminal"), error: t("aiExtensions.refError"), partial: t("aiExtensions.refPartial"), tooLong: t("aiExtensions.refTooLong") };
  const blocks = await Promise.all(references.map(async (reference) => {
    try {
      if (reference.kind === "file") {
        const response = await v8Api.call<{ file: { content?: string; binary?: boolean } }>("GET", `${wsBase(reference.workspaceId)}/raw?${new URLSearchParams({ path: reference.path }).toString()}`);
        if (response.file?.binary) throw new Error("binary");
        const content = response.file?.content || "";
        return referenceBlock(reference, content.slice(0, AT_FILE_LIMIT), content.length > AT_FILE_LIMIT, words);
      }
      if (reference.kind === "dir") {
        const response = await v8Api.call<{ tree: { tree?: string } }>("GET", `${wsBase(reference.workspaceId)}/tree?${new URLSearchParams({ path: reference.path, depth: "2" }).toString()}`);
        const text = response.tree?.tree || "";
        return referenceBlock(reference, text.slice(0, AT_FILE_LIMIT), text.length > AT_FILE_LIMIT, words);
      }
      if (reference.kind === "terminal") {
        const read = parseTerminalRead(await v8Api.call<unknown>("GET", `${wsBase(reference.workspaceId)}/terminals/${encodeURIComponent(reference.termId)}?offset=0`));
        const end = tail(read.text, AT_TERMINAL_LIMIT);
        return referenceBlock(reference, end.text, end.truncated, words);
      }
      return referenceBlock(reference, reference.text.slice(0, AT_TERMINAL_LIMIT), reference.text.length > AT_TERMINAL_LIMIT, words);
    } catch {
      toast(t("aiExtensions.atReadFailed", { label: reference.label }));
      return "";
    }
  }));
  return withReferences(message, blocks.filter(Boolean), words.tooLong);
}

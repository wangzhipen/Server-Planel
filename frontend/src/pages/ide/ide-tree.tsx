// The project's files: one level at a time, folders first. Each row has its
// own menu (new file or folder inside, rename or move, delete, copy path,
// terminal here). Expanded folders are kept by the page, so a refresh keeps
// them open.
import { useEffect, useState, type DragEvent, type MouseEvent } from "react";
import { Bot, ChevronDown, ChevronRight, Copy, Download, File, FilePlus2, Folder, FolderOpen, FolderPlus, Loader2, MoreHorizontal, Pencil, RefreshCw, SquareTerminal, Trash2, Upload, X } from "lucide-react";
import { v8Api } from "@/api/v8";
import { Button } from "@/components/ui/button";
import { DropdownMenu, type DropdownItem } from "@/components/ui/dropdown-menu";
import { PlainButton } from "@/components/ui/plain-button";
import { errorMessage } from "@/errors";
import { useI18n } from "@/i18n";
import { parseTree, type TreeEntry } from "@/lib/ai-workspace";
import { ideBase, type IDEChange } from "@/lib/ide";
import { GIT_LETTER, GIT_TONE, type GitMarks } from "@/lib/ide-git";
import { cn } from "@/lib/utils";

export type TreeActions = {
  /** One click: the file in the preview tab. */
  open: (path: string) => void;
  /** Double click: a tab of its own. */
  pin?: (path: string) => void;
  /** Right click: the row's menu at the pointer. */
  menu?: (event: MouseEvent, items: DropdownItem[]) => void;
  newFile: (dir: string) => void;
  newFolder: (dir: string) => void;
  rename: (entry: TreeEntry) => void;
  remove: (entry: TreeEntry) => void;
  copyPath: (path: string) => void;
  /** Only for a folder on this computer, in the Windows client. */
  reveal?: (path: string) => void;
  terminal: (dir: string) => void;
  /** Drag and drop: the file or folder into the folder dir ("" the top). */
  move?: (entry: TreeEntry, dir: string) => void;
  /** Files from the computer into the folder dir; none: pick them. */
  upload?: (dir: string, files?: File[]) => void;
  /** The file, or the folder packed, to the computer. */
  download?: (entry: TreeEntry) => void;
};

const fromComputer = (event: DragEvent<HTMLElement>) => !dragged && Array.from(event.dataTransfer.types).includes("Files");

// The row being dragged (one tree on the page at a time).
let dragged: TreeEntry | null = null;
const DROP = ["bg-primary/15", "outline", "outline-1", "outline-primary/50"];

/** Drop handlers for a folder (or a file, which drops into its folder). */
function dropTarget(actions: TreeActions, dir: string) {
  if (!actions.move && !actions.upload) return {};
  const leave = (event: DragEvent<HTMLElement>) => event.currentTarget.classList.remove(...DROP);
  return {
    onDragOver: (event: DragEvent<HTMLElement>) => {
      const upload = Boolean(actions.upload) && fromComputer(event);
      if (!upload && !(dragged && actions.move)) return;
      event.preventDefault();
      event.stopPropagation();
      event.dataTransfer.dropEffect = upload ? "copy" : "move";
      event.currentTarget.classList.add(...DROP);
    },
    onDragLeave: leave,
    onDrop: (event: DragEvent<HTMLElement>) => {
      leave(event);
      if (actions.upload && fromComputer(event)) {
        event.preventDefault();
        event.stopPropagation();
        const files = Array.from(event.dataTransfer.files);
        if (files.length) actions.upload(dir, files);
        return;
      }
      if (!dragged) return;
      event.preventDefault();
      event.stopPropagation();
      const entry = dragged;
      dragged = null;
      actions.move?.(entry, dir);
    },
  };
}

/** What to offer when the project's own folder cannot be listed (deleted or
 * moved, host offline): found by Joan, r518, where the tree only said
 * "加载失败". */
type RootFailure = { root: string; onSwitch: () => void; onForget?: () => void };

export function FileTree({ workspaceId, root, version, active, expanded, marks, git, onToggle, onSwitch, onForget, actions }: { workspaceId: string; root: string; version: number; active: string; expanded: Set<string>; marks: Map<string, IDEChange>; git?: GitMarks; onToggle: (path: string) => void; onSwitch: () => void; onForget?: () => void; actions: TreeActions }) {
  return (
    <div className="min-h-0 flex-1 overflow-y-auto px-1 pb-3 text-xs" data-testid="ide-tree" {...dropTarget(actions, "")}>
      <TreeLevel workspaceId={workspaceId} dir="" depth={0} version={version} active={active} expanded={expanded} marks={marks} git={git} onToggle={onToggle} actions={actions} rootFailure={{ root, onSwitch, onForget }} />
    </div>
  );
}

function TreeLevel({ workspaceId, dir, depth, version, active, expanded, marks, git, onToggle, actions, rootFailure }: { workspaceId: string; dir: string; depth: number; version: number; active: string; expanded: Set<string>; marks: Map<string, IDEChange>; git?: GitMarks; onToggle: (path: string) => void; actions: TreeActions; rootFailure?: RootFailure }) {
  const { t } = useI18n();
  const [entries, setEntries] = useState<TreeEntry[] | null>(null);
  const [failed, setFailed] = useState("");
  const [retry, setRetry] = useState(0);
  useEffect(() => {
    let cancelled = false;
    setFailed("");
    v8Api
      .call<{ tree: { tree?: string } }>("GET", `${ideBase(workspaceId)}/tree?${new URLSearchParams({ path: dir || ".", depth: "1" }).toString()}`)
      .then((response) => { if (!cancelled) setEntries(parseTree(response.tree?.tree || "", dir).filter((entry) => entry.path !== ".server-panel" && entry.name !== ".git")); })
      .catch((error) => { if (!cancelled) setFailed(errorMessage(error, t) || t("ide.loadFailed")); });
    return () => { cancelled = true; };
  }, [workspaceId, dir, version, retry, t]);
  const pad = { paddingLeft: `${depth * 12 + 6}px` };
  if (failed && rootFailure) {
    return (
      <div className="m-2 rounded-lg border border-destructive/30 bg-destructive/5 p-3 text-xs" role="alert" data-testid="ide-root-failed">
        <p className="text-sm font-medium text-destructive">{t("ide.projectFailed")}</p>
        <p className="mt-1 break-all font-mono text-muted-foreground">{rootFailure.root}</p>
        <p className="mt-2">{failed}</p>
        <p className="mt-1 text-muted-foreground">{t("ide.projectFailedHint")}</p>
        <div className="mt-2 flex flex-wrap gap-1.5">
          <Button size="sm" variant="outline" onClick={() => setRetry((value) => value + 1)}><RefreshCw className="h-3.5 w-3.5" />{t("ide.retry")}</Button>
          <Button size="sm" variant="outline" onClick={rootFailure.onSwitch}><FolderOpen className="h-3.5 w-3.5" />{t("ide.switchProject")}</Button>
          {rootFailure.onForget && <Button size="sm" variant="ghost" onClick={rootFailure.onForget}><X className="h-3.5 w-3.5" />{t("ide.recentRemove")}</Button>}
        </div>
      </div>
    );
  }
  if (failed) {
    return (
      <p className="flex items-center gap-1 py-1 text-destructive" style={pad} title={failed}>
        <span className="min-w-0 flex-1 truncate">{failed}</span>
        <PlainButton type="button" className="shrink-0 rounded px-1 text-primary hover:underline" onClick={() => setRetry((value) => value + 1)}>{t("ide.retry")}</PlainButton>
      </p>
    );
  }
  if (!entries) return <p className="flex items-center gap-1 py-1 text-muted-foreground" style={pad}><Loader2 className="h-3 w-3 animate-spin" />{t("ide.loading")}</p>;
  if (entries.length === 0 && depth > 0) return <p className="py-1 text-muted-foreground" style={pad}>{t("ide.emptyDir")}</p>;
  return (
    <ul role={depth === 0 ? "tree" : "group"}>
      {entries.map((entry) => {
        const open = expanded.has(entry.path);
        const marked = entry.dir ? [...marks.keys()].some((path) => path.startsWith(entry.path + "/")) : marks.has(entry.path);
        const gitState = entry.dir ? git?.dirs.get(entry.path) : git?.files.get(entry.path);
        const here = entry.dir ? entry.path : dir;
        const items: DropdownItem[] = [
          { label: t("ide.newFileIn"), icon: <FilePlus2 />, onSelect: () => actions.newFile(here) },
          { label: t("ide.newFolderIn"), icon: <FolderPlus />, onSelect: () => actions.newFolder(here) },
          { separator: true },
          { label: t("ide.rename"), icon: <Pencil />, onSelect: () => actions.rename(entry) },
          ...(actions.upload ? [{ label: t("ideMore.uploadHere"), icon: <Upload />, onSelect: () => actions.upload?.(here) }] : []),
          ...(actions.download ? [{ label: entry.dir ? t("ideMore.downloadFolder") : t("ideMore.download"), icon: <Download />, onSelect: () => actions.download?.(entry) }] : []),
          { separator: true },
          { label: t("ide.copyPath"), icon: <Copy />, onSelect: () => actions.copyPath(entry.path) },
          ...(actions.reveal ? [{ label: t("ide.revealInExplorer"), icon: <FolderOpen />, onSelect: () => actions.reveal?.(entry.path) }] : []),
          { label: t("ide.openTerminalHere"), icon: <SquareTerminal />, onSelect: () => actions.terminal(here) },
          { separator: true },
          { label: t("ide.delete"), icon: <Trash2 />, destructive: true, onSelect: () => actions.remove(entry) },
        ];
        return (
          <li key={entry.path} role="treeitem" aria-expanded={entry.dir ? open : undefined} aria-selected={active === entry.path}>
            <div className={cn("group flex items-center rounded hover:bg-muted", active === entry.path && "bg-muted font-medium")} draggable={Boolean(actions.move)} onDragStart={(event) => { dragged = entry; event.dataTransfer.effectAllowed = "move"; event.dataTransfer.setData("text/plain", entry.path); }} onDragEnd={() => { dragged = null; }} {...dropTarget(actions, entry.dir ? entry.path : dir)}>
              <PlainButton type="button" style={pad} className="flex min-w-0 flex-1 items-center gap-1 px-1 py-0.5 text-left md:min-h-0" onClick={() => (entry.dir ? onToggle(entry.path) : actions.open(entry.path))} onDoubleClick={() => { if (!entry.dir) actions.pin?.(entry.path); }} onContextMenu={actions.menu ? (event) => actions.menu?.(event, entry.dir ? items : [{ label: t("ide.openPinned"), icon: <File />, onSelect: () => actions.pin?.(entry.path) }, { separator: true }, ...items]) : undefined} title={entry.path}>
                {entry.dir ? (open ? <ChevronDown className="h-3 w-3 shrink-0" /> : <ChevronRight className="h-3 w-3 shrink-0" />) : <span className="w-3 shrink-0" />}
                {entry.dir ? <Folder className="h-3.5 w-3.5 shrink-0 text-primary/70" /> : <File className="h-3.5 w-3.5 shrink-0 text-muted-foreground" />}
                <span className={cn("min-w-0 flex-1 truncate", entry.link && "italic", gitState && GIT_TONE[gitState], marked && "text-primary")}>{entry.name}</span>
                {marked && <Bot className="h-3 w-3 shrink-0 text-primary" aria-label={t("ide.aiMark")} />}
                {gitState && <span className={cn("w-3 shrink-0 text-center font-mono text-micro font-semibold", GIT_TONE[gitState])} aria-hidden>{entry.dir ? "•" : GIT_LETTER[gitState]}</span>}
              </PlainButton>
              <span className="shrink-0 opacity-0 focus-within:opacity-100 group-hover:opacity-100 max-md:opacity-100">
                <DropdownMenu label={t("ide.more")} items={items} trigger={<MoreHorizontal className="h-3.5 w-3.5" />} />
              </span>
            </div>
            {entry.dir && open && <TreeLevel workspaceId={workspaceId} dir={entry.path} depth={depth + 1} version={version} active={active} expanded={expanded} marks={marks} git={git} onToggle={onToggle} actions={actions} />}
          </li>
        );
      })}
    </ul>
  );
}

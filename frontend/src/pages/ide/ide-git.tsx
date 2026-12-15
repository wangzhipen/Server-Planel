// Source control: the branch (switch or make one), pull and push, a commit
// of everything saved, and the changed files; a tap compares a file with the
// last commit, and a change can be discarded.
import { useCallback, useEffect, useState } from "react";
import { Archive, ArchiveRestore, ArrowDown, ArrowUp, Check, ChevronDown, ChevronRight, Copy, FileText, GitBranch, GitCommitHorizontal, GitMerge, History, Loader2, Plus, RefreshCw, Trash2, Undo2 } from "lucide-react";
import { Checkbox } from "@/components/ui/checkbox";
import { v8Api } from "@/api/v8";
import { useConfirm } from "@/components/confirm-dialog";
import { DiffView } from "@/components/ai-workspace/code-editor";
import { Button } from "@/components/ui/button";
import { Dialog, DialogContent, DialogHeader, DialogTitle } from "@/components/ui/dialog";
import { PlainButton } from "@/components/ui/plain-button";
import { Select } from "@/components/ui/select";
import { Textarea } from "@/components/ui/textarea";
import { useToast } from "@/components/ui/toast";
import { errorMessage } from "@/errors";
import { useI18n } from "@/i18n";
import { GIT_LETTER, GIT_TONE, gitCanDiscard, validBranch, type GitBranches, type GitFile, type GitStash, type GitStatus } from "@/lib/ide-git";
import { ideBase } from "@/lib/ide";
import { cn } from "@/lib/utils";
import { usePromptText } from "@/pages/ide/ide-prompt";

export type GitRequest = { op: string; path?: string; paths?: string[]; message?: string; branch?: string; ref?: string };
type GitResult = Record<string, unknown> & { diverged?: boolean; conflict?: boolean };

export async function gitCall<T = Record<string, unknown>>(workspaceId: string, request: GitRequest): Promise<T> {
  const response = await v8Api.call<{ result: T }>("POST", `${ideBase(workspaceId)}/git`, request);
  return response.result;
}

const STATUS_KEY = { modified: "ide.gitModified", added: "ide.gitAdded", deleted: "ide.gitDeleted", renamed: "ide.gitRenamed", untracked: "ide.gitUntracked", conflict: "ide.gitConflict" } as const;

export function IDEGit({ workspaceId, status, loading, unsaved, onRefresh, onOpen, onDiff, onChanged }: {
  workspaceId: string;
  status: GitStatus | null;
  loading: boolean;
  unsaved: number;
  onRefresh: () => void;
  onOpen: (path: string) => void;
  onDiff: (path: string) => void;
  /** Files changed on disk by a pull, a branch switch or a discard; none: reload everything. */
  onChanged: (paths?: string[]) => void;
}) {
  const { t } = useI18n();
  const { toast } = useToast();
  const [confirm, confirmDialog] = useConfirm();
  const [askText, promptDialog] = usePromptText();
  const [message, setMessage] = useState("");
  const [busy, setBusy] = useState("");
  const [branches, setBranches] = useState<GitBranches | null>(null);
  // Files left out of the next commit (all are in by default).
  const [excluded, setExcluded] = useState<Set<string>>(() => new Set());
  const [historyOpen, setHistoryOpen] = useState(false);
  const [stashOpen, setStashOpen] = useState(false);
  const [stashTick, setStashTick] = useState(0);
  // A pull that could not fast-forward: ask whether to merge or rebase.
  const [diverged, setDiverged] = useState(false);

  const loadBranches = useCallback(() => {
    gitCall<GitBranches>(workspaceId, { op: "branches" }).then(setBranches).catch(() => setBranches(null));
  }, [workspaceId]);
  useEffect(() => {
    if (status?.repo) loadBranches();
  }, [status?.repo, status?.branch, loadBranches]);

  async function run(op: string, request: GitRequest, done: (result: GitResult) => void) {
    setBusy(op);
    try {
      const result = await gitCall<GitResult>(workspaceId, request);
      if (result.conflict) {
        // Stopped on conflicts: the files are marked; show them in the editor.
        toast(t("ideMore.gitConflicts"));
        onChanged();
        return;
      }
      done(result);
    } catch (error) {
      toast(t("ide.gitFailed"), errorMessage(error, t));
    } finally {
      setBusy("");
      onRefresh();
    }
  }

  const chosen = (status?.files || []).filter((file) => !excluded.has(file.path)).map((file) => file.path);
  const partial = chosen.length > 0 && chosen.length < (status?.files.length || 0);
  const commit = () => {
    if (!message.trim()) return toast(t("ide.gitNeedMessage"));
    if (chosen.length === 0) return toast(t("ide.gitNoneChosen"));
    if (status?.operation) return toast(t("ideMore.gitCommitInOp"));
    void run("commit", { op: "commit", message, ...(partial ? { paths: chosen } : {}) }, (result) => {
      setMessage("");
      setExcluded(new Set());
      toast(t("ide.gitCommitted", { commit: String(result.commit || "") }));
    });
  };
  const init = () => void run("init", { op: "init" }, () => { toast(t("ide.gitInitDone")); onChanged(); });
  const switchTo = (branch: string, create: boolean) => {
    if (unsaved > 0) return toast(t("ide.gitSwitchDirty"));
    void run("switch", { op: create ? "create" : "checkout", branch }, () => {
      toast(t(create ? "ide.gitCreated" : "ide.gitSwitched", { branch }));
      onChanged();
    });
  };
  const newBranch = async () => {
    const name = (await askText(t("ide.gitNewBranchPrompt")))?.trim();
    if (!name) return;
    if (!validBranch(name)) return toast(t("ide.gitBadBranch"));
    switchTo(name, true);
  };
  const discard = async (file: GitFile) => {
    if (!(await confirm(t("ide.gitDiscardConfirm", { path: file.path })))) return;
    void run("discard", { op: "discard", paths: [file.path] }, () => {
      toast(t("ide.gitDiscarded", { path: file.path }));
      onChanged([file.path]);
    });
  };

  const pull = (mode?: "merge" | "rebase") => {
    if (mode && unsaved > 0) return toast(t("ide.gitSwitchDirty"));
    setDiverged(false);
    void run("pull", { op: "pull", ...(mode ? { ref: mode } : {}) }, (result) => {
      if (result.diverged) return setDiverged(true);
      toast(t("ide.gitPulled"));
      onChanged();
    });
  };
  const finish = (op: "continue" | "abort") => {
    if (op === "continue" && unsaved > 0) return toast(t("ideMore.gitSaveFirst"));
    void (async () => {
      if (op === "abort" && !(await confirm(t("ideMore.gitAbortConfirm")))) return;
      void run(op, { op }, () => { toast(t(op === "continue" ? "ideMore.gitContinued" : "ideMore.gitAborted")); onChanged(); });
    })();
  };
  const settle = (file: GitFile, side?: "mine" | "theirs") => {
    if (unsaved > 0) return toast(t("ideMore.gitSaveFirst"));
    void run("resolve", side ? { op: "take", ref: side, paths: [file.path] } : { op: "resolve", paths: [file.path] }, () => {
      toast(t("ideMore.gitResolved", { path: file.path }));
      if (side) onChanged([file.path]);
    });
  };
  const stash = async () => {
    if (unsaved > 0) return toast(t("ideMore.gitSaveFirst"));
    const stamp = new Date();
    const note = await askText(t("ideMore.stashPrompt"), `${status?.branch || "WIP"} ${String(stamp.getHours()).padStart(2, "0")}:${String(stamp.getMinutes()).padStart(2, "0")}`);
    if (!note) return;
    void run("stash", { op: "stash-save", message: note.trim() }, () => {
      toast(t("ideMore.stashSaved"));
      setStashTick((value) => value + 1);
      setStashOpen(true);
      onChanged();
    });
  };
  const stashAct = async (op: "stash-apply" | "stash-pop" | "stash-drop", ref: string) => {
    if (op !== "stash-drop" && unsaved > 0) return toast(t("ideMore.gitSaveFirst"));
    if (op === "stash-drop" && !(await confirm(t("ideMore.stashDropConfirm", { ref })))) return;
    void run("stash", { op, ref }, () => {
      toast(t(op === "stash-drop" ? "ideMore.stashDropped" : "ideMore.stashApplied"));
      setStashTick((value) => value + 1);
      if (op !== "stash-drop") onChanged();
    });
  };

  const note = (text: string) =><p className="px-3 text-xs text-muted-foreground">{text}</p>;
  if (!status) return <p className="flex items-center gap-2 px-3 text-xs text-muted-foreground"><Loader2 className="h-3.5 w-3.5 animate-spin" />{t("ide.loading")}</p>;
  if (!status.git && status.windowsGit) {
    return (
      <div className="grid gap-2 px-3 text-xs" data-testid="ide-git-nowindowsgit">
        <p className="text-muted-foreground">{t("ideMore.gitNoWindowsGit")}</p>
        <Button type="button" size="sm" variant="outline" className="h-7 justify-self-start" loading={loading} onClick={onRefresh} data-testid="ide-git-recheck"><RefreshCw className="h-3.5 w-3.5" />{t("ideMore.gitRecheck")}</Button>
      </div>
    );
  }
  if (!status.git) return note(t("ide.gitNoGit"));
  if (!status.repo) {
    return (
      <div className="grid gap-2 px-3 text-xs" data-testid="ide-git-norepo">
        <p className="text-muted-foreground">{t("ide.gitNoRepo")}</p>
        <Button type="button" size="sm" className="h-7 justify-self-start" loading={busy === "init"} onClick={init} data-testid="ide-git-init"><GitBranch className="h-3.5 w-3.5" />{t("ide.gitInit")}</Button>
        <p className="text-micro text-muted-foreground">{t("ide.gitInitHint")}</p>
      </div>
    );
  }

  const branchOptions = branches ? [...branches.local, ...branches.remote.filter((name) => !branches.local.includes(name.replace(/^[^/]+\//, "")))] : [];
  const current = status.branch || "";
  const conflicted = status.files.filter((file) => file.status === "conflict").length;
  return (
    <div className="flex min-h-0 flex-1 flex-col text-xs" data-testid="ide-git">
      <div className="grid shrink-0 gap-1.5 px-2 pb-2">
        <div className="flex items-center gap-1">
          <GitBranch className="h-3.5 w-3.5 shrink-0 text-muted-foreground" />
          <Select value={current} onChange={(event) => event.target.value && event.target.value !== current && switchTo(event.target.value.replace(/^origin\//, ""), false)} className="h-7 min-w-0 flex-1 text-xs" aria-label={t("ide.gitBranch")} disabled={Boolean(busy)}>
            {!current && <option value="">{t("ide.gitDetached", { head: status.head || "?" })}</option>}
            {current && !branchOptions.includes(current) && <option value={current}>{current}</option>}
            {branchOptions.map((name) => <option key={name} value={name}>{name}</option>)}
          </Select>
          <PlainButton type="button" className="rounded p-1 text-muted-foreground hover:bg-muted md:min-h-0 md:min-w-0" aria-label={t("ide.gitNewBranch")} title={t("ide.gitNewBranch")} onClick={() => void newBranch()}><Plus className="h-3.5 w-3.5" /></PlainButton>
          <PlainButton type="button" className="rounded p-1 text-muted-foreground hover:bg-muted md:min-h-0 md:min-w-0" aria-label={t("ide.gitRefresh")} title={t("ide.gitRefresh")} onClick={onRefresh}>{loading ? <Loader2 className="h-3.5 w-3.5 animate-spin" /> : <RefreshCw className="h-3.5 w-3.5" />}</PlainButton>
        </div>
        <div className="flex items-center gap-1">
          <Button type="button" size="sm" variant="outline" className="h-7 flex-1" loading={busy === "pull"} disabled={Boolean(busy)} title={status.behind ? t("ide.gitBehind", { n: status.behind }) : undefined} onClick={() => pull()} data-testid="ide-git-pull">
            <ArrowDown className="h-3.5 w-3.5" />{t("ide.gitPull")}{status.behind ? ` ${status.behind}` : ""}
          </Button>
          <Button type="button" size="sm" variant="outline" className="h-7 flex-1" loading={busy === "push"} disabled={Boolean(busy)} title={status.ahead ? t("ide.gitAhead", { n: status.ahead }) : undefined} onClick={() => void run("push", { op: "push" }, () => toast(t("ide.gitPushed")))} data-testid="ide-git-push">
            <ArrowUp className="h-3.5 w-3.5" />{t("ide.gitPush")}{status.ahead ? ` ${status.ahead}` : ""}
          </Button>
        </div>
        {!status.upstream && current && <p className="text-micro text-muted-foreground">{t("ide.gitNoUpstream")}</p>}
        {diverged && (
          <div className="grid gap-1.5 rounded-md border border-warning/40 bg-warning/10 p-2" data-testid="ide-git-diverged">
            <p>{t("ideMore.gitDiverged")}</p>
            <div className="flex flex-wrap gap-1">
              <Button type="button" size="sm" className="h-7" disabled={Boolean(busy)} title={t("ideMore.gitMergeHint")} onClick={() => pull("merge")} data-testid="ide-git-pull-merge"><GitMerge className="h-3.5 w-3.5" />{t("ideMore.gitMerge")}</Button>
              <Button type="button" size="sm" variant="outline" className="h-7" disabled={Boolean(busy)} title={t("ideMore.gitRebaseHint")} onClick={() => pull("rebase")} data-testid="ide-git-pull-rebase">{t("ideMore.gitRebase")}</Button>
              <Button type="button" size="sm" variant="ghost" className="h-7" onClick={() => setDiverged(false)}>{t("common.cancel")}</Button>
            </div>
          </div>
        )}
        {status.operation && (
          <div className="grid gap-1.5 rounded-md border border-destructive/40 bg-destructive/10 p-2" data-testid="ide-git-operation">
            <p className="font-medium">{t(`ideMore.gitOp_${status.operation === "cherry-pick" ? "pick" : status.operation}`)}</p>
            <p className="text-micro text-muted-foreground">{conflicted ? t("ideMore.gitOpConflicts", { n: conflicted }) : t("ideMore.gitOpReady")}</p>
            <div className="flex gap-1">
              <Button type="button" size="sm" className="h-7 flex-1" loading={busy === "continue"} disabled={Boolean(busy) || conflicted > 0} onClick={() => finish("continue")} data-testid="ide-git-continue">{t("ideMore.gitContinue")}</Button>
              <Button type="button" size="sm" variant="outline" className="h-7 flex-1" loading={busy === "abort"} disabled={Boolean(busy)} onClick={() => finish("abort")} data-testid="ide-git-abort">{t("ideMore.gitAbort")}</Button>
            </div>
          </div>
        )}
        <Textarea value={message} onChange={(event) => setMessage(event.target.value)} placeholder={t("ide.gitMessage")} aria-label={t("ide.gitMessage")} rows={3} className="min-h-0 resize-y text-xs" onKeyDown={(event) => { if ((event.ctrlKey || event.metaKey) && event.key === "Enter") { event.preventDefault(); commit(); } }} />
        <Button type="button" size="sm" className="h-7" loading={busy === "commit"} disabled={Boolean(busy) || chosen.length === 0 || Boolean(status.operation)} title={status.operation ? t("ideMore.gitCommitInOp") : "Ctrl+Enter"} onClick={commit} data-testid="ide-git-commit">
          {status.files.length === 0 ? t("ide.gitCommit") : partial ? t("ide.gitCommitSome", { n: chosen.length }) : t("ide.gitCommitAll", { n: status.files.length })}
        </Button>
        {status.identity === false && <p className="text-micro text-warning">{t("ide.gitNoIdentity")}</p>}
        {unsaved > 0 && <p className="text-micro text-warning">{t("ide.gitUnsaved", { n: unsaved })}</p>}
      </div>
      <div className="flex shrink-0 items-center gap-1.5 px-3 pb-1">
        {status.files.length > 0 && <Checkbox checked={chosen.length === status.files.length} aria-label={t("ide.gitChooseAll")} title={t("ide.gitChooseAll")} onChange={(event) => setExcluded(event.target.checked ? new Set() : new Set(status.files.map((file) => file.path)))} />}
        <p className="text-micro font-medium uppercase tracking-wide text-muted-foreground">{t("ide.gitChanges")} · {status.files.length}</p>
      </div>
      <ul className="min-h-0 flex-1 overflow-y-auto px-1 pb-3">
        {status.files.length === 0 && <li className="px-2 text-muted-foreground">{t("ide.gitNoChanges")}</li>}
        {status.files.map((file) => {
          const name = file.path.split("/").pop() || file.path;
          const dir = file.path.slice(0, file.path.length - name.length).replace(/\/$/, "");
          return (
            <li key={file.path} className="group flex items-center rounded pl-2 hover:bg-muted">
              <Checkbox checked={!excluded.has(file.path)} aria-label={t("ide.gitChoose", { path: file.path })} onChange={(event) => setExcluded((set) => { const next = new Set(set); if (event.target.checked) next.delete(file.path); else next.add(file.path); return next; })} />
              <PlainButton type="button" className="flex min-w-0 flex-1 items-center gap-1.5 px-1.5 py-0.5 text-left md:min-h-0" title={`${file.path} · ${t(STATUS_KEY[file.status])}`} onClick={() => (file.status === "deleted" || file.status === "untracked" || file.status === "conflict" || file.index === "A" ? onOpen(file.path) : onDiff(file.path))}>
                <span className={cn("w-3 shrink-0 text-center font-mono font-semibold", GIT_TONE[file.status])}>{GIT_LETTER[file.status]}</span>
                <span className={cn("min-w-0 truncate font-mono", file.status === "deleted" && "line-through")}>{name}</span>
                {dir && <span className="min-w-0 truncate text-micro text-muted-foreground">{dir}</span>}
              </PlainButton>
              {file.status === "conflict" && (
                <span className="flex shrink-0 items-center gap-0.5 pr-1" data-testid="ide-git-conflict-actions">
                  <PlainButton type="button" className="rounded px-1 text-micro text-primary hover:bg-background md:min-h-0 md:min-w-0" title={t("ideMore.gitTakeMineHint")} disabled={Boolean(busy)} onClick={() => settle(file, "mine")}>{t("ideMore.gitTakeMine")}</PlainButton>
                  <PlainButton type="button" className="rounded px-1 text-micro text-primary hover:bg-background md:min-h-0 md:min-w-0" title={t("ideMore.gitTakeTheirsHint")} disabled={Boolean(busy)} onClick={() => settle(file, "theirs")}>{t("ideMore.gitTakeTheirs")}</PlainButton>
                  <PlainButton type="button" className="rounded p-1 text-muted-foreground hover:bg-background md:min-h-0 md:min-w-0" aria-label={t("ideMore.gitMarkResolved")} title={t("ideMore.gitMarkResolvedHint")} disabled={Boolean(busy)} onClick={() => settle(file)} data-testid="ide-git-resolve"><Check className="h-3.5 w-3.5" /></PlainButton>
                </span>
              )}
              <span className="flex shrink-0 opacity-0 focus-within:opacity-100 group-hover:opacity-100 max-md:opacity-100">
                {file.status !== "deleted" && <PlainButton type="button" className="rounded p-1 text-muted-foreground hover:bg-background md:min-h-0 md:min-w-0" aria-label={t("ide.gitOpen")} title={t("ide.gitOpen")} onClick={() => onOpen(file.path)}><FileText className="h-3.5 w-3.5" /></PlainButton>}
                {gitCanDiscard(file) && <PlainButton type="button" className="rounded p-1 text-muted-foreground hover:bg-background md:min-h-0 md:min-w-0" aria-label={t("ide.gitDiscard")} title={t("ide.gitDiscard")} disabled={Boolean(busy)} onClick={() => void discard(file)}><Undo2 className="h-3.5 w-3.5" /></PlainButton>}
              </span>
            </li>
          );
        })}
        {status.truncated && <li className="px-2 text-muted-foreground">{t("ide.gitTruncated")}</li>}
      </ul>
      <div className={cn("flex min-h-0 flex-col border-t", stashOpen && "max-h-[40%]")}>
        <div className="flex shrink-0 items-center hover:bg-muted">
          <PlainButton type="button" className="flex flex-1 items-center gap-1 px-2 py-1 text-left text-micro font-medium uppercase tracking-wide text-muted-foreground md:min-h-0" aria-expanded={stashOpen} onClick={() => setStashOpen((value) => !value)} data-testid="ide-git-stash-toggle">
            {stashOpen ? <ChevronDown className="h-3 w-3" /> : <ChevronRight className="h-3 w-3" />}<Archive className="h-3 w-3" />{t("ideMore.stashTitle")}{status.stashes ? ` · ${status.stashes}` : ""}
          </PlainButton>
          <PlainButton type="button" className="mr-1 rounded p-1 text-muted-foreground hover:bg-background md:min-h-0 md:min-w-0" aria-label={t("ideMore.stashSave")} title={t("ideMore.stashSaveHint")} disabled={Boolean(busy) || status.files.length === 0} onClick={() => void stash()} data-testid="ide-git-stash-save"><Plus className="h-3.5 w-3.5" /></PlainButton>
        </div>
        {stashOpen && <GitStashes workspaceId={workspaceId} tick={`${stashTick}/${status.stashes ?? 0}`} busy={Boolean(busy)} onAct={(op, ref) => void stashAct(op, ref)} />}
      </div>
      <div className={cn("flex min-h-0 flex-col border-t", historyOpen && "flex-1")}>
        <PlainButton type="button" className="flex shrink-0 items-center gap-1 px-2 py-1 text-left text-micro font-medium uppercase tracking-wide text-muted-foreground hover:bg-muted md:min-h-0" aria-expanded={historyOpen} onClick={() => setHistoryOpen((value) => !value)} data-testid="ide-git-history-toggle">
          {historyOpen ? <ChevronDown className="h-3 w-3" /> : <ChevronRight className="h-3 w-3" />}<History className="h-3 w-3" />{t("ide.gitHistory")}
        </PlainButton>
        {historyOpen && <GitHistory workspaceId={workspaceId} head={status.head || ""} onOpen={onOpen} />}
      </div>
      {confirmDialog}
      {promptDialog}
    </div>
  );
}

/** Stashed sets of changes; each can be applied (kept in the list), popped
 * (applied and removed) or dropped. */
function GitStashes({ workspaceId, tick, busy, onAct }: { workspaceId: string; tick: string; busy: boolean; onAct: (op: "stash-apply" | "stash-pop" | "stash-drop", ref: string) => void }) {
  const { t } = useI18n();
  const [stashes, setStashes] = useState<GitStash[] | null>(null);
  const [failed, setFailed] = useState("");
  useEffect(() => {
    let cancelled = false;
    setFailed("");
    gitCall<{ stashes?: GitStash[] }>(workspaceId, { op: "stash-list" })
      .then((result) => { if (!cancelled) setStashes(Array.isArray(result.stashes) ? result.stashes : []); })
      .catch((error) => { if (!cancelled) setFailed(errorMessage(error, t)); });
    return () => { cancelled = true; };
  }, [workspaceId, tick, t]);
  if (failed) return <p className="px-3 pb-2 text-destructive">{failed}</p>;
  if (!stashes) return <p className="flex items-center gap-2 px-3 pb-2 text-muted-foreground"><Loader2 className="h-3.5 w-3.5 animate-spin" />{t("ide.loading")}</p>;
  if (stashes.length === 0) return <p className="px-3 pb-2 text-muted-foreground">{t("ideMore.stashNone")}</p>;
  const icon = "rounded p-1 text-muted-foreground hover:bg-background md:min-h-0 md:min-w-0";
  return (
    <ul className="min-h-0 overflow-y-auto px-1 pb-2" data-testid="ide-git-stashes">
      {stashes.map((item) => (
        <li key={item.ref} className="group flex items-center gap-1 rounded pl-2 hover:bg-muted">
          <span className="min-w-0 flex-1 py-0.5" title={`${item.ref} · ${item.message}`}>
            <span className="block truncate">{item.message.replace(/^On [^:]+: /, "")}</span>
            <span className="block truncate text-micro text-muted-foreground"><span className="font-mono">{item.ref}</span> · {item.when}</span>
          </span>
          <span className="flex shrink-0 opacity-0 focus-within:opacity-100 group-hover:opacity-100 max-md:opacity-100">
            <PlainButton type="button" className={icon} aria-label={t("ideMore.stashPop")} title={t("ideMore.stashPopHint")} disabled={busy} onClick={() => onAct("stash-pop", item.ref)} data-testid="ide-git-stash-pop"><ArchiveRestore className="h-3.5 w-3.5" /></PlainButton>
            <PlainButton type="button" className={icon} aria-label={t("ideMore.stashApply")} title={t("ideMore.stashApplyHint")} disabled={busy} onClick={() => onAct("stash-apply", item.ref)}><Copy className="h-3.5 w-3.5" /></PlainButton>
            <PlainButton type="button" className={icon} aria-label={t("ideMore.stashDrop")} title={t("ideMore.stashDrop")} disabled={busy} onClick={() => onAct("stash-drop", item.ref)}><Trash2 className="h-3.5 w-3.5" /></PlainButton>
          </span>
        </li>
      ))}
    </ul>
  );
}

type GitCommit = { hash: string; author: string; when: string; date: string; subject: string };
type GitShown = { message: string; files: Array<{ status: string; path: string }> };

/** The branch's recent commits; one opens to show its message and files. */
function GitHistory({ workspaceId, head, onOpen }: { workspaceId: string; head: string; onOpen: (path: string) => void }) {
  const { t } = useI18n();
  const [commits, setCommits] = useState<GitCommit[] | null>(null);
  const [failed, setFailed] = useState("");
  const [open, setOpen] = useState("");
  const [shown, setShown] = useState<Record<string, GitShown>>({});
  useEffect(() => {
    let cancelled = false;
    setFailed("");
    gitCall<{ commits?: GitCommit[] }>(workspaceId, { op: "log" })
      .then((result) => { if (!cancelled) setCommits(Array.isArray(result.commits) ? result.commits : []); })
      .catch((error) => { if (!cancelled) setFailed(errorMessage(error, t)); });
    return () => { cancelled = true; };
  }, [workspaceId, head, t]);
  const toggle = (hash: string) => {
    setOpen((value) => (value === hash ? "" : hash));
    if (shown[hash]) return;
    gitCall<GitShown>(workspaceId, { op: "show", branch: hash })
      .then((result) => setShown((map) => ({ ...map, [hash]: { message: result.message || "", files: Array.isArray(result.files) ? result.files : [] } })))
      .catch((error) => setShown((map) => ({ ...map, [hash]: { message: errorMessage(error, t), files: [] } })));
  };
  if (failed) return <p className="px-3 pb-2 text-destructive">{failed}</p>;
  if (!commits) return <p className="flex items-center gap-2 px-3 pb-2 text-muted-foreground"><Loader2 className="h-3.5 w-3.5 animate-spin" />{t("ide.loading")}</p>;
  if (commits.length === 0) return <p className="px-3 pb-2 text-muted-foreground">{t("ide.gitHistoryNone")}</p>;
  return (
    <ul className="min-h-0 flex-1 overflow-y-auto px-1 pb-3" data-testid="ide-git-history">
      {commits.map((commit) => (
        <li key={commit.hash}>
          <PlainButton type="button" className="flex w-full items-start gap-1.5 rounded px-2 py-1 text-left hover:bg-muted md:min-h-0" title={`${commit.hash} · ${commit.author} · ${commit.date}`} aria-expanded={open === commit.hash} onClick={() => toggle(commit.hash)}>
            <GitCommitHorizontal className="mt-0.5 h-3.5 w-3.5 shrink-0 text-muted-foreground" />
            <span className="min-w-0 flex-1">
              <span className="block truncate">{commit.subject}</span>
              <span className="block truncate text-micro text-muted-foreground"><span className="font-mono">{commit.hash}</span> · {commit.author} · {commit.when}</span>
            </span>
          </PlainButton>
          {open === commit.hash && (
            <div className="mb-1 ml-7 mr-2 rounded border bg-muted/40 px-2 py-1">
              {!shown[commit.hash] ? <Loader2 className="h-3.5 w-3.5 animate-spin text-muted-foreground" /> : (
                <>
                  <p className="whitespace-pre-wrap break-words text-micro">{shown[commit.hash].message}</p>
                  <ul className="mt-1">
                    {shown[commit.hash].files.map((file) => (
                      <li key={file.path}>
                        <PlainButton type="button" className="flex w-full items-center gap-1.5 rounded px-1 text-left hover:bg-background disabled:cursor-default md:min-h-0" disabled={file.status === "D"} onClick={() => onOpen(file.path)} title={file.path}>
                          <span className="w-3 shrink-0 text-center font-mono font-semibold text-muted-foreground">{file.status}</span>
                          <span className={cn("min-w-0 truncate font-mono", file.status === "D" && "line-through")}>{file.path}</span>
                        </PlainButton>
                      </li>
                    ))}
                  </ul>
                </>
              )}
            </div>
          )}
        </li>
      ))}
    </ul>
  );
}

/** A file in the last commit against how it is now. */
export function GitDiff({ workspaceId, path, current, onClose }: { workspaceId: string; path: string; current: (path: string) => Promise<string>; onClose: () => void }) {
  const { t } = useI18n();
  const [state, setState] = useState<{ before: string; after: string; binary?: boolean } | null>(null);
  const [failed, setFailed] = useState("");
  const [narrow, setNarrow] = useState(false);
  useEffect(() => {
    if (!path) return;
    let cancelled = false;
    setState(null);
    setFailed("");
    setNarrow(window.matchMedia?.("(max-width: 767px)").matches ?? false);
    Promise.all([gitCall<{ content?: string; binary?: boolean }>(workspaceId, { op: "head", path }), current(path).catch(() => "")])
      .then(([head, now]) => { if (!cancelled) setState({ before: head.content || "", after: now, binary: head.binary }); })
      .catch((error) => { if (!cancelled) setFailed(errorMessage(error, t)); });
    return () => { cancelled = true; };
  }, [workspaceId, path, current, t]);
  return (
    <Dialog open={Boolean(path)} onOpenChange={(open) => { if (!open) onClose(); }}>
      <DialogContent className="flex h-[min(48rem,calc(var(--panel-viewport-height,100dvh)-2rem))] max-w-6xl flex-col gap-2">
        <DialogHeader><DialogTitle className="text-sm">{t("ide.gitDiffTitle", { path })}</DialogTitle></DialogHeader>
        <p className="flex gap-4 text-micro text-muted-foreground"><span>← {t("ide.gitDiffHead")}</span><span>{t("ide.diffNow")} →</span></p>
        <div className="min-h-0 flex-1 overflow-hidden rounded-md border">
          {failed ? <p className="p-4 text-sm text-destructive">{failed}</p>
            : !state ? <p className="flex items-center gap-2 p-4 text-sm text-muted-foreground"><Loader2 className="h-4 w-4 animate-spin" />{t("ide.loading")}</p>
              : state.binary ? <p className="p-4 text-sm text-muted-foreground">{t("ide.gitDiffBinary")}</p>
                : <DiffView path={path} before={state.before} after={state.after} unified={narrow} />}
        </div>
      </DialogContent>
    </Dialog>
  );
}

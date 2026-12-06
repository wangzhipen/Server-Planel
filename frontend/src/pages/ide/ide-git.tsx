// Source control: the branch (switch or make one), pull and push, a commit
// of everything saved, and the changed files; a tap compares a file with the
// last commit, and a change can be discarded.
import { useCallback, useEffect, useState } from "react";
import { ArrowDown, ArrowUp, FileText, GitBranch, Loader2, Plus, RefreshCw, Undo2 } from "lucide-react";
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
import { GIT_LETTER, GIT_TONE, gitCanDiscard, validBranch, type GitBranches, type GitFile, type GitStatus } from "@/lib/ide-git";
import { ideBase } from "@/lib/ide";
import { cn } from "@/lib/utils";
import { usePromptText } from "@/pages/ide/ide-prompt";

export type GitRequest = { op: string; path?: string; paths?: string[]; message?: string; branch?: string };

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

  const loadBranches = useCallback(() => {
    gitCall<GitBranches>(workspaceId, { op: "branches" }).then(setBranches).catch(() => setBranches(null));
  }, [workspaceId]);
  useEffect(() => {
    if (status?.repo) loadBranches();
  }, [status?.repo, status?.branch, loadBranches]);

  async function run(op: string, request: GitRequest, done: (result: Record<string, unknown>) => void) {
    setBusy(op);
    try {
      done(await gitCall(workspaceId, request));
    } catch (error) {
      toast(t("ide.gitFailed"), errorMessage(error, t));
    } finally {
      setBusy("");
      onRefresh();
    }
  }

  const commit = () => {
    if (!message.trim()) return toast(t("ide.gitNeedMessage"));
    void run("commit", { op: "commit", message }, (result) => {
      setMessage("");
      toast(t("ide.gitCommitted", { commit: String(result.commit || "") }));
    });
  };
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

  const note = (text: string) => <p className="px-3 text-xs text-muted-foreground">{text}</p>;
  if (!status) return <p className="flex items-center gap-2 px-3 text-xs text-muted-foreground"><Loader2 className="h-3.5 w-3.5 animate-spin" />{t("ide.loading")}</p>;
  if (!status.git) return note(t("ide.gitNoGit"));
  if (!status.repo) return note(t("ide.gitNoRepo"));

  const branchOptions = branches ? [...branches.local, ...branches.remote.filter((name) => !branches.local.includes(name.replace(/^[^/]+\//, "")))] : [];
  const current = status.branch || "";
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
          <Button type="button" size="sm" variant="outline" className="h-7 flex-1" loading={busy === "pull"} disabled={Boolean(busy)} title={status.behind ? t("ide.gitBehind", { n: status.behind }) : undefined} onClick={() => void run("pull", { op: "pull" }, () => { toast(t("ide.gitPulled")); onChanged(); })} data-testid="ide-git-pull">
            <ArrowDown className="h-3.5 w-3.5" />{t("ide.gitPull")}{status.behind ? ` ${status.behind}` : ""}
          </Button>
          <Button type="button" size="sm" variant="outline" className="h-7 flex-1" loading={busy === "push"} disabled={Boolean(busy)} title={status.ahead ? t("ide.gitAhead", { n: status.ahead }) : undefined} onClick={() => void run("push", { op: "push" }, () => toast(t("ide.gitPushed")))} data-testid="ide-git-push">
            <ArrowUp className="h-3.5 w-3.5" />{t("ide.gitPush")}{status.ahead ? ` ${status.ahead}` : ""}
          </Button>
        </div>
        {!status.upstream && current && <p className="text-micro text-muted-foreground">{t("ide.gitNoUpstream")}</p>}
        <Textarea value={message} onChange={(event) => setMessage(event.target.value)} placeholder={t("ide.gitMessage")} aria-label={t("ide.gitMessage")} rows={3} className="min-h-0 resize-y text-xs" onKeyDown={(event) => { if ((event.ctrlKey || event.metaKey) && event.key === "Enter") { event.preventDefault(); commit(); } }} />
        <Button type="button" size="sm" className="h-7" loading={busy === "commit"} disabled={Boolean(busy) || status.files.length === 0} title="Ctrl+Enter" onClick={commit} data-testid="ide-git-commit">
          {status.files.length ? t("ide.gitCommitAll", { n: status.files.length }) : t("ide.gitCommit")}
        </Button>
        {status.identity === false && <p className="text-micro text-warning">{t("ide.gitNoIdentity")}</p>}
        {unsaved > 0 && <p className="text-micro text-warning">{t("ide.gitUnsaved", { n: unsaved })}</p>}
      </div>
      <p className="shrink-0 px-3 pb-1 text-micro font-medium uppercase tracking-wide text-muted-foreground">{t("ide.gitChanges")} · {status.files.length}</p>
      <ul className="min-h-0 flex-1 overflow-y-auto px-1 pb-3">
        {status.files.length === 0 && <li className="px-2 text-muted-foreground">{t("ide.gitNoChanges")}</li>}
        {status.files.map((file) => {
          const name = file.path.split("/").pop() || file.path;
          const dir = file.path.slice(0, file.path.length - name.length).replace(/\/$/, "");
          return (
            <li key={file.path} className="group flex items-center rounded hover:bg-muted">
              <PlainButton type="button" className="flex min-w-0 flex-1 items-center gap-1.5 px-2 py-0.5 text-left md:min-h-0" title={`${file.path} · ${t(STATUS_KEY[file.status])}`} onClick={() => (file.status === "deleted" || file.status === "untracked" || file.index === "A" ? onOpen(file.path) : onDiff(file.path))}>
                <span className={cn("w-3 shrink-0 text-center font-mono font-semibold", GIT_TONE[file.status])}>{GIT_LETTER[file.status]}</span>
                <span className={cn("min-w-0 truncate font-mono", file.status === "deleted" && "line-through")}>{name}</span>
                {dir && <span className="min-w-0 truncate text-micro text-muted-foreground">{dir}</span>}
              </PlainButton>
              <span className="flex shrink-0 opacity-0 focus-within:opacity-100 group-hover:opacity-100 max-md:opacity-100">
                {file.status !== "deleted" && <PlainButton type="button" className="rounded p-1 text-muted-foreground hover:bg-background md:min-h-0 md:min-w-0" aria-label={t("ide.gitOpen")} title={t("ide.gitOpen")} onClick={() => onOpen(file.path)}><FileText className="h-3.5 w-3.5" /></PlainButton>}
                {gitCanDiscard(file) && <PlainButton type="button" className="rounded p-1 text-muted-foreground hover:bg-background md:min-h-0 md:min-w-0" aria-label={t("ide.gitDiscard")} title={t("ide.gitDiscard")} disabled={Boolean(busy)} onClick={() => void discard(file)}><Undo2 className="h-3.5 w-3.5" /></PlainButton>}
              </span>
            </li>
          );
        })}
        {status.truncated && <li className="px-2 text-muted-foreground">{t("ide.gitTruncated")}</li>}
      </ul>
      {confirmDialog}
      {promptDialog}
    </div>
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

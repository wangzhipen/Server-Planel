// The conversation's worktrees in the work panel (DA10): each task's own
// branch and folder, with how much it changed, a way to look inside, and
// merge or discard. Merging stops on a conflict and changes nothing.
import "@/i18n/pages/ai-git";
import { lazy, Suspense, useState } from "react";
import { Code2, GitBranch, GitMerge, Trash2 } from "lucide-react";
import { v8Api } from "@/api/v8";
import { Button } from "@/components/ui/button";
import { useToast } from "@/components/ui/toast";
import { useConfirm } from "@/components/confirm-dialog";
import { errorMessage } from "@/errors";
import { useI18n } from "@/i18n";
import { panelWorktrees, type PanelFile, type PanelWorkspace } from "@/lib/ai-side-panel";

const WorkspaceWindow = lazy(() => import("@/components/ai-workspace/workspace-window"));

type MergeResult = { merged?: boolean; conflicts?: string[]; commit?: string; commits?: number };

function folderName(root: string): string {
  return root.split(/[\\/]/).filter(Boolean).pop() || root;
}

export function PanelWorktrees({ workspaces, files, onAsk, onChanged, busy, sample }: { workspaces: PanelWorkspace[]; files: PanelFile[]; onAsk: (text: string) => void; onChanged: () => void; busy: boolean; sample?: boolean }) {
  const { t } = useI18n();
  const { toast } = useToast();
  const [confirm, confirmDialog] = useConfirm();
  const [working, setWorking] = useState("");
  const [opened, setOpened] = useState<string | null>(null);
  const trees = panelWorktrees(workspaces);
  if (!trees.length) return null;
  const openedTree = trees.find((tree) => tree.id === opened);

  async function merge(tree: (typeof trees)[number]) {
    const name = tree.parent ? folderName(tree.parent.root) : "";
    if (!(await confirm(t("aiGit.mergeBody", { branch: tree.branch || "", name }), { title: t("aiGit.mergeTitle"), confirmLabel: t("aiGit.mergeConfirm") }))) return;
    if (sample) return;
    setWorking(tree.id);
    try {
      const response = await v8Api.call<{ result?: MergeResult }>("POST", `/api/v8/ai/workspaces/${encodeURIComponent(tree.id)}/worktree/merge`, {});
      const result = response?.result || {};
      if (result.conflicts?.length) toast(t("aiGit.mergeConflict"), t("aiGit.mergeConflictFiles", { files: result.conflicts.join(", ") }));
      else if (result.merged) toast(t("aiGit.merged", { branch: tree.branch || "" }), result.commit ? t("aiGit.mergedCommits", { n: result.commits || 0, commit: result.commit.slice(0, 8) }) : undefined);
      else toast(t("aiGit.mergeNothing"));
    } catch (error) {
      toast(t("aiGit.mergeFailed"), errorMessage(error, t));
    } finally {
      setWorking("");
      onChanged();
    }
  }

  async function discard(tree: (typeof trees)[number]) {
    if (!(await confirm(t("aiGit.discardBody", { branch: tree.branch || "" }), { title: t("aiGit.discardTitle"), confirmLabel: t("aiGit.discardConfirm"), destructive: true }))) return;
    if (sample) return;
    setWorking(tree.id);
    try {
      await v8Api.call("POST", `/api/v8/ai/workspaces/${encodeURIComponent(tree.id)}/worktree/discard`, {});
      toast(t("aiGit.discarded", { branch: tree.branch || "" }));
    } catch (error) {
      toast(t("aiGit.discardFailed"), errorMessage(error, t));
    } finally {
      setWorking("");
      onChanged();
    }
  }

  return (
    <div className="space-y-1.5" data-testid="side-panel-worktrees">
      {confirmDialog}
      <p className="text-micro leading-4 text-muted-foreground">{t("aiGit.worktreesHint")}</p>
      <ul className="space-y-1.5">
        {trees.map((tree) => {
          const changed = files.filter((file) => file.workspaceId === tree.id).length;
          return (
            <li key={tree.id} className="rounded-md border border-border/60 px-2 py-1.5 text-xs">
              <p className="flex min-w-0 items-center gap-1.5">
                <GitBranch className="h-3.5 w-3.5 shrink-0 text-primary" />
                <span className="min-w-0 truncate font-mono font-medium" title={tree.root}>{tree.branch || folderName(tree.root)}</span>
              </p>
              <p className="mt-0.5 truncate text-micro text-muted-foreground">
                {tree.parent && <span>{t("aiGit.worktreeFrom", { name: folderName(tree.parent.root) })} · </span>}
                {changed > 0 ? t("aiGit.worktreeFiles", { n: changed }) : t("aiGit.worktreeClean")}
              </p>
              <div className="mt-1.5 flex flex-wrap gap-1.5">
                <Button size="sm" variant="outline" className="h-7" onClick={() => setOpened(tree.id)}><Code2 className="h-3.5 w-3.5" />{t("aiGit.worktreeOpen")}</Button>
                <Button size="sm" variant="outline" className="h-7" loading={working === tree.id} disabled={Boolean(working) || busy} onClick={() => void merge(tree)}><GitMerge className="h-3.5 w-3.5" />{t("aiGit.worktreeMerge")}</Button>
                <Button size="sm" variant="ghost" className="h-7 text-destructive" disabled={Boolean(working) || busy} onClick={() => void discard(tree)}><Trash2 className="h-3.5 w-3.5" />{t("aiGit.worktreeDiscard")}</Button>
              </div>
            </li>
          );
        })}
      </ul>
      {openedTree && (
        <Suspense fallback={null}>
          <WorkspaceWindow workspace={openedTree} open onOpenChange={(next) => { if (!next) { setOpened(null); onChanged(); } }} initialView="code" changes={files.filter((file) => file.workspaceId === openedTree.id)} onAskAI={onAsk} />
        </Suspense>
      )}
    </div>
  );
}

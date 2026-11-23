// The person's GitHub and Gitee tokens (DA10): git_pr, pr_review and
// pr_comment use them. Checked with the platform before they are kept;
// stored encrypted and never shown again, only the account and last four
// characters.
import "@/i18n/pages/ai-git";
import { useState } from "react";
import { GitPullRequest, KeyRound, Trash2 } from "lucide-react";
import { v8Api } from "@/api/v8";
import { Button } from "@/components/ui/button";
import { Input } from "@/components/ui/input";
import { QueryState } from "@/components/ui/states";
import { useToast } from "@/components/ui/toast";
import { useConfirm } from "@/components/confirm-dialog";
import { errorMessage } from "@/errors";
import { useV8Query } from "@/hooks/use-v8-query";
import { useI18n } from "@/i18n";

export type GitToken = { platform: string; login: string; hint: string; createdAt: string };

const PLATFORMS = [
  { id: "github", name: "GitHub", help: "aiGit.gitGitHubHelp" },
  { id: "gitee", name: "Gitee", help: "aiGit.gitGiteeHelp" },
] as const;

export function parseGitTokens(raw: unknown): GitToken[] {
  const data = raw && typeof raw === "object" ? (raw as Record<string, unknown>) : {};
  return (Array.isArray(data.tokens) ? data.tokens : [])
    .filter((item): item is Record<string, unknown> => Boolean(item) && typeof item === "object" && typeof (item as Record<string, unknown>).platform === "string")
    .map((item) => ({ platform: String(item.platform), login: String(item.login || ""), hint: String(item.hint || ""), createdAt: String(item.createdAt || "") }));
}

export function GitTokens({ sample }: { sample?: GitToken[] }) {
  const { t } = useI18n();
  const { toast } = useToast();
  const [confirm, confirmDialog] = useConfirm();
  const query = useV8Query("ai-git-tokens", (signal) => (sample ? Promise.resolve({ tokens: sample }) : v8Api.call<unknown>("GET", "/api/v8/ai/git-tokens", undefined, { signal })), [Boolean(sample)], { retry: 0 });
  const tokens = parseGitTokens(query.data);
  const [editing, setEditing] = useState<string | null>(null);
  const [value, setValue] = useState("");
  const [busy, setBusy] = useState("");

  async function save(platform: string, name: string) {
    if (!value.trim()) return;
    setBusy(platform);
    try {
      const response = await v8Api.call<{ token?: GitToken }>("POST", "/api/v8/ai/git-tokens", { platform, token: value.trim() });
      toast(t("aiGit.gitSaved", { platform: name, login: response?.token?.login || "" }));
      setValue("");
      setEditing(null);
      query.reload();
    } catch (error) {
      toast(t("aiGit.gitSaveFailed"), errorMessage(error, t));
    } finally {
      setBusy("");
    }
  }

  async function remove(platform: string, name: string) {
    if (!(await confirm(t("aiGit.gitRemoveBody", { platform: name }), { title: t("aiGit.gitRemoveTitle"), confirmLabel: t("aiGit.gitRemove"), destructive: true }))) return;
    setBusy(platform);
    try {
      await v8Api.call("DELETE", `/api/v8/ai/git-tokens/${encodeURIComponent(platform)}`);
      toast(t("aiGit.gitRemoved", { platform: name }));
      query.reload();
    } catch (error) {
      toast(t("aiGit.gitSaveFailed"), errorMessage(error, t));
    } finally {
      setBusy("");
    }
  }

  return (
    <section className="space-y-2" data-testid="git-tokens">
      {confirmDialog}
      <p className="text-micro leading-4 text-muted-foreground">{t("aiGit.gitHint")}</p>
      <QueryState loading={query.loading && !query.data} empty={false} error={query.error} onRetry={query.reload} compact>
        <ul className="divide-y rounded-lg border border-border/70">
          {PLATFORMS.map((platform) => {
            const saved = tokens.find((item) => item.platform === platform.id);
            const open = editing === platform.id || (!saved && editing === null && !tokens.length && platform.id === "github");
            return (
              <li key={platform.id} className="space-y-2 px-3 py-2.5">
                <div className="flex items-center gap-2">
                  <GitPullRequest className="h-3.5 w-3.5 shrink-0 text-muted-foreground" />
                  <div className="min-w-0 flex-1">
                    <p className="text-sm font-medium">{platform.name}</p>
                    <p className="truncate text-micro text-muted-foreground">{saved ? t("aiGit.gitAccount", { login: saved.login || "—", hint: saved.hint }) : t("aiGit.gitNone")}</p>
                  </div>
                  {saved && <Button size="sm" variant="ghost" disabled={Boolean(busy)} onClick={() => { setValue(""); setEditing(editing === platform.id ? null : platform.id); }}>{t("aiGit.gitReplace")}</Button>}
                  {saved && <Button size="sm" variant="ghost" className="text-destructive" loading={busy === platform.id && !open} disabled={Boolean(busy)} onClick={() => void remove(platform.id, platform.name)}><Trash2 className="h-3.5 w-3.5" />{t("aiGit.gitRemove")}</Button>}
                  {!saved && !open && <Button size="sm" variant="outline" onClick={() => { setValue(""); setEditing(platform.id); }}><KeyRound className="h-3.5 w-3.5" />{t("aiGit.gitToken")}</Button>}
                </div>
                {open && (
                  <form className="space-y-1.5" onSubmit={(event) => { event.preventDefault(); void save(platform.id, platform.name); }}>
                    <div className="flex gap-2">
                      <Input type="password" autoComplete="off" spellCheck={false} aria-label={t("aiGit.gitToken")} placeholder={t("aiGit.gitToken")} value={value} onChange={(event) => setValue(event.target.value)} className="h-8 font-mono text-xs" />
                      <Button type="submit" size="sm" loading={busy === platform.id} disabled={!value.trim() || Boolean(busy)}>{t("aiGit.gitSave")}</Button>
                    </div>
                    <p className="text-micro leading-4 text-muted-foreground">{t(platform.help)}</p>
                  </form>
                )}
              </li>
            );
          })}
        </ul>
      </QueryState>
    </section>
  );
}

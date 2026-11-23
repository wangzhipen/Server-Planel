// The assistant's permission rules and hooks (DA6): the user's own and the
// conversation's workspace, and the workspace settings files with their
// approval. Opened from the AI sidebar and the message box's 「+」.
import { useState } from "react";
import { Check, FileCog, Plus, ShieldCheck, Trash2, Webhook } from "lucide-react";
import { v8Api } from "@/api/v8";
import { useV8Query } from "@/hooks/use-v8-query";
import { useI18n } from "@/i18n";
import "@/i18n/pages/ai-permissions";
import { errorMessage } from "@/errors";
import { useServerText } from "@/components/ai-changes";
import { Badge } from "@/components/ui/badge";
import { Button } from "@/components/ui/button";
import { Dialog, DialogBody, DialogContent, DialogDescription, DialogHeader, DialogTitle } from "@/components/ui/dialog";
import { Input } from "@/components/ui/input";
import { Select } from "@/components/ui/select";
import { PlainButton } from "@/components/ui/plain-button";
import { QueryState } from "@/components/ui/states";
import { useToast } from "@/components/ui/toast";
import { cn } from "@/lib/utils";
import { WorkspaceSandbox } from "@/pages/ai/workspace-sandbox";

export type PermissionRuleRow = { id?: string; tool: string; pattern: string; action: "allow" | "ask" | "deny"; source: "system" | "user" | "workspace" | "file"; workspaceId?: string; inactive?: boolean };
export type HookRow = { id?: string; event: string; tools?: string; command: string; source: string };
type WorkspaceSettings = { files: string[]; rules: PermissionRuleRow[]; hooks: HookRow[]; hash: string; approved: boolean; errors?: string[] };
type Permissions = { rules: PermissionRuleRow[]; hooks: HookRow[]; workspace?: WorkspaceSettings; autoModeDisabled: boolean; hooksAllowed: boolean };

/** tool(pattern) as people write it. */
export function ruleText(rule: Pick<PermissionRuleRow, "tool" | "pattern">) {
  return rule.pattern ? `${rule.tool}(${rule.pattern})` : rule.tool;
}

const HOOK_EVENTS = ["pre_tool", "post_tool", "user_message", "run_end"] as const;
const actionTone = { allow: "success", ask: "warning", deny: "danger" } as const;

export function PermissionsDialog({ open, onOpenChange, workspaceId, sandboxSample }: { open: boolean; onOpenChange: (open: boolean) => void; workspaceId?: string; sandboxSample?: { id: string; backend?: string; sandbox?: string } }) {
  const { t } = useI18n();
  const { toast } = useToast();
  const serverText = useServerText();
  const query = useV8Query(`ai-permissions:${workspaceId || ""}`, () => v8Api.call<Permissions>("GET", `/api/v8/ai/permissions${workspaceId ? `?workspaceId=${encodeURIComponent(workspaceId)}` : ""}`), [workspaceId, open], { enabled: open, retry: 0 });
  const data = query.data;
  const [rule, setRule] = useState("");
  const [action, setAction] = useState<"allow" | "ask" | "deny">("allow");
  const [scope, setScope] = useState<"user" | "workspace">(workspaceId ? "workspace" : "user");
  const [hookEvent, setHookEvent] = useState<(typeof HOOK_EVENTS)[number]>("post_tool");
  const [hookTools, setHookTools] = useState("");
  const [hookCommand, setHookCommand] = useState("");
  const [busy, setBusy] = useState(false);

  async function act(run: () => Promise<{ success?: boolean; message?: string }>, done: string) {
    setBusy(true);
    try {
      const result = await run();
      if (result.success === false) throw new Error(result.message || "");
      toast(done);
      query.reload();
      return true;
    } catch (error) {
      toast(serverText(errorMessage(error, t)));
      return false;
    } finally {
      setBusy(false);
    }
  }
  async function addRule() {
    const text = rule.trim();
    if (!text) return;
    const ok = await act(() => v8Api.call("POST", "/api/v8/ai/permissions/rules", { rule: text, action, ...(scope === "workspace" && workspaceId ? { workspaceId } : {}) }), t("aiPermissions.saved"));
    if (ok) setRule("");
  }
  async function addHook() {
    const command = hookCommand.trim();
    if (!command) return;
    const ok = await act(() => v8Api.call("POST", "/api/v8/ai/permissions/hooks", { event: hookEvent, tools: hookTools.trim(), command }), t("aiPermissions.saved"));
    if (ok) {
      setHookCommand("");
      setHookTools("");
    }
  }
  const approve = (hash: string) => act(() => v8Api.call("POST", `/api/v8/ai/workspaces/${encodeURIComponent(workspaceId || "")}/settings/approve`, { hash }), hash ? t("aiPermissions.workspaceApprovedToast") : t("aiPermissions.workspaceRevokedToast"));

  const own = (data?.rules || []).filter((item) => item.source !== "file");
  const workspace = data?.workspace;
  return (
    <Dialog open={open} onOpenChange={onOpenChange}>
      <DialogContent className="max-w-2xl" data-testid="permissions-dialog">
        <DialogHeader>
          <DialogTitle className="flex items-center gap-2"><ShieldCheck className="h-4 w-4 text-primary" />{t("aiPermissions.dialogTitle")}</DialogTitle>
          <DialogDescription>{t("aiPermissions.dialogHint")}</DialogDescription>
        </DialogHeader>
        <DialogBody className="space-y-5">
          <QueryState loading={query.loading} empty={!data} error={query.error} onRetry={query.reload} compact>
            <section className="space-y-2">
              <h3 className="text-sm font-medium">{t("aiPermissions.rulesTitle")}</h3>
              <form className="flex flex-wrap items-center gap-2" onSubmit={(event) => { event.preventDefault(); void addRule(); }}>
                <Input value={rule} onChange={(event) => setRule(event.target.value)} placeholder={t("aiPermissions.rulePlaceholder")} aria-label={t("aiPermissions.addRule")} className="h-8 min-w-[12rem] flex-1 font-mono text-xs" />
                <Select value={action} onChange={(event) => setAction(event.target.value as typeof action)} aria-label={t("aiPermissions.addRule")} className="h-8 w-auto text-xs">
                  {(["allow", "ask", "deny"] as const).map((item) => <option key={item} value={item}>{t(`aiPermissions.actions.${item}`)}</option>)}
                </Select>
                {workspaceId && (
                  <Select value={scope} onChange={(event) => setScope(event.target.value as typeof scope)} aria-label={t("aiPermissions.scopeLabel")} className="h-8 w-auto text-xs">
                    <option value="workspace">{t("aiPermissions.scopeWorkspace")}</option>
                    <option value="user">{t("aiPermissions.scopeUser")}</option>
                  </Select>
                )}
                <Button type="submit" size="sm" disabled={busy || !rule.trim()}><Plus className="h-3.5 w-3.5" />{t("aiPermissions.addRule")}</Button>
              </form>
              <RuleList rules={own} busy={busy} onDelete={(id) => void act(() => v8Api.call("DELETE", `/api/v8/ai/permissions/rules/${encodeURIComponent(id)}`), t("aiPermissions.deleted"))} />
            </section>

            <section className="space-y-2">
              <h3 className="flex items-center gap-2 text-sm font-medium"><Webhook className="h-4 w-4 text-muted-foreground" />{t("aiPermissions.hooksTitleList")}</h3>
              <p className="text-micro leading-4 text-muted-foreground">{t("aiPermissions.hookHint")}</p>
              {data?.hooksAllowed === false ? <p className="text-xs text-muted-foreground">{t("aiPermissions.hooksNotAllowed")}</p> : (
                <form className="flex flex-wrap items-center gap-2" onSubmit={(event) => { event.preventDefault(); void addHook(); }}>
                  <Select value={hookEvent} onChange={(event) => setHookEvent(event.target.value as typeof hookEvent)} aria-label={t("aiPermissions.addHook")} className="h-8 w-auto text-xs">
                    {HOOK_EVENTS.map((item) => <option key={item} value={item}>{t(`aiPermissions.events.${item}`)}</option>)}
                  </Select>
                  {(hookEvent === "pre_tool" || hookEvent === "post_tool") && <Input value={hookTools} onChange={(event) => setHookTools(event.target.value)} placeholder={t("aiPermissions.hookTools")} aria-label={t("aiPermissions.hookTools")} className="h-8 w-40 font-mono text-xs" />}
                  <Input value={hookCommand} onChange={(event) => setHookCommand(event.target.value)} placeholder={t("aiPermissions.hookCommand")} aria-label={t("aiPermissions.hookCommand")} className="h-8 min-w-[12rem] flex-1 font-mono text-xs" />
                  <Button type="submit" size="sm" disabled={busy || !hookCommand.trim()}><Plus className="h-3.5 w-3.5" />{t("aiPermissions.addHook")}</Button>
                </form>
              )}
              <HookList hooks={data?.hooks || []} busy={busy} onDelete={(id) => void act(() => v8Api.call("DELETE", `/api/v8/ai/permissions/hooks/${encodeURIComponent(id)}`), t("aiPermissions.deleted"))} />
            </section>

            <section className="space-y-2">
              <h3 className="flex items-center gap-2 text-sm font-medium"><FileCog className="h-4 w-4 text-muted-foreground" />{t("aiPermissions.workspaceTitle")}</h3>
              {!workspaceId ? <p className="text-xs text-muted-foreground">{t("aiPermissions.workspaceNoWorkspace")}</p> : !workspace || (workspace.files.length === 0 && !workspace.errors?.length) ? <p className="text-xs text-muted-foreground">{t("aiPermissions.workspaceNone")}</p> : (
                <div className="space-y-2 rounded-lg border border-border/70 p-3">
                  <div className="flex flex-wrap items-center gap-2">
                    {workspace.files.map((file) => <code key={file} className="rounded bg-muted px-1.5 py-0.5 font-mono text-micro">{file}</code>)}
                    {workspace.files.length > 0 && (workspace.approved ? <Badge variant="success"><Check className="h-3 w-3" />{t("aiPermissions.workspaceApproved")}</Badge> : <Badge variant="warning">{t("aiPermissions.workspaceNotApproved")}</Badge>)}
                  </div>
                  {workspace.rules.length > 0 && <RuleList rules={workspace.rules} busy={busy} />}
                  {workspace.hooks.length > 0 && (
                    <div className="space-y-1">
                      <p className="text-micro font-medium uppercase tracking-wide text-muted-foreground/80">{t("aiPermissions.workspaceHooks")}</p>
                      <HookList hooks={workspace.hooks} busy={busy} />
                    </div>
                  )}
                  {workspace.errors && workspace.errors.length > 0 && (
                    <div className="space-y-0.5">
                      <p className="text-micro font-medium uppercase tracking-wide text-muted-foreground/80">{t("aiPermissions.workspaceProblems")}</p>
                      {workspace.errors.map((problem) => <p key={problem} className="break-all font-mono text-micro text-warning">{serverText(problem)}</p>)}
                    </div>
                  )}
                  {workspace.files.length > 0 && workspace.hash && (
                    <div className="flex flex-wrap items-center gap-2 pt-1">
                      {workspace.approved ? (
                        <Button size="sm" variant="outline" disabled={busy} onClick={() => void approve("")}>{t("aiPermissions.workspaceRevoke")}</Button>
                      ) : (
                        <Button size="sm" disabled={busy || data?.hooksAllowed === false} onClick={() => void approve(workspace.hash)} data-testid="approve-workspace-settings"><Check className="h-3.5 w-3.5" />{t("aiPermissions.workspaceApprove")}</Button>
                      )}
                      <span className="text-micro text-muted-foreground">{t("aiPermissions.workspaceChanged")}</span>
                    </div>
                  )}
                </div>
              )}
            </section>
          </QueryState>
          {workspaceId && <WorkspaceSandbox workspaceId={workspaceId} sample={sandboxSample} />}
        </DialogBody>
      </DialogContent>
    </Dialog>
  );
}

function RuleList({ rules, busy, onDelete }: { rules: PermissionRuleRow[]; busy: boolean; onDelete?: (id: string) => void }) {
  const { t } = useI18n();
  if (!rules.length) return <p className="py-2 text-xs text-muted-foreground">{t("aiPermissions.noRules")}</p>;
  return (
    <ul className="divide-y divide-border/60 rounded-lg border border-border/70">
      {rules.map((item, index) => (
        <li key={item.id || `${item.source}-${index}`} className={cn("flex items-center gap-2 px-2.5 py-1.5 text-xs", item.inactive && "opacity-60")} title={item.inactive ? t("aiPermissions.inactive") : undefined}>
          <Badge variant={actionTone[item.action]}>{t(`aiPermissions.actions.${item.action}`)}</Badge>
          <code className="min-w-0 flex-1 truncate font-mono text-micro" title={ruleText(item)}>{ruleText(item)}</code>
          <span className="shrink-0 text-micro text-muted-foreground">{t(`aiPermissions.sources.${item.source}`)}</span>
          {onDelete && item.id && (item.source === "user" || item.source === "workspace") && (
            <PlainButton type="button" disabled={busy} onClick={() => onDelete(item.id as string)} aria-label={t("aiPermissions.delete")} title={t("aiPermissions.delete")} className="rounded p-1 text-muted-foreground hover:bg-muted hover:text-destructive disabled:opacity-50"><Trash2 className="h-3.5 w-3.5" /></PlainButton>
          )}
        </li>
      ))}
    </ul>
  );
}

function HookList({ hooks, busy, onDelete }: { hooks: HookRow[]; busy: boolean; onDelete?: (id: string) => void }) {
  const { t } = useI18n();
  if (!hooks.length) return <p className="py-2 text-xs text-muted-foreground">{t("aiPermissions.noHooks")}</p>;
  return (
    <ul className="divide-y divide-border/60 rounded-lg border border-border/70">
      {hooks.map((item, index) => (
        <li key={item.id || index} className="flex items-center gap-2 px-2.5 py-1.5 text-xs">
          <Badge variant="secondary">{t(`aiPermissions.events.${item.event}`)}</Badge>
          {item.tools && <code className="shrink-0 font-mono text-micro text-muted-foreground">{item.tools}</code>}
          <code className="min-w-0 flex-1 truncate font-mono text-micro" title={item.command}>{item.command}</code>
          {onDelete && item.id && item.source === "user" && (
            <PlainButton type="button" disabled={busy} onClick={() => onDelete(item.id as string)} aria-label={t("aiPermissions.delete")} title={t("aiPermissions.delete")} className="rounded p-1 text-muted-foreground hover:bg-muted hover:text-destructive disabled:opacity-50"><Trash2 className="h-3.5 w-3.5" /></PlainButton>
          )}
        </li>
      ))}
    </ul>
  );
}

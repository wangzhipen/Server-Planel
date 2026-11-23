// Skills, slash commands and MCP servers from files (DA9): what this
// conversation can use, and turning an MCP server on after reading exactly
// what it runs. Opened with /skills, /mcp or from the message box's menu.
import { useState } from "react";
import { BookOpen, FolderOpen, Plug, RefreshCw, SquareSlash, TriangleAlert } from "lucide-react";
import { v8Api } from "@/api/v8";
import { useV8Query } from "@/hooks/use-v8-query";
import { useI18n } from "@/i18n";
import "@/i18n/pages/ai-extensions";
import { errorMessage } from "@/errors";
import { useServerText } from "@/components/ai-changes";
import { Badge } from "@/components/ui/badge";
import { Button } from "@/components/ui/button";
import { Dialog, DialogBody, DialogContent, DialogDescription, DialogHeader, DialogTitle } from "@/components/ui/dialog";
import { Segmented } from "@/components/ui/segmented";
import { QueryState } from "@/components/ui/states";
import { useToast } from "@/components/ui/toast";
import { clientDevice } from "@/lib/ai-workspace-choice";
import { desktopPost, isDesktop } from "@/lib/desktop";
import { parseExtensions, type ExtensionMCP, type Extensions } from "@/lib/ai-slash";
import { GitTokens, type GitToken } from "@/pages/ai/git-tokens";
import "@/i18n/pages/ai-git";

export type ExtensionsTab = "skills" | "commands" | "mcp" | "git";

function extensionsQuery(conversationId: string, workspaceId?: string, refresh?: boolean) {
  const query = new URLSearchParams();
  if (conversationId) query.set("conversationId", conversationId);
  if (workspaceId) query.set("workspaceId", workspaceId);
  const device = clientDevice();
  if (device) query.set("device", device);
  if (refresh) query.set("refresh", "1");
  return query.toString();
}

/** The conversation's skills, commands and MCP servers. */
export function useExtensions(enabled: boolean, conversationId: string, workspaceId?: string, sample?: Extensions) {
  const [refresh, setRefresh] = useState(0);
  const query = useV8Query(
    (signal) => (sample ? Promise.resolve(sample) : v8Api.call<unknown>("GET", `/api/v8/ai/extensions?${extensionsQuery(conversationId, workspaceId, refresh > 0)}`, undefined, { signal }).then(parseExtensions)),
    [enabled, conversationId, workspaceId, refresh],
    { enabled, passSignal: true, retry: 0, dedupKey: `ai-extensions:${conversationId}:${workspaceId || ""}:${refresh}` },
  );
  return { ...query, refresh: () => setRefresh((value) => value + 1) };
}

const SOURCE_TONE = { builtin: "secondary", user: "outline", workspace: "default" } as const;

export function ExtensionsDialog({ open, onOpenChange, tab, onTab, conversationId, workspaceId, onUseCommand, sample, gitSample }: { open: boolean; onOpenChange: (open: boolean) => void; tab: ExtensionsTab; onTab: (tab: ExtensionsTab) => void; conversationId: string; workspaceId?: string; onUseCommand: (name: string) => void; sample?: Extensions; gitSample?: GitToken[] }) {
  const { t } = useI18n();
  const extensions = useExtensions(open, conversationId, workspaceId, sample);
  const data = extensions.data;
  const source = (value: string) => t(value === "builtin" ? "aiExtensions.sourceBuiltin" : value === "user" ? "aiExtensions.sourceUser" : "aiExtensions.sourceWorkspace");
  return (
    <Dialog open={open} onOpenChange={onOpenChange}>
      <DialogContent className="max-w-2xl" data-testid="extensions-dialog">
        <DialogHeader>
          <DialogTitle className="flex items-center gap-2"><Plug className="h-4 w-4 text-primary" />{t("aiExtensions.title")}</DialogTitle>
          <DialogDescription>{t("aiExtensions.description")}</DialogDescription>
        </DialogHeader>
        <DialogBody className="space-y-3">
          <div className="flex flex-wrap items-center gap-2">
            <Segmented label={t("aiExtensions.title")} value={tab} onValueChange={onTab} options={[{ value: "skills", label: t("aiExtensions.tabSkills") }, { value: "commands", label: t("aiExtensions.tabCommands") }, { value: "mcp", label: t("aiExtensions.tabMcp") }, { value: "git", label: t("aiGit.tabGit") }]} />
            <span className="flex-1" />
            {isDesktop() && <Button size="sm" variant="ghost" onClick={() => desktopPost({ t: "aiExtensionsOpen" })}><FolderOpen className="h-3.5 w-3.5" />{t("aiExtensions.openFolder")}</Button>}
            {tab !== "git" && <Button size="sm" variant="outline" onClick={extensions.refresh} disabled={extensions.loading}><RefreshCw className="h-3.5 w-3.5" />{t("aiExtensions.refresh")}</Button>}
          </div>
          {tab === "git" ? <GitTokens sample={gitSample} /> : <QueryState loading={extensions.loading && !data} empty={!data} error={extensions.error} onRetry={extensions.reload} compact>
            {data && tab === "skills" && (
              <section className="space-y-2">
                <p className="text-micro leading-4 text-muted-foreground">{t("aiExtensions.skillsHint")}</p>
                {data.skills.length === 0 ? <p className="text-xs text-muted-foreground">{t("aiExtensions.noSkills")}</p> : (
                  <ul className="divide-y rounded-lg border border-border/70" data-testid="extension-skills">
                    {data.skills.map((skill) => (
                      <li key={skill.source + skill.name} className="flex items-start gap-2 px-3 py-2">
                        <BookOpen className="mt-0.5 h-3.5 w-3.5 shrink-0 text-muted-foreground" />
                        <div className="min-w-0 flex-1">
                          <p className="flex flex-wrap items-center gap-1.5 text-sm font-medium"><span className="font-mono">{skill.name}</span><Badge variant={SOURCE_TONE[skill.source]}>{source(skill.source)}</Badge>{(skill.files || []).length > 0 && <span className="text-micro font-normal text-muted-foreground">{t("aiExtensions.skillFiles", { n: (skill.files || []).length })}</span>}</p>
                          <p className="text-xs text-muted-foreground">{skill.description}</p>
                          {skill.dir && <p className="truncate font-mono text-micro text-muted-foreground/80">{skill.dir}</p>}
                        </div>
                      </li>
                    ))}
                  </ul>
                )}
              </section>
            )}
            {data && tab === "commands" && (
              <section className="space-y-2">
                <p className="text-micro leading-4 text-muted-foreground">{t("aiExtensions.commandsHint")}</p>
                {data.commands.length === 0 ? <p className="text-xs text-muted-foreground">{t("aiExtensions.noCommands")}</p> : (
                  <ul className="divide-y rounded-lg border border-border/70" data-testid="extension-commands">
                    {data.commands.map((command) => (
                      <li key={command.source + command.name} className="flex items-start gap-2 px-3 py-2">
                        <SquareSlash className="mt-0.5 h-3.5 w-3.5 shrink-0 text-muted-foreground" />
                        <div className="min-w-0 flex-1">
                          <p className="flex flex-wrap items-center gap-1.5 text-sm font-medium"><span className="font-mono">/{command.name}</span>{command.argumentHint && <span className="font-mono text-xs font-normal text-muted-foreground">{command.argumentHint}</span>}<Badge variant={SOURCE_TONE[command.source]}>{source(command.source)}</Badge></p>
                          <p className="text-xs text-muted-foreground">{command.description}</p>
                        </div>
                        <Button size="sm" variant="ghost" onClick={() => onUseCommand(command.name)}>{t("aiExtensions.useCommand")}</Button>
                      </li>
                    ))}
                  </ul>
                )}
              </section>
            )}
            {data && tab === "mcp" && <MCPServers servers={data.mcp} conversationId={conversationId} workspaceId={workspaceId} onChanged={extensions.reload} sample={Boolean(sample)} />}
          </QueryState>}
        </DialogBody>
      </DialogContent>
    </Dialog>
  );
}

function MCPServers({ servers, conversationId, workspaceId, onChanged, sample }: { servers: ExtensionMCP[]; conversationId: string; workspaceId?: string; onChanged: () => void; sample: boolean }) {
  const { t } = useI18n();
  const { toast } = useToast();
  const serverText = useServerText();
  const [asking, setAsking] = useState("");
  const [busy, setBusy] = useState(false);
  async function act(server: ExtensionMCP, on: boolean) {
    if (sample) {
      setAsking("");
      return;
    }
    setBusy(true);
    try {
      const body = { key: server.key, fingerprint: server.fingerprint, ...(conversationId ? { conversationId } : {}), ...(workspaceId ? { workspaceId } : {}), ...(clientDevice() ? { device: clientDevice() } : {}) };
      await v8Api.call("POST", `/api/v8/ai/extensions/mcp/${on ? "approve" : "revoke"}`, body);
      toast(t(on ? "aiExtensions.enabled" : "aiExtensions.disabled", { name: server.name }));
      setAsking("");
      onChanged();
    } catch (error) {
      toast(t("aiExtensions.actionFailed"), serverText(errorMessage(error, t)));
    } finally {
      setBusy(false);
    }
  }
  return (
    <section className="space-y-2">
      <p className="text-micro leading-4 text-muted-foreground">{t("aiExtensions.mcpHint")}</p>
      {servers.length === 0 ? <p className="text-xs text-muted-foreground">{t("aiExtensions.noMcp")}</p> : (
        <ul className="space-y-2" data-testid="extension-mcp">
          {servers.map((server) => {
            const where = server.transport === "stdio" ? [server.command, ...(server.args || [])].join(" ") : server.url || "";
            return (
              <li key={server.key} className="space-y-1.5 rounded-lg border border-border/70 px-3 py-2">
                <div className="flex flex-wrap items-center gap-1.5">
                  <Plug className="h-3.5 w-3.5 shrink-0 text-muted-foreground" />
                  <span className="font-mono text-sm font-medium">{server.name}</span>
                  <Badge variant={SOURCE_TONE[server.source]}>{t(server.source === "user" ? "aiExtensions.sourceUser" : "aiExtensions.sourceWorkspace")}</Badge>
                  <span className="text-micro text-muted-foreground">{t(server.runsOn === "client" ? "aiExtensions.runsOnClient" : "aiExtensions.runsOnPanel")}</span>
                  <span className="flex-1" />
                  {server.approved ? <Badge variant="success">{t("aiExtensions.stateOn")}</Badge> : server.changed ? <Badge variant="warning">{t("aiExtensions.stateChanged")}</Badge> : <Badge variant="outline">{t("aiExtensions.stateOff")}</Badge>}
                  {server.approved ? (
                    <Button size="sm" variant="ghost" disabled={busy} onClick={() => void act(server, false)}>{t("aiExtensions.disable")}</Button>
                  ) : !server.problem && asking !== server.key && (
                    <Button size="sm" variant="outline" disabled={busy} onClick={() => setAsking(server.key)}>{t(server.changed ? "aiExtensions.enableAgain" : "aiExtensions.enable")}</Button>
                  )}
                </div>
                <code className="block break-all rounded bg-muted px-2 py-1 font-mono text-micro">{where}</code>
                {(server.envNames.length > 0 || server.headerNames.length > 0 || (server.toolNames || []).length > 0) && (
                  <p className="flex flex-wrap gap-x-3 text-micro text-muted-foreground">
                    {server.envNames.length > 0 && <span>{t("aiExtensions.envNames", { names: server.envNames.join(", ") })}</span>}
                    {server.headerNames.length > 0 && <span>{t("aiExtensions.headerNames", { names: server.headerNames.join(", ") })}</span>}
                    {(server.toolNames || []).length > 0 && <span title={(server.toolNames || []).join(", ")}>{t("aiExtensions.tools", { n: (server.toolNames || []).length })}</span>}
                  </p>
                )}
                {(server.problem || server.lastError) && <p className="flex items-start gap-1 text-xs text-destructive"><TriangleAlert className="mt-0.5 h-3 w-3 shrink-0" />{serverText(server.problem || server.lastError || "")}</p>}
                {asking === server.key && (
                  <div className="space-y-2 rounded-md border border-warning/40 bg-warning/5 p-2.5" role="alertdialog" aria-label={t("aiExtensions.enableTitle", { name: server.name })}>
                    <p className="text-sm font-medium">{t("aiExtensions.enableTitle", { name: server.name })}</p>
                    <p className="text-xs">{server.transport === "stdio" ? t("aiExtensions.enableStdio", { cwd: server.cwd || "~/.server-panel" }) : t("aiExtensions.enableHttp")}</p>
                    <code className="block break-all rounded bg-background px-2 py-1 font-mono text-micro">{where}</code>
                    {server.envNames.length > 0 && <p className="text-xs text-muted-foreground">{t("aiExtensions.enableEnv", { names: server.envNames.join(", ") })}</p>}
                    <p className="text-xs text-muted-foreground">{t("aiExtensions.enableNote")}</p>
                    <div className="flex justify-end gap-2">
                      <Button size="sm" variant="ghost" onClick={() => setAsking("")}>{t("common.cancel")}</Button>
                      <Button size="sm" disabled={busy} onClick={() => void act(server, true)}>{t("aiExtensions.enableConfirm")}</Button>
                    </div>
                  </div>
                )}
              </li>
            );
          })}
        </ul>
      )}
    </section>
  );
}

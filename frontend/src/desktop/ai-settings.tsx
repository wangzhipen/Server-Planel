// Client settings, "AI assistant on this computer" (DA0–DA3 and the design's
// D5 and D10): whether the assistant can reach this computer, the folders it
// may work in, the shell its terminals use, the outside sites its browser was
// allowed and the terminals it has open. Later batches add their settings
// (permission modes and rules, hooks, MCP and skills, usage) here.
import "@/i18n/pages/client-ai";
import "@/i18n/pages/ai-extensions";
import { useEffect, type ReactElement, type ReactNode } from "react";
import { Bot, FolderOpen, FolderPlus, Globe, SquareTerminal, X } from "lucide-react";
import { Button } from "@/components/ui/button";
import { PlainButton } from "@/components/ui/plain-button";
import { Select } from "@/components/ui/select";
import { useI18n } from "@/i18n";
import { desktopPost } from "@/lib/desktop";
import { cn } from "@/lib/utils";
import { useNativeState, type AIClientState } from "@/desktop/native";

type RowProps = { label: string; hint?: string; children: ReactNode };

const REFRESH_EVERY = 3_000;

const SHELL_NAMES: Record<string, string> = { bash: "Git Bash", powershell: "PowerShell", cmd: "cmd" };

function ItemList({ empty, children }: { empty: string; children: ReactNode[] }) {
  if (!children.length) return <p className="pb-2.5 text-xs text-muted-foreground">{empty}</p>;
  return <ul className="mb-2.5 divide-y rounded-md border">{children}</ul>;
}

function Item({ icon, title, detail, action, onAction }: { icon: ReactNode; title: string; detail?: string; action: string; onAction: () => void }) {
  return (
    <li className="flex items-center gap-2 px-3 py-1.5 text-body-sm">
      <span className="shrink-0 text-muted-foreground">{icon}</span>
      <span className="min-w-0 flex-1">
        <span className="block truncate" title={title}>{title}</span>
        {detail && <span className="block truncate text-xs text-muted-foreground" title={detail}>{detail}</span>}
      </span>
      <PlainButton type="button" className="shrink-0 rounded p-1 text-muted-foreground hover:bg-muted hover:text-foreground" aria-label={`${action} ${title}`} title={action} onClick={onAction}><X className="h-3.5 w-3.5" /></PlainButton>
    </li>
  );
}

/** The section's rows; open keeps them fresh while the dialog shows. */
export function AISettingsRows({ Row, open }: { Row: (props: RowProps) => ReactElement; open: boolean }) {
  const { t } = useI18n();
  const { ai } = useNativeState();
  useEffect(() => {
    if (!open) return;
    desktopPost({ t: "aiRefresh" });
    const timer = window.setInterval(() => desktopPost({ t: "aiRefresh" }), REFRESH_EVERY);
    return () => window.clearInterval(timer);
  }, [open]);
  if (!ai) return <p className="py-2.5 text-xs text-muted-foreground">{t("clientAI.unsupported")}</p>;
  return <AISettingsBody Row={Row} ai={ai} />;
}

export function AISettingsBody({ Row, ai: given }: { Row: (props: RowProps) => ReactElement; ai: AIClientState }) {
  const { t } = useI18n();
  // A client up to 2.9.472 sends null for an empty list.
  const ai = { ...given, folders: given.folders ?? [], sites: given.sites ?? [], terminals: given.terminals ?? [] };
  const shells: Array<[string, string]> = [["auto", t("clientAI.shellAuto")], ["bash", "Git Bash"], ["powershell", "PowerShell"], ["cmd", "cmd"]];
  return (
    <>
      <div className="divide-y">
        <Row
          label={t("clientAI.connection")}
          hint={ai.connected ? t("clientAI.connectedHint") : t("clientAI.offlineHint")}
        >
          <span className="inline-flex items-center gap-1.5 text-body-sm">
            <span className={cn("h-2 w-2 rounded-full", ai.connected ? "bg-success" : "bg-muted-foreground/50")} aria-hidden />
            {ai.connected ? t("clientAI.connected") : t("clientAI.offline")}
          </span>
        </Row>
        <Row
          label={t("clientAI.shell")}
          hint={ai.shell === "auto"
            ? t("clientAI.shellAutoHint", { shell: SHELL_NAMES[ai.defaultShell] || ai.defaultShell })
            : ai.shell === "bash" && !ai.bash
              ? t("clientAI.shellNoBash")
              : t("clientAI.shellChosenHint")}
        >
          <Select aria-label={t("clientAI.shell")} value={ai.shell} className="h-8 min-h-0 w-auto rounded-md border bg-background px-2 text-body-sm" onChange={(event) => desktopPost({ t: "set", key: "aiShell", value: event.target.value })}>
            {shells.map(([value, label]) => <option key={value} value={value}>{label}</option>)}
          </Select>
        </Row>
        <Row label={t("clientAI.folders")} hint={t("clientAI.foldersHint")}>
          <Button size="sm" variant="outline" onClick={() => desktopPost({ t: "aiFolderAdd" })}><FolderPlus className="h-3.5 w-3.5" />{t("clientAI.folderAdd")}</Button>
        </Row>
      </div>
      <ItemList empty={t("clientAI.foldersEmpty")}>
        {ai.folders.map((folder) => <Item key={folder.id} icon={<FolderPlus className="h-3.5 w-3.5" />} title={folder.path} action={t("clientAI.remove")} onAction={() => desktopPost({ t: "aiFolderRemove", id: folder.id })} />)}
      </ItemList>
      <div className="divide-y border-t">
        <Row label={t("clientAI.sites")} hint={t("clientAI.sitesHint")}>
          {ai.sites.length > 0 ? <Button size="sm" variant="ghost" onClick={() => desktopPost({ t: "aiSiteForget", key: "" })}>{t("clientAI.revokeAll")}</Button> : <span />}
        </Row>
      </div>
      <ItemList empty={t("clientAI.none")}>
        {ai.sites.map((site) => <Item key={site} icon={<Globe className="h-3.5 w-3.5" />} title={site} action={t("clientAI.revoke")} onAction={() => desktopPost({ t: "aiSiteForget", key: site })} />)}
      </ItemList>
      <div className="divide-y border-t">
        <Row label={t("clientAI.terminals")} hint={t("clientAI.terminalsHint")}>
          {ai.terminals.length > 0 ? <Button size="sm" variant="ghost" onClick={() => desktopPost({ t: "aiTermClose", id: "" })}>{t("clientAI.closeAll")}</Button> : <span />}
        </Row>
      </div>
      <ItemList empty={t("clientAI.terminalsEmpty")}>
        {ai.terminals.map((terminal) => (
          <Item
            key={terminal.id}
            icon={<SquareTerminal className="h-3.5 w-3.5" />}
            title={terminal.name || t("clientAI.terminal")}
            detail={[SHELL_NAMES[terminal.shell] || terminal.shell, terminal.keep ? t("clientAI.kept") : "", terminal.folder].filter(Boolean).join(" · ")}
            action={t("clientAI.close")}
            onAction={() => desktopPost({ t: "aiTermClose", id: terminal.id })}
          />
        ))}
      </ItemList>
      {ai.agentsDir !== undefined && (
        <>
          <div className="divide-y border-t">
            <Row label={t("clientAI.agents")} hint={t("clientAI.agentsHint", { dir: ai.agentsDir || "~/.server-panel/agents" })}>
              <Button size="sm" variant="outline" onClick={() => desktopPost({ t: "aiAgentsOpen" })}><FolderOpen className="h-3.5 w-3.5" />{t("clientAI.agentsOpen")}</Button>
            </Row>
          </div>
          {(ai.agents || []).length > 0 ? (
            <ul className="mb-2.5 divide-y rounded-md border">
              {(ai.agents || []).map((name) => (
                <li key={name} className="flex items-center gap-2 px-3 py-1.5 text-body-sm">
                  <Bot className="h-3.5 w-3.5 shrink-0 text-muted-foreground" />
                  <span className="min-w-0 flex-1 truncate font-mono text-xs" title={name}>{name}</span>
                </li>
              ))}
            </ul>
          ) : <p className="pb-2.5 text-xs text-muted-foreground">{t("clientAI.agentsEmpty")}</p>}
        </>
      )}
      {ai.extensionsDir !== undefined && (
        <div className="divide-y border-t" data-testid="client-extensions">
          <Row label={t("aiExtensions.clientSkills")} hint={t("aiExtensions.clientSkillsHint", { dir: ai.extensionsDir || "~/.server-panel" })}>
            <Button size="sm" variant="outline" onClick={() => desktopPost({ t: "aiExtensionsOpen" })}><FolderOpen className="h-3.5 w-3.5" />{t("aiExtensions.openFolder")}</Button>
          </Row>
          <p className="py-2 text-xs text-muted-foreground">{t("aiExtensions.clientSkillsList", { skills: (ai.skills || []).join(", ") || t("aiExtensions.clientNone") })} · {t("aiExtensions.clientMcpList", { servers: (ai.mcpServers || []).join(", ") || t("aiExtensions.clientNone") })}</p>
        </div>
      )}
    </>
  );
}

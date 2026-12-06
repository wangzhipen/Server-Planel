// The working-folder chip of the AI composer in the Windows client (DA1): a
// folder on this computer the assistant reads, changes and runs commands in,
// through the client. Only folders the person picked in the system dialog
// are offered; the first one opened explains what leaves the computer.
import { useCallback, useEffect, useState } from "react";
import { Check, FolderOpen, FolderPlus, Loader2, X } from "lucide-react";
import { DropdownMenu, type DropdownItem } from "@/components/ui/dropdown-menu";
import { useConfirm } from "@/components/confirm-dialog";
import { useToast } from "@/components/ui/toast";
import { useNativeEvent } from "@/desktop/native";
import { useI18n } from "@/i18n";
import "@/i18n/pages/ai-workspace";
import { v8Api } from "@/api/v8";
import { desktopPost, isDesktop } from "@/lib/desktop";
import { cn } from "@/lib/utils";
import { folderName, loadAIFolders, setWorkspaceChoice, trackWorkspacePick, useWorkspaceChoice, type AIFolders } from "@/lib/ai-workspace-choice";

const noticeKey = "sp.ai.localNoticeSeen";

export function WorkspacePicker({ conversationId, disabled }: { conversationId: string; disabled?: boolean }) {
  const { t } = useI18n();
  const { toast } = useToast();
  const [confirm, confirmDialog] = useConfirm();
  const choice = useWorkspaceChoice(conversationId);
  const [folders, setFolders] = useState<AIFolders | null>(null);
  const [opening, setOpening] = useState("");
  const reload = useCallback(() => loadAIFolders().then(setFolders), []);

  useEffect(() => { void reload(); }, [reload]);

  const open = useCallback(async (path: string) => {
    if (!folders) return;
    if (!folders.bash && !folders.native) {
      toast(t("aiWorkspace.pickerFailed"), t("aiWorkspace.pickerNoBash"));
      return;
    }
    let seen = false;
    try { seen = localStorage.getItem(noticeKey) === "1"; } catch { /* no storage */ }
    if (!seen) {
      if (!(await confirm(t("aiWorkspace.noticeText"), { title: t("aiWorkspace.noticeTitle"), confirmLabel: t("aiWorkspace.noticeOk") }))) return;
      try { localStorage.setItem(noticeKey, "1"); } catch { /* no storage */ }
    }
    setOpening(path);
    try {
      // A message sent meanwhile waits until the choice is stored.
      await trackWorkspacePick((async () => {
        const result = await v8Api.call<{ workspace?: { id?: string; root?: string } }>("POST", "/api/v8/ai/workspaces/local", { deviceId: folders.deviceId, path });
        const id = String(result.workspace?.id || "");
        if (!id) throw new Error(t("aiWorkspace.pickerFailed"));
        setWorkspaceChoice(conversationId, { id, root: String(result.workspace?.root || path) });
      })());
      toast(t("aiWorkspace.pickerOpened", { name: folderName(path) }));
    } catch (problem) {
      toast(t("aiWorkspace.pickerFailed"), problem instanceof Error ? problem.message : String(problem));
    } finally {
      setOpening("");
    }
  }, [confirm, conversationId, folders, t, toast]);

  useNativeEvent("aiFolders", (event) => {
    if (typeof event.error === "string" && event.error) toast(t("aiWorkspace.pickerFailed"), event.error);
    void reload().then(() => {
      if (typeof event.added === "string" && event.added) void open(event.added);
    });
  });

  if (!isDesktop()) return null;
  const items: DropdownItem[] = [{ heading: t("aiWorkspace.pickerHint") }];
  for (const folder of folders?.folders || []) {
    const active = Boolean(choice && choice.root.toLowerCase() === folder.path.toLowerCase());
    items.push({ label: <span className="block max-w-[15rem] truncate" title={folder.path}>{folder.path}</span>, icon: active ? <Check /> : <FolderOpen />, onSelect: () => void open(folder.path) });
  }
  if (!folders?.folders.length) items.push({ label: t("aiWorkspace.pickerEmpty"), disabled: true });
  items.push({ separator: true });
  items.push({ label: t("aiWorkspace.pickerAdd"), icon: <FolderPlus />, onSelect: () => desktopPost({ t: "aiFolderAdd" }) });
  if (choice) items.push({ label: t("aiWorkspace.pickerNone"), icon: <X />, onSelect: () => setWorkspaceChoice(conversationId, null) });

  const label = opening ? t("aiWorkspace.pickerOpening", { name: folderName(opening) }) : choice ? folderName(choice.root) : t("aiWorkspace.pickerLabel");
  return (
    <>
      <DropdownMenu
        label={t("aiWorkspace.pickerLabel")}
        side="top"
        align="start"
        className="w-80"
        items={disabled ? [] : items}
        trigger={(
          <span data-testid="ai-workspace-picker" className={cn("inline-flex h-7 max-w-[11rem] items-center gap-1 rounded-full px-2 text-micro", choice ? "bg-primary/10 text-primary" : "text-muted-foreground")} title={choice?.root || t("aiWorkspace.pickerHint")}>
            {opening ? <Loader2 className="h-3.5 w-3.5 shrink-0 animate-spin" /> : <FolderOpen className="h-3.5 w-3.5 shrink-0" />}
            <span className="truncate">{label}</span>
          </span>
        )}
      />
      {confirmDialog}
    </>
  );
}

import { useEffect, useRef, useState } from "react";
import { ArrowDown, ArrowUp, Layers, Pencil, RefreshCw, Trash2 } from "lucide-react";
import { useI18n } from "@/i18n";
import { type DesktopActions } from "@/lib/desktop";
import { Button } from "@/components/ui/button";
import { Dialog, DialogContent, DialogDescription, DialogHeader, DialogTitle } from "@/components/ui/dialog";
import { Menu, type MenuEntry } from "@/desktop/menu";
import { WORKSPACE_LIMIT, loadWorkspaces, moveWorkspace, renameWorkspace, saveWorkspace, storeWorkspaces, type Workspace, type WorkspaceTab } from "@/desktop/workspaces";
import { Input } from "@/components/ui/input";
import { PlainButton } from "@/components/ui/plain-button";
import "@/i18n/pages/workspace-menu";

function useWorkspaces() {
  const [list, setList] = useState<Workspace[]>(loadWorkspaces);
  useEffect(() => {
    const reload = () => setList(loadWorkspaces());
    window.addEventListener("server-panel:workspaces", reload);
    window.addEventListener("storage", reload);
    return () => {
      window.removeEventListener("server-panel:workspaces", reload);
      window.removeEventListener("storage", reload);
    };
  }, []);
  return list;
}

/** The title bar's workspace button: open a saved set of tabs, or save the current one. */
export function WorkspaceButton({ tabs, active, actions }: { tabs: WorkspaceTab[]; active: string; actions: DesktopActions }) {
  const { t } = useI18n();
  const list = useWorkspaces();
  const button = useRef<HTMLButtonElement>(null);
  const [menu, setMenu] = useState<{ x: number; y: number } | null>(null);
  const [saving, setSaving] = useState(false);
  const [managing, setManaging] = useState(false);
  const entries: MenuEntry[] = [
    ...list.map((item) => ({ label: item.name, sub: t("workspaceMenu.tabs", { n: item.tabs.length }), onSelect: () => actions.openSet(item.tabs.map((tab) => tab.path), item.active) })),
    ...(list.length ? [{ separator: true } as const] : []),
    { label: t("workspaceMenu.saveTheseTabsAs"), onSelect: () => setSaving(true) },
    { label: t("workspaceMenu.manageWorkspaces"), disabled: !list.length, onSelect: () => setManaging(true) },
  ];
  return (
    <>
      <PlainButton
        ref={button}
        type="button"
        className="dt-bar-button"
        title={t("workspaceMenu.workspacesSetsOfTabs")}
        aria-label={t("workspaceMenu.workspaces")}
        aria-haspopup="menu"
        onClick={() => {
          const box = button.current?.getBoundingClientRect();
          setMenu(box ? { x: box.left, y: box.bottom + 4 } : { x: 80, y: 40 });
        }}
      >
        <Layers className="h-4 w-4" />
      </PlainButton>
      {menu && <Menu x={menu.x} y={menu.y} width={260} entries={entries} onClose={() => setMenu(null)} />}
      <SaveWorkspaceDialog open={saving} onOpenChange={setSaving} list={list} tabs={tabs} active={active} />
      <ManageWorkspacesDialog open={managing} onOpenChange={setManaging} list={list} tabs={tabs} active={active} />
    </>
  );
}

function SaveWorkspaceDialog({ open, onOpenChange, list, tabs, active }: { open: boolean; onOpenChange: (open: boolean) => void; list: Workspace[]; tabs: WorkspaceTab[]; active: string }) {
  const { t } = useI18n();
  const [name, setName] = useState("");
  const [problem, setProblem] = useState("");
  useEffect(() => { if (open) { setName(""); setProblem(""); } }, [open]);
  const replacing = list.find((item) => item.name.toLowerCase() === name.trim().toLowerCase());
  const save = () => {
    const next = saveWorkspace(list, name, tabs, active);
    if (!next) {
      setProblem(name.trim() ? t("workspaceMenu.atMostWorkspacesDelete", { n: WORKSPACE_LIMIT }) : t("workspaceMenu.enterAName"));
      return;
    }
    if (!storeWorkspaces(next)) { setProblem(t("workspaceMenu.couldNotSaveLocal")); return; }
    onOpenChange(false);
  };
  return (
    <Dialog open={open} onOpenChange={onOpenChange}>
      <DialogContent className="max-w-md">
        <DialogHeader>
          <DialogTitle>{t("workspaceMenu.saveWorkspace")}</DialogTitle>
          <DialogDescription>{t("workspaceMenu.remembersTheOpenTabs", { n: tabs.length })}</DialogDescription>
        </DialogHeader>
        <form className="space-y-3" onSubmit={(event) => { event.preventDefault(); save(); }}>
          <Input autoFocus value={name} maxLength={40} placeholder={t("workspaceMenu.forExampleWeb01Troubleshooting")} onChange={(event) => { setName(event.target.value); setProblem(""); }} className="h-9 w-full rounded-md border bg-background px-3 text-sm" />
          <ul className="max-h-40 space-y-0.5 overflow-auto text-xs text-muted-foreground">
            {tabs.map((tab) => <li key={tab.path} className="truncate">{tab.path === active ? "● " : "○ "}{tab.title || tab.path}</li>)}
          </ul>
          {replacing && !problem && <p className="text-xs text-warning">{t("workspaceMenu.replacesTheWorkspace", { name: replacing.name })}</p>}
          {problem && <p role="alert" className="text-xs text-destructive">{problem}</p>}
          <div className="flex justify-end gap-2">
            <Button type="button" variant="outline" onClick={() => onOpenChange(false)}>{t("workspaceMenu.cancel")}</Button>
            <Button type="submit" disabled={!name.trim()}>{t("workspaceMenu.save")}</Button>
          </div>
        </form>
      </DialogContent>
    </Dialog>
  );
}

function ManageWorkspacesDialog({ open, onOpenChange, list, tabs, active }: { open: boolean; onOpenChange: (open: boolean) => void; list: Workspace[]; tabs: WorkspaceTab[]; active: string }) {
  const { t, language } = useI18n();
  const [editing, setEditing] = useState<{ id: string; name: string } | null>(null);
  const [problem, setProblem] = useState("");
  useEffect(() => { if (open) { setEditing(null); setProblem(""); } }, [open]);
  const rename = () => {
    if (!editing) return;
    const next = renameWorkspace(list, editing.id, editing.name);
    if (!next) { setProblem(t("workspaceMenu.theNameMustNot")); return; }
    storeWorkspaces(next);
    setEditing(null);
    setProblem("");
  };
  return (
    <Dialog open={open} onOpenChange={onOpenChange}>
      <DialogContent className="max-w-lg">
        <DialogHeader>
          <DialogTitle>{t("workspaceMenu.manageWorkspaces2")}</DialogTitle>
          <DialogDescription>{t("workspaceMenu.renameReorderUpdateFrom")}</DialogDescription>
        </DialogHeader>
        {!list.length && <p className="py-6 text-center text-sm text-muted-foreground">{t("workspaceMenu.noWorkspacesYet")}</p>}
        <div className="divide-y rounded-lg border">
          {list.map((item, index) => (
            <div key={item.id} className="flex items-center gap-2 px-3 py-2 text-sm">
              {editing?.id === item.id ? (
                <form className="flex min-w-0 flex-1 gap-2" onSubmit={(event) => { event.preventDefault(); rename(); }}>
                  <Input autoFocus value={editing.name} maxLength={40} onChange={(event) => { setEditing({ ...editing, name: event.target.value }); setProblem(""); }} onKeyDown={(event) => { if (event.key === "Escape") { event.stopPropagation(); setEditing(null); } }} className="h-8 min-w-0 flex-1 rounded-md border bg-background px-2 text-sm" />
                  <Button type="submit" size="sm">{t("workspaceMenu.ok")}</Button>
                </form>
              ) : (
                <span className="min-w-0 flex-1">
                  <span className="block truncate font-medium">{item.name}</span>
                  <span className="block truncate text-xs text-muted-foreground" title={item.tabs.map((tab) => tab.title || tab.path).join(" · ")}>
                    {t("workspaceMenu.tabs", { n: item.tabs.length })}{item.savedAt ? ` · ${new Date(item.savedAt).toLocaleString(language === "en-US" ? "en-US" : "zh-CN", { month: "numeric", day: "numeric", hour: "2-digit", minute: "2-digit" })}` : ""} · {item.tabs.map((tab) => tab.title || tab.path).join(" · ")}
                  </span>
                </span>
              )}
              {editing?.id !== item.id && <>
                <Button size="icon" variant="ghost" className="h-7 w-7" disabled={index === 0} aria-label={t("workspaceMenu.moveUp")} title={t("workspaceMenu.moveUp")} onClick={() => storeWorkspaces(moveWorkspace(list, item.id, -1))}><ArrowUp className="h-3.5 w-3.5" /></Button>
                <Button size="icon" variant="ghost" className="h-7 w-7" disabled={index === list.length - 1} aria-label={t("workspaceMenu.moveDown")} title={t("workspaceMenu.moveDown")} onClick={() => storeWorkspaces(moveWorkspace(list, item.id, 1))}><ArrowDown className="h-3.5 w-3.5" /></Button>
                <Button size="icon" variant="ghost" className="h-7 w-7" aria-label={t("workspaceMenu.rename")} title={t("workspaceMenu.rename")} onClick={() => { setEditing({ id: item.id, name: item.name }); setProblem(""); }}><Pencil className="h-3.5 w-3.5" /></Button>
                <Button size="icon" variant="ghost" className="h-7 w-7" aria-label={t("workspaceMenu.updateFromTheCurrent")} title={t("workspaceMenu.updateFromTheCurrent")} onClick={() => { const next = saveWorkspace(list, item.name, tabs, active); if (next) storeWorkspaces(next); }}><RefreshCw className="h-3.5 w-3.5" /></Button>
                <Button size="icon" variant="ghost" className="h-7 w-7" aria-label={t("workspaceMenu.delete")} title={t("workspaceMenu.delete")} onClick={() => storeWorkspaces(list.filter((entry) => entry.id !== item.id))}><Trash2 className="h-3.5 w-3.5" /></Button>
              </>}
            </div>
          ))}
        </div>
        {problem && <p role="alert" className="text-xs text-destructive">{problem}</p>}
      </DialogContent>
    </Dialog>
  );
}

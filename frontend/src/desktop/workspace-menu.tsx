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
  const { tx } = useI18n();
  const list = useWorkspaces();
  const button = useRef<HTMLButtonElement>(null);
  const [menu, setMenu] = useState<{ x: number; y: number } | null>(null);
  const [saving, setSaving] = useState(false);
  const [managing, setManaging] = useState(false);
  const entries: MenuEntry[] = [
    ...list.map((item) => ({ label: item.name, sub: tx("{n} 个标签", "{n} tabs", { n: item.tabs.length }), onSelect: () => actions.openSet(item.tabs.map((tab) => tab.path), item.active) })),
    ...(list.length ? [{ separator: true } as const] : []),
    { label: tx("把当前标签存为工作区…", "Save these tabs as a workspace…"), onSelect: () => setSaving(true) },
    { label: tx("管理工作区…", "Manage workspaces…"), disabled: !list.length, onSelect: () => setManaging(true) },
  ];
  return (
    <>
      <PlainButton
        ref={button}
        type="button"
        className="dt-bar-button"
        title={tx("工作区：一组常一起用的标签", "Workspaces: sets of tabs used together")}
        aria-label={tx("工作区", "Workspaces")}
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
  const { tx } = useI18n();
  const [name, setName] = useState("");
  const [problem, setProblem] = useState("");
  useEffect(() => { if (open) { setName(""); setProblem(""); } }, [open]);
  const replacing = list.find((item) => item.name.toLowerCase() === name.trim().toLowerCase());
  const save = () => {
    const next = saveWorkspace(list, name, tabs, active);
    if (!next) {
      setProblem(name.trim() ? tx("最多保存 {n} 个工作区，请先删除不用的", "At most {n} workspaces; delete one you no longer use first", { n: WORKSPACE_LIMIT }) : tx("请输入名称", "Enter a name"));
      return;
    }
    if (!storeWorkspaces(next)) { setProblem(tx("保存失败：本机存储不可用", "Could not save: local storage is unavailable")); return; }
    onOpenChange(false);
  };
  return (
    <Dialog open={open} onOpenChange={onOpenChange}>
      <DialogContent className="max-w-md">
        <DialogHeader>
          <DialogTitle>{tx("保存工作区", "Save workspace")}</DialogTitle>
          <DialogDescription>{tx("记住现在打开的 {n} 个标签和当前页，之后一步恢复。只保存在这台电脑上。", "Remembers the {n} open tabs and the current page so they come back in one step. Kept on this computer only.", { n: tabs.length })}</DialogDescription>
        </DialogHeader>
        <form className="space-y-3" onSubmit={(event) => { event.preventDefault(); save(); }}>
          <Input autoFocus value={name} maxLength={40} placeholder={tx("例如：web01 排障", "For example: web01 troubleshooting")} onChange={(event) => { setName(event.target.value); setProblem(""); }} className="h-9 w-full rounded-md border bg-background px-3 text-sm" />
          <ul className="max-h-40 space-y-0.5 overflow-auto text-xs text-muted-foreground">
            {tabs.map((tab) => <li key={tab.path} className="truncate">{tab.path === active ? "● " : "○ "}{tab.title || tab.path}</li>)}
          </ul>
          {replacing && !problem && <p className="text-xs text-warning">{tx("将覆盖同名工作区「{name}」", "Replaces the workspace “{name}”", { name: replacing.name })}</p>}
          {problem && <p role="alert" className="text-xs text-destructive">{problem}</p>}
          <div className="flex justify-end gap-2">
            <Button type="button" variant="outline" onClick={() => onOpenChange(false)}>{tx("取消", "Cancel")}</Button>
            <Button type="submit" disabled={!name.trim()}>{tx("保存", "Save")}</Button>
          </div>
        </form>
      </DialogContent>
    </Dialog>
  );
}

function ManageWorkspacesDialog({ open, onOpenChange, list, tabs, active }: { open: boolean; onOpenChange: (open: boolean) => void; list: Workspace[]; tabs: WorkspaceTab[]; active: string }) {
  const { tx, language } = useI18n();
  const [editing, setEditing] = useState<{ id: string; name: string } | null>(null);
  const [problem, setProblem] = useState("");
  useEffect(() => { if (open) { setEditing(null); setProblem(""); } }, [open]);
  const rename = () => {
    if (!editing) return;
    const next = renameWorkspace(list, editing.id, editing.name);
    if (!next) { setProblem(tx("名称不能为空，也不能与其他工作区重复", "The name must not be empty or the same as another workspace")); return; }
    storeWorkspaces(next);
    setEditing(null);
    setProblem("");
  };
  return (
    <Dialog open={open} onOpenChange={onOpenChange}>
      <DialogContent className="max-w-lg">
        <DialogHeader>
          <DialogTitle>{tx("管理工作区", "Manage workspaces")}</DialogTitle>
          <DialogDescription>{tx("重命名、调整顺序、用当前标签更新，或删除。", "Rename, reorder, update from the current tabs, or delete.")}</DialogDescription>
        </DialogHeader>
        {!list.length && <p className="py-6 text-center text-sm text-muted-foreground">{tx("还没有工作区", "No workspaces yet")}</p>}
        <div className="divide-y rounded-lg border">
          {list.map((item, index) => (
            <div key={item.id} className="flex items-center gap-2 px-3 py-2 text-sm">
              {editing?.id === item.id ? (
                <form className="flex min-w-0 flex-1 gap-2" onSubmit={(event) => { event.preventDefault(); rename(); }}>
                  <Input autoFocus value={editing.name} maxLength={40} onChange={(event) => { setEditing({ ...editing, name: event.target.value }); setProblem(""); }} onKeyDown={(event) => { if (event.key === "Escape") { event.stopPropagation(); setEditing(null); } }} className="h-8 min-w-0 flex-1 rounded-md border bg-background px-2 text-sm" />
                  <Button type="submit" size="sm">{tx("确定", "OK")}</Button>
                </form>
              ) : (
                <span className="min-w-0 flex-1">
                  <span className="block truncate font-medium">{item.name}</span>
                  <span className="block truncate text-xs text-muted-foreground" title={item.tabs.map((tab) => tab.title || tab.path).join(" · ")}>
                    {tx("{n} 个标签", "{n} tabs", { n: item.tabs.length })}{item.savedAt ? ` · ${new Date(item.savedAt).toLocaleString(language === "en-US" ? "en-US" : "zh-CN", { month: "numeric", day: "numeric", hour: "2-digit", minute: "2-digit" })}` : ""} · {item.tabs.map((tab) => tab.title || tab.path).join(" · ")}
                  </span>
                </span>
              )}
              {editing?.id !== item.id && <>
                <Button size="icon" variant="ghost" className="h-7 w-7" disabled={index === 0} aria-label={tx("上移", "Move up")} title={tx("上移", "Move up")} onClick={() => storeWorkspaces(moveWorkspace(list, item.id, -1))}><ArrowUp className="h-3.5 w-3.5" /></Button>
                <Button size="icon" variant="ghost" className="h-7 w-7" disabled={index === list.length - 1} aria-label={tx("下移", "Move down")} title={tx("下移", "Move down")} onClick={() => storeWorkspaces(moveWorkspace(list, item.id, 1))}><ArrowDown className="h-3.5 w-3.5" /></Button>
                <Button size="icon" variant="ghost" className="h-7 w-7" aria-label={tx("重命名", "Rename")} title={tx("重命名", "Rename")} onClick={() => { setEditing({ id: item.id, name: item.name }); setProblem(""); }}><Pencil className="h-3.5 w-3.5" /></Button>
                <Button size="icon" variant="ghost" className="h-7 w-7" aria-label={tx("用当前标签更新", "Update from the current tabs")} title={tx("用当前标签更新", "Update from the current tabs")} onClick={() => { const next = saveWorkspace(list, item.name, tabs, active); if (next) storeWorkspaces(next); }}><RefreshCw className="h-3.5 w-3.5" /></Button>
                <Button size="icon" variant="ghost" className="h-7 w-7" aria-label={tx("删除", "Delete")} title={tx("删除", "Delete")} onClick={() => storeWorkspaces(list.filter((entry) => entry.id !== item.id))}><Trash2 className="h-3.5 w-3.5" /></Button>
              </>}
            </div>
          ))}
        </div>
        {problem && <p role="alert" className="text-xs text-destructive">{problem}</p>}
      </DialogContent>
    </Dialog>
  );
}

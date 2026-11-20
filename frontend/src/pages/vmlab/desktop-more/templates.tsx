// Templates: the list, their text and making one from a machine.
import { useState, type FormEvent } from "react";
import { Layers, Loader2, Pencil, Plus, Trash2 } from "lucide-react";
import { Button } from "@/components/ui/button";
import { Card, CardContent, CardDescription, CardHeader, CardTitle } from "@/components/ui/card";
import { Dialog, DialogContent, DialogDescription, DialogHeader, DialogTitle } from "@/components/ui/dialog";
import { useConfirm } from "@/components/confirm-dialog";
import { useToast } from "@/components/ui/toast";
import { useI18n, listSep } from "@/i18n";
import { cn } from "@/lib/utils";
import { gb, lab, labErrorText, type LabMachine, type LabTemplate } from "@/pages/vmlab-desktop-shared";
import { Input } from "@/components/ui/input";
import { Textarea } from "@/components/ui/textarea";
import { field, messageOf, useAct } from "@/pages/vmlab/desktop-more/shared";

// ---------------------------------------------------------------- templates

export function TemplatesCard({ templates, onChanged, onCreateFrom }: { templates: LabTemplate[]; onChanged: () => void; onCreateFrom: (template: LabTemplate) => void }) {
  const { tx } = useI18n();
  const [confirm, confirmDialog] = useConfirm();
  const [editing, setEditing] = useState<LabTemplate | null>(null);
  const { working, act } = useAct(tx("模板没有改成", "The template was not changed"), onChanged);
  const remove = async (template: LabTemplate) => {
    if (!await confirm(tx("删除模板「{name}」？它的硬盘会一起删除，无法恢复。", "Delete template \"{name}\"? Its disk is deleted with it and cannot be recovered.", { name: template.name }), { destructive: true, confirmLabel: tx("删除", "Delete") })) return;
    void act(template.id, () => lab(`templates/${template.id}`, { method: "DELETE" }), tx("模板已删除", "Template deleted"));
  };
  return (
    <Card>
      {confirmDialog}
      <CardHeader className="pb-3">
        <CardTitle className="flex items-center gap-2"><Layers className="h-4 w-4" />{tx("模板", "Templates")}</CardTitle>
        <CardDescription>{tx("把装好软件、改好设置的虚拟机存成模板，以后用它几秒钟就能建出新虚拟机：新虚拟机只保存自己的改动，开机时会重新生成主机名、SSH 密钥和机器 ID。在虚拟机的「更多」菜单里选「存为模板」（需要先关机）。", "Keep a machine with its software and settings as a template and make new machines from it in seconds: each keeps only its own changes and gets its own host name, SSH keys and machine ID when it boots. Choose Save as template in a machine's More menu (shut it down first).")}</CardDescription>
      </CardHeader>
      <CardContent>
        {templates.length === 0 ? <p className="text-sm text-muted-foreground">{tx("还没有模板。", "No templates yet.")}</p> : (
          <div className="grid gap-2 sm:grid-cols-2 xl:grid-cols-3">
            {templates.map((template) => (
              <div key={template.id} className="space-y-1.5 rounded-lg border bg-card p-3">
                <div className="flex items-start gap-2">
                  <div className="min-w-0 flex-1">
                    <p className="truncate text-sm font-medium" title={template.name}>{template.name}</p>
                    <p className="truncate text-xs text-muted-foreground">{template.image || template.imageId} · {template.cpus}C/{gb(template.memoryMb)} · {template.diskGb} GB · {gb(template.sizeMb)}</p>
                  </div>
                  <Button variant="ghost" size="icon" className="h-7 w-7" title={tx("改名或备注", "Rename or note")} aria-label={tx("改名或备注", "Rename or note")} onClick={() => setEditing(template)}><Pencil className="h-3.5 w-3.5" /></Button>
                  <Button variant="ghost" size="icon" className="h-7 w-7" disabled={working === template.id || template.users.length > 0}
                    title={template.users.length ? tx("这些虚拟机是用它建的：{names}。先删除它们并清空回收站。", "Machines made from it: {names}. Delete them and empty the recycle bin first.", { names: template.users.join(listSep()) }) : tx("删除模板", "Delete template")}
                    aria-label={tx("删除模板", "Delete template")} onClick={() => void remove(template)}><Trash2 className="h-3.5 w-3.5" /></Button>
                </div>
                {template.note && <p className="line-clamp-3 whitespace-pre-wrap text-xs">{template.note}</p>}
                <p className="text-micro text-muted-foreground">{tx("由 {source} 于 {at} 制作", "From {source}, {at}", { source: template.source, at: new Date(template.createdAt).toLocaleString() })}{template.users.length ? tx(" · {n} 台虚拟机在用", " · used by {n}", { n: template.users.length }) : ""}</p>
                <Button size="sm" variant="outline" className="h-7" onClick={() => onCreateFrom(template)}><Plus className="h-3.5 w-3.5" />{tx("用它新建", "New machine from it")}</Button>
              </div>
            ))}
          </div>
        )}
      </CardContent>
      {editing && <TemplateTextDialog title={tx("模板名称与备注", "Template name and note")} initialName={editing.name} initialNote={editing.note || ""} onClose={() => setEditing(null)}
        onSave={(name, note) => lab(`templates/${editing.id}`, { method: "POST", body: JSON.stringify({ name, note }) }).then(() => { onChanged(); })} />}
    </Card>
  );
}

function TemplateTextDialog({ title, description, initialName, initialNote, saveLabel, onClose, onSave }: { title: string; description?: string; initialName: string; initialNote: string; saveLabel?: string; onClose: () => void; onSave: (name: string, note: string) => Promise<unknown> }) {
  const { tx } = useI18n();
  const [name, setName] = useState(initialName);
  const [note, setNote] = useState(initialNote);
  const [working, setWorking] = useState(false);
  const [error, setError] = useState("");
  const save = async (event: FormEvent) => {
    event.preventDefault();
    setWorking(true);
    setError("");
    try {
      await onSave(name.trim(), note.trim());
      onClose();
    } catch (failure) {
      setError(labErrorText(messageOf(failure), tx));
    } finally {
      setWorking(false);
    }
  };
  return (
    <Dialog open onOpenChange={(open) => { if (!open) onClose(); }}>
      <DialogContent className="max-w-md">
        <DialogHeader>
          <DialogTitle>{title}</DialogTitle>
          {description && <DialogDescription>{description}</DialogDescription>}
        </DialogHeader>
        <form className="space-y-3" onSubmit={(event) => void save(event)}>
          <label className="block space-y-1 text-sm"><span className="text-muted-foreground">{tx("名称", "Name")}</span>
            <Input className={cn(field, "h-9 w-full")} value={name} maxLength={40} required autoFocus onChange={(event) => setName(event.target.value)} placeholder={tx("如：ubuntu-docker", "e.g. ubuntu-docker")} /></label>
          <label className="block space-y-1 text-sm"><span className="text-muted-foreground">{tx("备注（装了什么、怎么用）", "Note (what is installed, how to use it)")}</span>
            <Textarea className="min-h-[5rem] w-full rounded-lg border border-input bg-background px-2.5 py-1.5 text-sm" maxLength={500} value={note} onChange={(event) => setNote(event.target.value)} /></label>
          {error && <p className="rounded-lg border border-destructive/30 bg-destructive/5 p-2 text-sm text-destructive">{error}</p>}
          <div className="flex justify-end gap-2">
            <Button type="button" variant="outline" onClick={onClose}>{tx("取消", "Cancel")}</Button>
            <Button type="submit" disabled={working || !name.trim()}>{working && <Loader2 className="h-4 w-4 animate-spin" />}{saveLabel || tx("保存", "Save")}</Button>
          </div>
        </form>
      </DialogContent>
    </Dialog>
  );
}

export function MakeTemplateDialog({ machine, onClose, onStarted }: { machine: LabMachine; onClose: () => void; onStarted: () => void }) {
  const { tx } = useI18n();
  const { toast } = useToast();
  return (
    <TemplateTextDialog title={tx("存为模板", "Save as template")} saveLabel={tx("制作模板", "Make the template")}
      description={tx("复制「{name}」的系统盘，用一台不联网的临时副本封装：卸载面板 Agent、清除 cloud-init 记录和机器 ID。{name} 本身不变。需要几分钟，期间{name}不能开机。数据盘不会包含在模板里。", "Copies {name}'s system disk and seals it in a temporary copy without a network: the panel Agent is removed, cloud-init's records and the machine ID are cleared. {name} itself is unchanged. It takes a few minutes, during which {name} cannot start. Data disks are not part of the template.", { name: machine.name })}
      initialName={`${machine.name}-template`.slice(0, 40)} initialNote={machine.note || ""} onClose={onClose}
      onSave={(name, note) => lab(`vms/${machine.id}/template`, { method: "POST", body: JSON.stringify({ name, note }) }).then(() => { toast(tx("正在制作模板", "Making the template"), tx("进度在任务中心里", "Its progress is in the task center")); onStarted(); })} />
  );
}

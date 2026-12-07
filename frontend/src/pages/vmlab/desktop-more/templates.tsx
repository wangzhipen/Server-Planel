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
import "@/i18n/pages/templates";

// ---------------------------------------------------------------- templates

export function TemplatesCard({ templates, onChanged, onCreateFrom }: { templates: LabTemplate[]; onChanged: () => void; onCreateFrom: (template: LabTemplate) => void }) {
  const { t } = useI18n();
  const [confirm, confirmDialog] = useConfirm();
  const [editing, setEditing] = useState<LabTemplate | null>(null);
  const { working, act } = useAct(t("templates.theTemplateWasNot"), onChanged);
  const remove = async (template: LabTemplate) => {
    if (!await confirm(t("templates.deleteTemplateItsDisk", { name: template.name }), { destructive: true, confirmLabel: t("templates.delete") })) return;
    void act(template.id, () => lab(`templates/${template.id}`, { method: "DELETE" }), t("templates.templateDeleted"));
  };
  return (
    <Card>
      {confirmDialog}
      <CardHeader className="pb-3">
        <CardTitle className="flex items-center gap-2"><Layers className="h-4 w-4" />{t("templates.templates")}</CardTitle>
        <CardDescription>{t("templates.keepAMachineWith")}</CardDescription>
      </CardHeader>
      <CardContent>
        {templates.length === 0 ? <p className="text-sm text-muted-foreground">{t("templates.noTemplatesYet")}</p> : (
          <div className="grid gap-2 sm:grid-cols-2 xl:grid-cols-3">
            {templates.map((template) => (
              <div key={template.id} className="space-y-1.5 rounded-lg border bg-card p-3">
                <div className="flex items-start gap-2">
                  <div className="min-w-0 flex-1">
                    <p className="truncate text-sm font-medium" title={template.name}>{template.name}</p>
                    <p className="truncate text-xs text-muted-foreground">{template.image || template.imageId} · {template.cpus}C/{gb(template.memoryMb)} · {template.diskGb} GB · {gb(template.sizeMb)}</p>
                  </div>
                  <Button variant="ghost" size="icon" className="h-7 w-7" title={t("templates.renameOrNote")} aria-label={t("templates.renameOrNote")} onClick={() => setEditing(template)}><Pencil className="h-3.5 w-3.5" /></Button>
                  <Button variant="ghost" size="icon" className="h-7 w-7" disabled={working === template.id || template.users.length > 0}
                    title={template.users.length ? t("templates.machinesMadeFromIt", { names: template.users.join(listSep()) }) : t("templates.deleteTemplate")}
                    aria-label={t("templates.deleteTemplate")} onClick={() => void remove(template)}><Trash2 className="h-3.5 w-3.5" /></Button>
                </div>
                {template.note && <p className="line-clamp-3 whitespace-pre-wrap text-xs">{template.note}</p>}
                <p className="text-micro text-muted-foreground">{t("templates.from", { source: template.source, at: new Date(template.createdAt).toLocaleString() })}{template.users.length ? t("templates.usedBy", { n: template.users.length }) : ""}</p>
                <Button size="sm" variant="outline" className="h-7" onClick={() => onCreateFrom(template)}><Plus className="h-3.5 w-3.5" />{t("templates.newMachineFromIt")}</Button>
              </div>
            ))}
          </div>
        )}
      </CardContent>
      {editing && <TemplateTextDialog title={t("templates.templateNameAndNote")} initialName={editing.name} initialNote={editing.note || ""} onClose={() => setEditing(null)}
        onSave={(name, note) => lab(`templates/${editing.id}`, { method: "POST", body: JSON.stringify({ name, note }) }).then(() => { onChanged(); })} />}
    </Card>
  );
}

function TemplateTextDialog({ title, description, initialName, initialNote, saveLabel, onClose, onSave }: { title: string; description?: string; initialName: string; initialNote: string; saveLabel?: string; onClose: () => void; onSave: (name: string, note: string) => Promise<unknown> }) {
  const { t, tx } = useI18n();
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
          <label className="block space-y-1 text-sm"><span className="text-muted-foreground">{t("templates.name")}</span>
            <Input className={cn(field, "h-9 w-full")} value={name} maxLength={40} required autoFocus onChange={(event) => setName(event.target.value)} placeholder={t("templates.eGUbuntuDocker")} /></label>
          <label className="block space-y-1 text-sm"><span className="text-muted-foreground">{t("templates.noteWhatIsInstalled")}</span>
            <Textarea className="min-h-[5rem] w-full rounded-lg border border-input bg-background px-2.5 py-1.5 text-sm" maxLength={500} value={note} onChange={(event) => setNote(event.target.value)} /></label>
          {error && <p className="rounded-lg border border-destructive/30 bg-destructive/5 p-2 text-sm text-destructive">{error}</p>}
          <div className="flex justify-end gap-2">
            <Button type="button" variant="outline" onClick={onClose}>{t("templates.cancel")}</Button>
            <Button type="submit" disabled={working || !name.trim()}>{working && <Loader2 className="h-4 w-4 animate-spin" />}{saveLabel || t("templates.save")}</Button>
          </div>
        </form>
      </DialogContent>
    </Dialog>
  );
}

export function MakeTemplateDialog({ machine, onClose, onStarted }: { machine: LabMachine; onClose: () => void; onStarted: () => void }) {
  const { t } = useI18n();
  const { toast } = useToast();
  return (
    <TemplateTextDialog title={t("templates.saveAsTemplate")} saveLabel={t("templates.makeTheTemplate")}
      description={t("templates.copiesSSystemDisk", { name: machine.name })}
      initialName={`${machine.name}-template`.slice(0, 40)} initialNote={machine.note || ""} onClose={onClose}
      onSave={(name, note) => lab(`vms/${machine.id}/template`, { method: "POST", body: JSON.stringify({ name, note }) }).then(() => { toast(t("templates.makingTheTemplate"), t("templates.itsProgressIsIn")); onStarted(); })} />
  );
}

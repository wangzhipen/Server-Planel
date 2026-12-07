// Dialogs: storage, clone, import and group.
import { useEffect, useState, type FormEvent } from "react";
import { AlertTriangle, HardDrive, Loader2 } from "lucide-react";
import { Button } from "@/components/ui/button";
import { Dialog, DialogContent, DialogDescription, DialogHeader, DialogTitle } from "@/components/ui/dialog";
import { useToast } from "@/components/ui/toast";
import { useI18n, listSep } from "@/i18n";
import { cn } from "@/lib/utils";
import { gb, lab, labErrorText, type LabDrive, type LabImage, type LabMachine, type LabState } from "@/pages/vmlab-desktop-shared";
import { Checkbox } from "@/components/ui/checkbox";
import { Input } from "@/components/ui/input";
import { PlainButton } from "@/components/ui/plain-button";
import { Select } from "@/components/ui/select";
import { Radio } from "@/components/ui/radio-group";
import { agentInstallCommand } from "@/pages/vmlab/desktop/shared";
import "@/i18n/pages/dialogs";

// StorageDialog moves images and machine disks to a folder on another drive.
export function StorageDialog({ state, onClose, onStarted }: { state: LabState; onClose: () => void; onStarted: () => void }) {
  const { t } = useI18n();
  const { toast } = useToast();
  const currentDrive = state.root.slice(0, 2).toUpperCase();
  const suggested = (drive: LabDrive) => `${drive.root}ServerPanel-VMLab`;
  const roomiest = [...state.drives].filter((drive) => drive.root.slice(0, 2).toUpperCase() !== currentDrive).sort((a, b) => b.freeMb - a.freeMb)[0];
  const [path, setPath] = useState(roomiest ? suggested(roomiest) : state.root);
  const [submitting, setSubmitting] = useState(false);
  const [error, setError] = useState("");
  const running = state.machines.filter((machine) => machine.status !== "stopped");
  const usedMb = state.images.reduce((sum, image) => sum + Math.round((image.bytes || 0) / 1048576), 0) + state.machines.reduce((sum, machine) => sum + machine.diskMb, 0);
  const chosenDrive = path.slice(0, 2).toUpperCase();

  const submit = async (event: FormEvent) => {
    event.preventDefault();
    setSubmitting(true);
    setError("");
    try {
      await lab("storage", { method: "POST", body: JSON.stringify({ path: path.trim() }) });
      toast(t("dialogs.moving"), t("dialogs.machinesAndImagesAre", { path: path.trim() }));
      onStarted();
    } catch (failure) {
      setError(failure instanceof Error ? failure.message : String(failure));
    } finally {
      setSubmitting(false);
    }
  };

  return (
    <Dialog open onOpenChange={(open) => { if (!open) onClose(); }}>
      <DialogContent className="max-w-xl">
        <DialogHeader>
          <DialogTitle>{t("dialogs.changeWhereTheLab")}</DialogTitle>
          <DialogDescription>{t("dialogs.systemImagesAndMachine")}</DialogDescription>
        </DialogHeader>
        <form className="space-y-3" onSubmit={(event) => void submit(event)}>
          <div className="grid gap-2 sm:grid-cols-2">
            {state.drives.map((drive) => {
              const selected = chosenDrive === drive.root.slice(0, 2).toUpperCase();
              return (
                <PlainButton key={drive.root} type="button" onClick={() => setPath(drive.root.slice(0, 2).toUpperCase() === currentDrive ? state.dataRoot : suggested(drive))}
                  className={cn("rounded-lg border bg-card p-3 text-left text-sm transition-colors hover:bg-muted", selected && "border-primary ring-1 ring-primary")}>
                  <span className="flex items-center gap-1.5 font-medium"><HardDrive className="h-4 w-4" />{drive.root.slice(0, 2)} {drive.label}</span>
                  <span className="mt-1 block text-xs text-muted-foreground">{t("dialogs.freeOf", { free: gb(drive.freeMb), total: gb(drive.totalMb) })}</span>
                  <span className="mt-1.5 block h-1 overflow-hidden rounded-full bg-muted"><span className="block h-full rounded-full bg-primary" style={{ width: `${Math.min(100, Math.round(100 * (1 - drive.freeMb / Math.max(1, drive.totalMb))))}%` }} /></span>
                </PlainButton>
              );
            })}
          </div>
          <label className="block space-y-1 text-sm"><span className="text-muted-foreground">{t("dialogs.folderAnyFolderOn")}</span>
            <Input className="h-9 w-full rounded-lg border border-input bg-background px-2.5 font-mono text-sm" value={path} onChange={(event) => setPath(event.target.value)} spellCheck={false} required /></label>
          <p className="text-xs text-muted-foreground">{t("dialogs.nowAboutMovingTo", { root: state.root, used: gb(usedMb) })}</p>
          {running.length > 0 && <p className="flex items-center gap-1.5 text-xs text-warning"><AlertTriangle className="h-3.5 w-3.5" />{t("dialogs.shutTheseMachinesDown", { names: running.map((machine) => machine.name).join(", ") })}</p>}
          {error && <p className="rounded-lg border border-destructive/30 bg-destructive/5 p-2 text-sm text-destructive">{error}</p>}
          <div className="flex justify-end gap-2 pt-1">
            <Button type="button" variant="outline" onClick={onClose}>{t("dialogs.cancel")}</Button>
            <Button type="submit" disabled={submitting || running.length > 0 || !path.trim()}>{submitting && <Loader2 className="h-4 w-4 animate-spin" />}{t("dialogs.moveHere")}</Button>
          </div>
        </form>
      </DialogContent>
    </Dialog>
  );
}

// CloneDialog copies a stopped machine into a new one with its own identity.
export function CloneDialog({ machine, names, onClose, onChanged }: { machine: LabMachine; names: string[]; onClose: () => void; onChanged: () => void }) {
  const { t, tx } = useI18n();
  let suggestion = `${machine.name}-2`;
  for (let index = 3; names.includes(suggestion); index++) suggestion = `${machine.name}-${index}`;
  const [name, setName] = useState(suggestion.slice(0, 31));
  const [agent, setAgent] = useState(machine.agent);
  const [start, setStart] = useState(true);
  const [working, setWorking] = useState(false);
  const [error, setError] = useState("");
  const field = "h-9 w-full rounded-lg border border-input bg-background px-2.5 text-sm";
  const submit = async (event: FormEvent) => {
    event.preventDefault();
    setWorking(true);
    setError("");
    try {
      const agentCommand = agent ? await agentInstallCommand() : "";
      await lab(`vms/${machine.id}/clone`, { method: "POST", body: JSON.stringify({ name: name.trim(), agentCommand, start: start || agent }) });
      onChanged();
      onClose();
    } catch (failure) {
      setError(labErrorText(failure instanceof Error ? failure.message : String(failure), tx));
    } finally {
      setWorking(false);
    }
  };
  return (
    <Dialog open onOpenChange={(open) => { if (!open) onClose(); }}>
      <DialogContent className="max-w-lg">
        <DialogHeader>
          <DialogTitle>{t("dialogs.clone", { name: machine.name })}</DialogTitle>
          <DialogDescription>{t("dialogs.copiesThisMachineS")}</DialogDescription>
        </DialogHeader>
        <form className="space-y-3" onSubmit={(event) => void submit(event)}>
          <label className="block space-y-1 text-sm"><span className="text-muted-foreground">{t("dialogs.newNameAlsoThe")}</span>
            <Input className={`w-auto ${cn(field, "font-mono")}`} value={name} onChange={(event) => setName(event.target.value)} pattern="[a-z][a-z0-9-]{1,30}" required /></label>
          <label className="flex items-center gap-2 text-sm"><Checkbox checked={agent} onChange={(event) => setAgent(event.target.checked)} />{t("dialogs.installThePanelAgent")}</label>
          <label className="flex items-center gap-2 text-sm"><Checkbox checked={start || agent} disabled={agent} onChange={(event) => setStart(event.target.checked)} />{t("dialogs.startItWhenDone")}</label>
          {error && <p className="rounded-lg border border-destructive/30 bg-destructive/5 p-2 text-sm text-destructive">{error}</p>}
          <div className="flex justify-end gap-2 pt-1">
            <Button type="button" variant="outline" onClick={onClose}>{t("dialogs.cancel")}</Button>
            <Button type="submit" disabled={working}>{working && <Loader2 className="h-4 w-4 animate-spin" />}{t("dialogs.clone2")}</Button>
          </div>
        </form>
      </DialogContent>
    </Dialog>
  );
}

type LabExportFile = { path: string; name: string; sizeMb: number; modTime: string };

// ImportDialog makes a machine from an exported zip, or around a disk made by
// VMware, Hyper-V, VirtualBox or KVM.
export function ImportDialog({ images, names, onClose, onChanged }: { images: LabImage[]; names: string[]; onClose: () => void; onChanged: () => void }) {
  const { t, tx } = useI18n();
  const [files, setFiles] = useState<LabExportFile[]>([]);
  const [path, setPath] = useState("");
  const [name, setName] = useState("");
  const [newIdentity, setNewIdentity] = useState(false);
  const [agent, setAgent] = useState(true);
  const [start, setStart] = useState(true);
  const [imageId, setImageId] = useState(images[0]?.id || "ubuntu-24.04");
  const [cpus, setCpus] = useState(2);
  const [memoryMb, setMemoryMb] = useState(2048);
  const [labNetwork, setLabNetwork] = useState(false);
  const [working, setWorking] = useState(false);
  const [error, setError] = useState("");
  const field = "h-9 w-full rounded-lg border border-input bg-background px-2.5 text-sm";
  const foreign = /\.(vmdk|vhdx?|vdi|qcow2|img|raw|ova)"?\s*$/i.test(path.trim());
  const choose = (file: LabExportFile) => {
    setPath(file.path);
    const taken = names.includes(file.name);
    setName(taken ? `${file.name}-2`.slice(0, 31) : file.name);
    setNewIdentity(taken);
  };
  useEffect(() => {
    void lab<{ files: LabExportFile[] }>("imports").then((answer) => {
      setFiles(answer.files || []);
      const first = answer.files?.[0];
      if (first) choose(first);
    }, () => undefined);
    // eslint-disable-next-line react-hooks/exhaustive-deps
  }, []);
  const submit = async (event: FormEvent) => {
    event.preventDefault();
    setWorking(true);
    setError("");
    try {
      const agentCommand = (foreign || newIdentity) && agent ? await agentInstallCommand() : "";
      const disk = foreign ? { imageId, cpus, memoryMb, labNetwork } : {};
      await lab("imports", { method: "POST", body: JSON.stringify({ path: path.trim(), name: name.trim(), newIdentity: foreign || newIdentity, agentCommand, start: start || Boolean(agentCommand), ...disk }) });
      onChanged();
      onClose();
    } catch (failure) {
      setError(labErrorText(failure instanceof Error ? failure.message : String(failure), tx));
    } finally {
      setWorking(false);
    }
  };
  return (
    <Dialog open onOpenChange={(open) => { if (!open) onClose(); }}>
      <DialogContent className="max-w-xl">
        <DialogHeader>
          <DialogTitle>{t("dialogs.importAMachine")}</DialogTitle>
          <DialogDescription>{t("dialogs.importsAMachineFile")}</DialogDescription>
        </DialogHeader>
        <form className="space-y-3" onSubmit={(event) => void submit(event)}>
          {files.length > 0 && (
            <div className="space-y-1 text-sm">
              <span className="text-muted-foreground">{t("dialogs.foundInDownloadsAnd")}</span>
              <div className="max-h-36 space-y-1 overflow-auto">
                {files.map((file) => (
                  <PlainButton type="button" key={file.path} onClick={() => choose(file)} className={cn("flex w-full items-center justify-between gap-2 rounded-lg border px-2.5 py-1.5 text-left text-xs", file.path === path ? "border-primary bg-primary/5" : "hover:bg-muted")}>
                    <span className="min-w-0 truncate font-mono">{file.path}</span><span className="num shrink-0 text-muted-foreground">{file.name} · {gb(file.sizeMb)}</span>
                  </PlainButton>
                ))}
              </div>
            </div>
          )}
          <label className="block space-y-1 text-sm"><span className="text-muted-foreground">{t("dialogs.fullPathOfThe")}</span>
            <Input className={`w-auto ${cn(field, "font-mono")}`} value={path} onChange={(event) => setPath(event.target.value)} placeholder="D:\Downloads\ServerPanel-VM-web.zip" required /></label>
          <label className="block space-y-1 text-sm"><span className="text-muted-foreground">{foreign ? t("dialogs.nameEmptyUsesThe") : t("dialogs.nameEmptyKeepsThe")}</span>
            <Input className={`w-auto ${cn(field, "font-mono")}`} value={name} onChange={(event) => setName(event.target.value)} pattern="[a-z][a-z0-9-]{1,30}" /></label>
          {foreign && (
            <>
              <div className="grid grid-cols-3 gap-2">
                <label className="space-y-1 text-sm"><span className="text-muted-foreground">{t("dialogs.systemOnTheDisk")}</span>
                  <Select className={`w-auto ${field}`} value={imageId} onChange={(event) => setImageId(event.target.value)}>
                    {images.map((image) => <option key={image.id} value={image.id}>{image.family === "rhel" ? t("dialogs.familyRhel", { n: image.name }) : `${image.name} ${image.version}`}</option>)}
                  </Select></label>
                <label className="space-y-1 text-sm"><span className="text-muted-foreground">CPU</span>
                  <Input className={`w-auto ${field}`} type="number" min={1} value={cpus} onChange={(event) => setCpus(Number(event.target.value))} required /></label>
                <label className="space-y-1 text-sm"><span className="text-muted-foreground">{t("dialogs.memoryMb")}</span>
                  <Input className={`w-auto ${field}`} type="number" min={512} step={256} value={memoryMb} onChange={(event) => setMemoryMb(Number(event.target.value))} required /></label>
              </div>
              <p className="rounded-lg border bg-muted/40 p-2 text-xs text-muted-foreground">{t("dialogs.theDiskIsConverted")}</p>
              <label className="flex items-center gap-2 text-sm"><Checkbox checked={agent} onChange={(event) => setAgent(event.target.checked)} />{t("dialogs.installThePanelAgent2")}</label>
              <label className="flex items-center gap-2 text-sm"><Checkbox checked={labNetwork} onChange={(event) => setLabNetwork(event.target.checked)} />{t("dialogs.joinTheLabNetwork")}</label>
            </>
          )}
          {!foreign && <div className="space-y-1.5 text-sm">
            <label className="flex items-start gap-2"><Radio className="mt-1" checked={!newIdentity} onChange={() => setNewIdentity(false)} /><span>{t("dialogs.movedHereTheSame")}</span></label>
            <label className="flex items-start gap-2"><Radio className="mt-1" checked={newIdentity} onChange={() => setNewIdentity(true)} /><span>{t("dialogs.asANewMachine")}</span></label>
          </div>}
          {!foreign && newIdentity && <label className="flex items-center gap-2 text-sm"><Checkbox checked={agent} onChange={(event) => setAgent(event.target.checked)} />{t("dialogs.installThePanelAgent")}</label>}
          <label className="flex items-center gap-2 text-sm"><Checkbox checked={start || ((foreign || newIdentity) && agent)} disabled={(foreign || newIdentity) && agent} onChange={(event) => setStart(event.target.checked)} />{t("dialogs.startItWhenDone")}</label>
          {error && <p className="rounded-lg border border-destructive/30 bg-destructive/5 p-2 text-sm text-destructive">{error}</p>}
          <div className="flex justify-end gap-2 pt-1">
            <Button type="button" variant="outline" onClick={onClose}>{t("dialogs.cancel")}</Button>
            <Button type="submit" disabled={working || !path.trim()}>{working && <Loader2 className="h-4 w-4 animate-spin" />}{t("dialogs.import")}</Button>
          </div>
        </form>
      </DialogContent>
    </Dialog>
  );
}

// GroupDialog puts one or more machines in a group (or takes them out).
export function GroupDialog({ machines, groups, onClose, onChanged }: { machines: LabMachine[]; groups: string[]; onClose: () => void; onChanged: () => void }) {
  const { t, tx } = useI18n();
  const shared = machines.every((machine) => (machine.group || "") === (machines[0]?.group || "")) ? machines[0]?.group || "" : "";
  const [group, setGroup] = useState(shared);
  const [working, setWorking] = useState(false);
  const [error, setError] = useState("");
  const save = async (event: FormEvent) => {
    event.preventDefault();
    setWorking(true);
    setError("");
    try {
      for (const machine of machines) await lab(`vms/${machine.id}/config`, { method: "POST", body: JSON.stringify({ group: group.trim() }) });
      onChanged();
      onClose();
    } catch (failure) {
      setError(labErrorText(failure instanceof Error ? failure.message : String(failure), tx));
      onChanged();
    } finally {
      setWorking(false);
    }
  };
  return (
    <Dialog open onOpenChange={(open) => { if (!open) onClose(); }}>
      <DialogContent className="max-w-md">
        <DialogHeader>
          <DialogTitle>{t("dialogs.setGroup")}</DialogTitle>
          <DialogDescription>{machines.length === 1 ? machines[0].name : t("dialogs.machines", { n: machines.length, names: machines.map((machine) => machine.name).join(listSep()) })}</DialogDescription>
        </DialogHeader>
        <form className="space-y-3" onSubmit={(event) => void save(event)}>
          <Input className="h-9 w-full rounded-lg border border-input bg-background px-2.5 text-sm" list="vmlab-groups" maxLength={40} value={group} autoFocus onChange={(event) => setGroup(event.target.value)} placeholder={t("dialogs.groupNameEG")} />
          <datalist id="vmlab-groups">{groups.map((item) => <option key={item} value={item} />)}</datalist>
          {groups.length > 0 && <div className="flex flex-wrap gap-1.5">{groups.map((item) => <PlainButton key={item} type="button" className={cn("rounded-full border px-2 py-0.5 text-xs", item === group ? "border-primary bg-primary/10" : "hover:bg-muted")} onClick={() => setGroup(item)}>{item}</PlainButton>)}</div>}
          {error && <p className="rounded-lg border border-destructive/30 bg-destructive/5 p-2 text-sm text-destructive">{error}</p>}
          <div className="flex justify-end gap-2">
            <Button type="button" variant="outline" onClick={onClose}>{t("dialogs.cancel")}</Button>
            <Button type="submit" disabled={working}>{working && <Loader2 className="h-4 w-4 animate-spin" />}{t("dialogs.save")}</Button>
          </div>
        </form>
      </DialogContent>
    </Dialog>
  );
}

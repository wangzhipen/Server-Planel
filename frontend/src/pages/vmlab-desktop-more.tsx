import { useCallback, useEffect, useRef, useState, type FormEvent } from "react";
import { AlertTriangle, ArrowDown, ArrowUp, ChevronUp, Download, File, FileStack, Folder, FolderPlus, HardDrive, Layers, Loader2, Pencil, Plus, RefreshCw, RotateCcw, Trash2, Upload, X } from "lucide-react";
import { Badge } from "@/components/ui/badge";
import { Button } from "@/components/ui/button";
import { Card, CardContent, CardDescription, CardHeader, CardTitle } from "@/components/ui/card";
import { Dialog, DialogContent, DialogDescription, DialogHeader, DialogTitle } from "@/components/ui/dialog";
import { Section } from "@/components/vmlab/workspace";
import { useConfirm } from "@/components/confirm-dialog";
import { useToast } from "@/components/ui/toast";
import { useI18n } from "@/i18n";
import { cn } from "@/lib/utils";
import { base, gb, lab, labErrorText, type LabFileEntry, type LabMachine, type LabState, type LabTemplate, type LabTrashItem } from "@/pages/vmlab-desktop-shared";
import { Input } from "@/components/ui/input";
import { PlainButton } from "@/components/ui/plain-button";
import { Select } from "@/components/ui/select";
import { Textarea } from "@/components/ui/textarea";

// The client lab's E2 parts: templates, data disks, files, the recycle bin,
// the start order and the resource overview.

type Tx = (zh: string, en: string, values?: Record<string, string | number>) => string;
const messageOf = (failure: unknown) => (failure instanceof Error ? failure.message : String(failure));
const field = "h-8 rounded-lg border border-input bg-background px-2 text-sm";

function bytes(size: number) {
  if (size >= 1 << 30) return `${(size / (1 << 30)).toFixed(1)} GB`;
  if (size >= 1 << 20) return `${(size / (1 << 20)).toFixed(1)} MB`;
  if (size >= 1 << 10) return `${(size / (1 << 10)).toFixed(0)} KB`;
  return `${size} B`;
}

// useAct runs one change at a time and says when it failed.
function useAct(failedTitle: string, after?: () => void) {
  const { tx } = useI18n();
  const { toast } = useToast();
  const [working, setWorking] = useState("");
  const act = async (key: string, work: () => Promise<unknown>, done?: string) => {
    setWorking(key);
    try {
      await work();
      if (done) toast(done, "");
      return true;
    } catch (failure) {
      toast(failedTitle, labErrorText(messageOf(failure), tx));
      return false;
    } finally {
      setWorking("");
      after?.();
    }
  };
  return { working, act };
}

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
                    title={template.users.length ? tx("这些虚拟机是用它建的：{names}。先删除它们并清空回收站。", "Machines made from it: {names}. Delete them and empty the recycle bin first.", { names: template.users.join("、") }) : tx("删除模板", "Delete template")}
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

// ---------------------------------------------------------------- data disks

export function DisksPanel({ machine, onChanged }: { machine: LabMachine; onChanged: () => void }) {
  const { tx } = useI18n();
  const [confirm, confirmDialog] = useConfirm();
  const { working, act } = useAct(tx("磁盘没有改成", "The disk was not changed"), onChanged);
  const [size, setSize] = useState("20");
  const [mounting, setMounting] = useState<number | null>(null);
  const [mount, setMount] = useState("");
  const [growing, setGrowing] = useState<number | null>(null);
  const [grow, setGrow] = useState("");
  const disks = machine.disks || [];
  const stopped = machine.status === "stopped";
  const running = machine.status === "running";
  const busy = machine.busy || working !== "";
  const remove = async (id: number) => {
    if (!await confirm(tx("移除数据盘 sp-data-{n}？盘上的数据会一起删除，无法恢复；快照里也不再保留它。", "Remove data disk sp-data-{n}? Its data is deleted and cannot be recovered; snapshots no longer keep it either.", { n: id }), { destructive: true, confirmLabel: tx("移除", "Remove"), requireText: `sp-data-${id}` })) return;
    void act(`remove:${id}`, () => lab(`vms/${machine.id}/disks/${id}`, { method: "DELETE" }), tx("数据盘已移除", "Data disk removed"));
  };
  return (
    <div className="space-y-3">
      {confirmDialog}
      <Section title={tx("系统盘", "System disk")}>
        <p className="text-sm"><span className="num">{machine.diskGb} GB</span> <span className="text-muted-foreground">· {tx("已占用 {u}", "{u} used", { u: gb(machine.diskMb) })} · /dev/vda</span></p>
        <p className="mt-1 text-xs text-muted-foreground">{tx("在「设置」里扩容系统盘。", "Grow it under Settings.")}</p>
      </Section>
      <Section title={tx("数据盘", "Data disks")}>
        <p className="mb-2 text-xs text-muted-foreground">{tx("数据盘和系统盘分开，适合放数据库、Docker 数据等：按需占用空间，快照、克隆和导出都会带上它们。关机时添加或移除；添加后开机，点「格式化并挂载」即可使用。", "Kept apart from the system disk, for databases, Docker data and the like: space is used as written, and snapshots, clones and exports include them. Add or remove them while the machine is off; then start it and press Format and mount.")}</p>
        {disks.length === 0 && <p className="text-sm text-muted-foreground">{tx("还没有数据盘。", "No data disks yet.")}</p>}
        <div className="space-y-2">
          {disks.map((disk) => (
            <div key={disk.id} className="rounded-lg border p-2 text-sm">
              <div className="flex flex-wrap items-center gap-2">
                <HardDrive className="h-4 w-4 text-muted-foreground" />
                <span className="font-medium">sp-data-{disk.id}</span>
                <span className="num text-muted-foreground">{disk.sizeGb} GB · {tx("已占用 {u}", "{u} used", { u: gb(disk.usedMb) })}</span>
                {disk.mount ? <Badge variant="secondary">{tx("挂载在 {m}", "at {m}", { m: disk.mount })}</Badge> : <Badge variant="outline">{tx("未挂载", "Not mounted")}</Badge>}
                <span className="ml-auto flex flex-wrap gap-1">
                  {!disk.mount && <Button size="sm" variant="outline" className="h-7" disabled={busy || !running} title={running ? undefined : tx("先开机", "Start it first")} onClick={() => { setMounting(disk.id); setMount(`/data${disk.id === 1 ? "" : disk.id}`); }}>{tx("格式化并挂载", "Format and mount")}</Button>}
                  <Button size="sm" variant="ghost" className="h-7" disabled={busy} onClick={() => { setGrowing(disk.id); setGrow(String(disk.sizeGb + 10)); }}>{tx("扩容", "Grow")}</Button>
                  <Button size="sm" variant="ghost" className="h-7 text-destructive" disabled={busy || !stopped} title={stopped ? undefined : tx("先关机", "Shut down first")} onClick={() => void remove(disk.id)}>{tx("移除", "Remove")}</Button>
                </span>
              </div>
              <p className="mt-1 break-all font-mono text-micro text-muted-foreground">{disk.device}</p>
              {mounting === disk.id && (
                <form className="mt-2 flex flex-wrap items-center gap-1.5 text-xs" onSubmit={(event) => { event.preventDefault(); void act(`mount:${disk.id}`, () => lab(`vms/${machine.id}/disks/${disk.id}/mount`, { method: "POST", body: JSON.stringify({ mount: mount.trim() }) }), tx("已挂载", "Mounted")).then((ok) => { if (ok) setMounting(null); }); }}>
                  <span className="text-muted-foreground">{tx("挂载到", "Mount at")}</span>
                  <Input className={`w-auto ${cn(field, "w-40 font-mono")}`} value={mount} onChange={(event) => setMount(event.target.value)} required autoFocus />
                  <Button type="submit" size="sm" className="h-7" disabled={busy}>{working === `mount:${disk.id}` && <Loader2 className="h-3.5 w-3.5 animate-spin" />}{tx("格式化并挂载", "Format and mount")}</Button>
                  <Button type="button" size="sm" variant="ghost" className="h-7" onClick={() => setMounting(null)}>{tx("取消", "Cancel")}</Button>
                  <span className="basis-full text-muted-foreground">{tx("新盘格式化为 ext4；已有文件系统的盘保留数据直接挂载。开机自动挂载。", "A new disk is formatted as ext4; one with a filesystem keeps its data. It is mounted at every boot.")}</span>
                </form>
              )}
              {growing === disk.id && (
                <form className="mt-2 flex flex-wrap items-center gap-1.5 text-xs" onSubmit={(event) => { event.preventDefault(); void act(`grow:${disk.id}`, () => lab(`vms/${machine.id}/disks/${disk.id}/grow`, { method: "POST", body: JSON.stringify({ sizeGb: Number(grow) }) }), tx("已扩容", "Grown")).then((ok) => { if (ok) setGrowing(null); }); }}>
                  <span className="text-muted-foreground">{tx("新大小 GB", "New size GB")}</span>
                  <Input className={`w-auto ${cn(field, "w-24")}`} type="number" min={disk.sizeGb + 1} max={2048} value={grow} onChange={(event) => setGrow(event.target.value)} required autoFocus />
                  <Button type="submit" size="sm" className="h-7" disabled={busy}>{tx("扩容", "Grow")}</Button>
                  <Button type="button" size="sm" variant="ghost" className="h-7" onClick={() => setGrowing(null)}>{tx("取消", "Cancel")}</Button>
                  <span className="basis-full text-muted-foreground">{tx("只能扩大。运行中扩容时，已挂载的文件系统会一起扩大。", "It only grows. While running, a mounted filesystem grows with it.")}</span>
                </form>
              )}
            </div>
          ))}
        </div>
        <form className="mt-3 flex flex-wrap items-center gap-1.5 text-xs" onSubmit={(event) => { event.preventDefault(); void act("add", () => lab(`vms/${machine.id}/disks`, { method: "POST", body: JSON.stringify({ sizeGb: Number(size) }) }), tx("已添加数据盘", "Data disk added")); }}>
          <span className="text-muted-foreground">{tx("新数据盘", "New data disk")}</span>
          <Input className={`w-auto ${cn(field, "w-20")}`} type="number" min={1} max={2048} value={size} onChange={(event) => setSize(event.target.value)} required />
          <span className="text-muted-foreground">GB</span>
          <Button type="submit" size="sm" className="h-7" disabled={busy || !stopped || disks.length >= 8}>{working === "add" ? <Loader2 className="h-3.5 w-3.5 animate-spin" /> : <Plus className="h-3.5 w-3.5" />}{tx("添加", "Add")}</Button>
          {!stopped && <span className="text-muted-foreground">{tx("关机后才能添加", "Shut it down to add one")}</span>}
        </form>
      </Section>
    </div>
  );
}

// ---------------------------------------------------------------- files

type Upload = { name: string; loaded: number; total: number };

export function FilesPanel({ machine, onChanged }: { machine: LabMachine; onChanged: () => void }) {
  const { tx } = useI18n();
  const { toast } = useToast();
  const [confirm, confirmDialog] = useConfirm();
  const running = machine.status === "running";
  const [path, setPath] = useState("");
  const [typed, setTyped] = useState("");
  const [entries, setEntries] = useState<LabFileEntry[] | null>(null);
  const [error, setError] = useState("");
  const [uploads, setUploads] = useState<Upload[]>([]);
  const [folder, setFolder] = useState<string | null>(null);
  const picker = useRef<HTMLInputElement>(null);
  const { working, act } = useAct(tx("没有完成", "Did not finish"));
  const load = useCallback(async (where: string) => {
    setError("");
    try {
      const answer = await lab<{ path: string; entries: LabFileEntry[] }>(`vms/${machine.id}/files?path=${encodeURIComponent(where)}`);
      setPath(answer.path);
      setTyped(answer.path);
      setEntries(answer.entries);
    } catch (failure) {
      setError(labErrorText(messageOf(failure), tx));
      setEntries([]);
    }
  }, [machine.id, tx]);
  useEffect(() => {
    if (running) void load("");
    else { setEntries(null); setPath(""); }
  }, [running, load]);
  const join = (name: string) => (path === "/" ? `/${name}` : `${path}/${name}`);
  const parent = path.replace(/\/[^/]+$/, "") || "/";

  const upload = async (files: FileList | null) => {
    if (!files?.length) return;
    const dir = path;
    const list = Array.from(files);
    setUploads(list.map((file) => ({ name: file.name, loaded: 0, total: file.size })));
    const failed: string[] = [];
    for (const [index, file] of list.entries()) {
      try {
        await new Promise<void>((resolve, reject) => {
          const request = new XMLHttpRequest();
          request.open("POST", `${base}vms/${machine.id}/files?dir=${encodeURIComponent(dir)}&name=${encodeURIComponent(file.name)}`);
          request.setRequestHeader("Content-Type", "application/octet-stream");
          request.upload.onprogress = (event) => setUploads((current) => current.map((item, at) => (at === index ? { ...item, loaded: event.loaded } : item)));
          request.onload = () => {
            if (request.status >= 200 && request.status < 300) resolve();
            else {
              let message = `HTTP ${request.status}`;
              try { message = JSON.parse(request.responseText).error || message; } catch { /* keep */ }
              reject(new Error(message));
            }
          };
          request.onerror = () => reject(new Error("the upload did not finish"));
          request.send(file);
        });
      } catch (failure) {
        failed.push(`${file.name}: ${labErrorText(messageOf(failure), tx)}`);
      }
    }
    setUploads([]);
    if (picker.current) picker.current.value = "";
    if (failed.length) toast(tx("{n} 个文件没有上传", "{n} files were not uploaded", { n: failed.length }), failed.join("\n"));
    else toast(tx("已上传 {n} 个文件", "{n} files uploaded", { n: list.length }), dir);
    void load(dir);
    onChanged();
  };
  const download = (entry: LabFileEntry) => void act(`download:${entry.name}`, () => lab<{ path: string }>(`vms/${machine.id}/files/download`, { method: "POST", body: JSON.stringify({ path: join(entry.name) }) })
    .then((answer) => toast(tx("正在下载", "Downloading"), tx("保存到 {p}，完成后会打开所在文件夹", "Saving to {p}; its folder opens when done", { p: answer.path }))));
  const remove = async (entry: LabFileEntry) => {
    if (!await confirm(entry.dir ? tx("删除空文件夹 {p}？", "Delete the empty folder {p}?", { p: join(entry.name) }) : tx("删除虚拟机里的文件 {p}？无法恢复。", "Delete {p} inside the machine? It cannot be recovered.", { p: join(entry.name) }), { destructive: true, confirmLabel: tx("删除", "Delete") })) return;
    if (await act(`remove:${entry.name}`, () => lab(`vms/${machine.id}/files/remove`, { method: "POST", body: JSON.stringify({ path: join(entry.name) }) }))) { void load(path); onChanged(); }
  };
  const makeFolder = async (event: FormEvent) => {
    event.preventDefault();
    if (!folder?.trim()) return;
    const target = join(folder.trim());
    if (await act("folder", () => lab(`vms/${machine.id}/files/folder`, { method: "POST", body: JSON.stringify({ path: target }) }))) { setFolder(null); void load(path); }
  };

  if (!running) return <Section><p className="text-sm text-muted-foreground">{tx("开机后可以在这里浏览虚拟机里的文件、上传和下载（通过 SSH 传输）。", "Start the machine to browse its files and upload or download them here (over SSH).")}</p></Section>;
  return (
    <Section>
      {confirmDialog}
      <div className="flex flex-wrap items-center gap-1.5">
        <Button size="icon" variant="outline" className="h-8 w-8" title={tx("上一级", "Up")} aria-label={tx("上一级", "Up")} disabled={path === "/" || !path} onClick={() => void load(parent)}><ChevronUp className="h-4 w-4" /></Button>
        <form className="min-w-[10rem] flex-1" onSubmit={(event) => { event.preventDefault(); void load(typed.trim()); }}>
          <Input className={`w-auto ${cn(field, "w-full font-mono")}`} value={typed} onChange={(event) => setTyped(event.target.value)} aria-label={tx("路径", "Path")} spellCheck={false} />
        </form>
        <Button size="icon" variant="ghost" className="h-8 w-8" title={tx("刷新", "Refresh")} aria-label={tx("刷新", "Refresh")} onClick={() => void load(path)}><RefreshCw className="h-4 w-4" /></Button>
        <Button size="sm" variant="outline" className="h-8" onClick={() => setFolder("")}><FolderPlus className="h-4 w-4" />{tx("新建文件夹", "New folder")}</Button>
        <Button size="sm" className="h-8" disabled={uploads.length > 0} onClick={() => picker.current?.click()}><Upload className="h-4 w-4" />{tx("上传", "Upload")}</Button>
        <Input ref={picker} type="file" multiple className="hidden" onChange={(event) => void upload(event.target.files)} />
      </div>
      {folder !== null && (
        <form className="mt-2 flex flex-wrap items-center gap-1.5 text-xs" onSubmit={(event) => void makeFolder(event)}>
          <span className="font-mono text-muted-foreground">{path === "/" ? "/" : `${path}/`}</span>
          <Input className={`w-auto ${cn(field, "w-48")}`} value={folder} onChange={(event) => setFolder(event.target.value)} required autoFocus placeholder={tx("文件夹名称", "Folder name")} />
          <Button type="submit" size="sm" className="h-7" disabled={working === "folder"}>{tx("创建", "Create")}</Button>
          <Button type="button" size="sm" variant="ghost" className="h-7" onClick={() => setFolder(null)}>{tx("取消", "Cancel")}</Button>
        </form>
      )}
      {uploads.length > 0 && (
        <div className="mt-2 space-y-1 rounded-lg border p-2 text-xs">
          {uploads.map((item, index) => (
            <div key={index} className="space-y-0.5">
              <div className="flex justify-between gap-2"><span className="truncate">{item.name}</span><span className="num shrink-0 text-muted-foreground">{bytes(item.loaded)} / {bytes(item.total)}</span></div>
              <div className="h-1 rounded-full bg-muted"><div className="h-1 rounded-full bg-primary" style={{ width: `${item.total ? Math.min(100, (item.loaded / item.total) * 100) : 100}%` }} /></div>
            </div>
          ))}
        </div>
      )}
      {error && <p className="mt-2 text-sm text-destructive">{error}</p>}
      <div className="mt-2 max-h-[min(60vh,520px)] overflow-auto rounded-lg border"
        onDragOver={(event) => event.preventDefault()} onDrop={(event) => { event.preventDefault(); void upload(event.dataTransfer.files); }}>
        {entries === null ? <p className="flex items-center gap-1.5 p-3 text-sm text-muted-foreground"><Loader2 className="h-4 w-4 animate-spin" />{tx("读取中", "Loading")}</p>
          : entries.length === 0 ? <p className="p-3 text-sm text-muted-foreground">{tx("空文件夹。可以把文件拖到这里上传。", "Empty. Drop files here to upload them.")}</p>
          : (
            <table className="w-full text-sm">
              <tbody>
                {entries.map((entry) => (
                  <tr key={entry.name} className="border-b last:border-0 hover:bg-muted/40">
                    <td className="max-w-0 px-2 py-1.5">
                      {entry.dir
                        ? <PlainButton type="button" className="flex min-w-0 items-center gap-1.5 text-left hover:underline" onClick={() => void load(join(entry.name))}><Folder className="h-4 w-4 shrink-0 text-primary" /><span className="truncate">{entry.name}</span></PlainButton>
                        : <span className="flex min-w-0 items-center gap-1.5"><File className="h-4 w-4 shrink-0 text-muted-foreground" /><span className="truncate">{entry.name}</span>{entry.link && <span className="text-xs text-muted-foreground">↪</span>}</span>}
                    </td>
                    <td className="num hidden w-24 whitespace-nowrap px-2 text-right text-xs text-muted-foreground sm:table-cell">{entry.dir ? "" : bytes(entry.size)}</td>
                    <td className="num hidden w-40 whitespace-nowrap px-2 text-xs text-muted-foreground md:table-cell">{new Date(entry.modified).toLocaleString()}</td>
                    <td className="w-20 whitespace-nowrap px-1 text-right">
                      {!entry.dir && <Button size="icon" variant="ghost" className="h-7 w-7" title={tx("下载到这台电脑", "Download to this computer")} aria-label={tx("下载", "Download")} disabled={working !== ""} onClick={() => download(entry)}>{working === `download:${entry.name}` ? <Loader2 className="h-3.5 w-3.5 animate-spin" /> : <Download className="h-3.5 w-3.5" />}</Button>}
                      <Button size="icon" variant="ghost" className="h-7 w-7 text-muted-foreground hover:text-destructive" title={tx("删除", "Delete")} aria-label={tx("删除", "Delete")} disabled={working !== ""} onClick={() => void remove(entry)}><Trash2 className="h-3.5 w-3.5" /></Button>
                    </td>
                  </tr>
                ))}
              </tbody>
            </table>
          )}
      </div>
      <p className="mt-1.5 text-xs text-muted-foreground">{tx("以管理员权限读写；上传到 /home/{user} 下的文件归 {user} 所有。下载的文件保存在「下载」文件夹。单个文件最大 16 GB。", "Read and written as root; uploads under /home/{user} belong to {user}. Downloads go to the Downloads folder. A file is at most 16 GB.", { user: machine.username })}</p>
    </Section>
  );
}

// ---------------------------------------------------------------- snapshot plan

export function SnapshotPlan({ machine, onChanged }: { machine: LabMachine; onChanged: () => void }) {
  const { tx } = useI18n();
  const { working, act } = useAct(tx("设置没有保存", "The setting was not saved"), onChanged);
  const every = machine.snapshotEvery || (machine.autoSnapshots ? "daily" : "");
  const keep = machine.snapshotKeep || 3;
  const save = (nextEvery: string, nextKeep: number) => void act("plan", () => lab(`vms/${machine.id}/snapshot-plan`, { method: "POST", body: JSON.stringify({ every: nextEvery, keep: nextKeep }) }));
  return (
    <div className="flex flex-wrap items-center gap-1.5 text-xs text-muted-foreground" title={tx("运行期间按计划自动拍快照，超出数量时删除最旧的自动快照；快照占用这台电脑的硬盘", "Taken on schedule while running; the oldest automatic ones go beyond the count. Snapshots use this computer's disk")}>
      <span>{tx("自动快照", "Automatic")}</span>
      <Select className={`w-auto ${cn(field, "h-7 text-xs")}`} value={every} disabled={working !== ""} onChange={(event) => save(event.target.value, keep)}>
        <option value="">{tx("关闭", "Off")}</option>
        <option value="daily">{tx("每天", "Daily")}</option>
        <option value="weekly">{tx("每周", "Weekly")}</option>
      </Select>
      {every && <>
        <span>{tx("保留", "keep")}</span>
        <Select className={`w-auto ${cn(field, "h-7 text-xs")}`} value={keep} disabled={working !== ""} onChange={(event) => save(every, Number(event.target.value))}>
          {Array.from({ length: 10 }, (_, index) => index + 1).map((value) => <option key={value} value={value}>{value}</option>)}
        </Select>
        <span>{tx("个", "")}</span>
      </>}
      {working && <Loader2 className="h-3.5 w-3.5 animate-spin" />}
    </div>
  );
}

// ---------------------------------------------------------------- recycle bin

export function TrashCard({ trash, onChanged, onRestored }: { trash: LabTrashItem[]; onChanged: () => void; onRestored: (id: string) => void }) {
  const { tx } = useI18n();
  const [confirm, confirmDialog] = useConfirm();
  const { working, act } = useAct(tx("回收站操作没有完成", "The recycle bin did not change"), onChanged);
  const restore = (item: LabTrashItem) => void act(item.id, async () => {
    const answer = await lab<{ name: string; id: string }>(`trash/${item.id}/restore`, { method: "POST" });
    onRestored(answer.id);
  }, tx("已还原「{name}」", "Restored \"{name}\"", { name: item.name }));
  const purge = async (item: LabTrashItem) => {
    if (!await confirm(tx("彻底删除「{name}」？它的硬盘和快照会删除，无法恢复。", "Delete \"{name}\" for good? Its disks and snapshots are deleted and cannot be recovered.", { name: item.name }), { destructive: true, confirmLabel: tx("彻底删除", "Delete for good"), requireText: item.name })) return;
    void act(item.id, () => lab(`trash/${item.id}`, { method: "DELETE" }), tx("已彻底删除", "Deleted for good"));
  };
  const empty = async () => {
    if (!await confirm(tx("清空回收站？{n} 台虚拟机的硬盘和快照会删除，无法恢复：{names}", "Empty the recycle bin? The disks and snapshots of {n} machines are deleted and cannot be recovered: {names}", { n: trash.length, names: trash.map((item) => item.name).join("、") }), { destructive: true, confirmLabel: tx("清空", "Empty"), requireText: String(trash.length) })) return;
    void act("empty", () => lab("trash", { method: "DELETE" }), tx("回收站已清空", "The recycle bin is empty"));
  };
  const total = trash.reduce((sum, item) => sum + item.sizeMb, 0);
  return (
    <Card>
      {confirmDialog}
      <CardHeader className="pb-3">
        <div className="flex flex-wrap items-start justify-between gap-3">
          <div>
            <CardTitle className="flex items-center gap-2"><Trash2 className="h-4 w-4" />{tx("回收站", "Recycle bin")}{trash.length > 0 && <span className="num text-sm font-normal text-muted-foreground">{trash.length} · {gb(total)}</span>}</CardTitle>
            <CardDescription>{tx("删除的虚拟机在这里保留 7 天，可以原样还原（硬盘、快照、数据盘和设置都在），到期后自动彻底删除。", "Deleted machines stay here for 7 days and can be put back as they were (disks, snapshots, data disks and settings); then they are deleted for good.")}</CardDescription>
          </div>
          {trash.length > 0 && <Button variant="outline" size="sm" disabled={working !== ""} onClick={() => void empty()}>{tx("清空回收站", "Empty")}</Button>}
        </div>
      </CardHeader>
      <CardContent>
        {trash.length === 0 ? <p className="text-sm text-muted-foreground">{tx("回收站是空的。", "The recycle bin is empty.")}</p> : (
          <div className="space-y-1.5">
            {trash.map((item) => (
              <div key={item.id} className="flex flex-wrap items-center gap-2 rounded-lg border p-2 text-sm">
                <div className="min-w-0 flex-1">
                  <p className="truncate font-medium">{item.name}{item.group && <span className="ml-1.5 text-xs font-normal text-muted-foreground">{item.group}</span>}</p>
                  <p className="truncate text-xs text-muted-foreground">{item.image} · {gb(item.sizeMb)} · {tx("{at} 删除，{left} 后彻底删除", "deleted {at}; gone in {left}", { at: new Date(item.deletedAt).toLocaleString(), left: timeLeft(item.purgeAt, tx) })}</p>
                </div>
                <Button size="sm" variant="outline" className="h-7" disabled={working !== ""} onClick={() => restore(item)}>{working === item.id ? <Loader2 className="h-3.5 w-3.5 animate-spin" /> : <RotateCcw className="h-3.5 w-3.5" />}{tx("还原", "Restore")}</Button>
                <Button size="icon" variant="ghost" className="h-7 w-7 text-muted-foreground hover:text-destructive" title={tx("彻底删除", "Delete for good")} aria-label={tx("彻底删除", "Delete for good")} disabled={working !== ""} onClick={() => void purge(item)}><X className="h-4 w-4" /></Button>
              </div>
            ))}
          </div>
        )}
      </CardContent>
    </Card>
  );
}

function timeLeft(at: string, tx: Tx) {
  const hours = Math.max(0, (new Date(at).getTime() - Date.now()) / 3600_000);
  return hours >= 24 ? tx("{n} 天", "{n} days", { n: Math.round(hours / 24) }) : tx("{n} 小时", "{n} hours", { n: Math.max(1, Math.round(hours)) });
}

// ---------------------------------------------------------------- start order

export function BootOrderCard({ machines, delay, clientAutostart, onChanged }: { machines: LabMachine[]; delay: number; clientAutostart: boolean; onChanged: () => void }) {
  const { tx } = useI18n();
  const queue = machines.filter((machine) => machine.autostart).sort((a, b) => (a.autostartOrder || 0) - (b.autostartOrder || 0) || a.createdAt.localeCompare(b.createdAt));
  const [order, setOrder] = useState(queue.map((machine) => machine.id));
  const [seconds, setSeconds] = useState(String(delay));
  const key = queue.map((machine) => machine.id).join(",");
  useEffect(() => { setOrder(key ? key.split(",") : []); }, [key]);
  useEffect(() => { setSeconds(String(delay)); }, [delay]);
  const { working, act } = useAct(tx("开机顺序没有保存", "The start order was not saved"), onChanged);
  const byId = new Map(machines.map((machine) => [machine.id, machine]));
  const dirty = order.join(",") !== key || Number(seconds) !== delay;
  const move = (index: number, step: number) => setOrder((current) => {
    const next = [...current];
    const [item] = next.splice(index, 1);
    next.splice(index + step, 0, item);
    return next;
  });
  return (
    <Card>
      <CardHeader className="pb-3">
        <CardTitle className="flex items-center gap-2"><FileStack className="h-4 w-4" />{tx("开机自启顺序", "Start order")}</CardTitle>
        <CardDescription>{tx("电脑开机、客户端启动后，勾选了「电脑开机后自动启动」的虚拟机按这个顺序依次开机，中间间隔几秒，避免同时启动把电脑卡住。数据库等被依赖的放前面。", "When the computer and the client start, machines set to start with the computer start in this order, a few seconds apart so they do not all start at once. Put what others depend on, like databases, first.")}</CardDescription>
      </CardHeader>
      <CardContent className="space-y-2">
        {!clientAutostart && <p className="flex items-center gap-1.5 text-xs text-warning"><AlertTriangle className="h-3.5 w-3.5" />{tx("客户端还没有设置随 Windows 启动，虚拟机不会自动开机。在上面的准备清单里打开。", "The client does not start with Windows yet, so machines do not start on their own. Turn it on in the checklist above.")}</p>}
        {order.length === 0 ? <p className="text-sm text-muted-foreground">{tx("还没有设置开机自启的虚拟机：在虚拟机的「设置」里勾选。", "No machine starts with the computer yet: tick it in a machine's Settings.")}</p> : (
          <ol className="space-y-1">
            {order.map((id, index) => (
              <li key={id} className="flex items-center gap-2 rounded-lg border px-2 py-1 text-sm">
                <span className="num w-5 text-center text-xs text-muted-foreground">{index + 1}</span>
                <span className="min-w-0 flex-1 truncate">{byId.get(id)?.name || id}</span>
                <Button size="icon" variant="ghost" className="h-7 w-7" disabled={index === 0} title={tx("上移", "Up")} aria-label={tx("上移", "Up")} onClick={() => move(index, -1)}><ArrowUp className="h-3.5 w-3.5" /></Button>
                <Button size="icon" variant="ghost" className="h-7 w-7" disabled={index === order.length - 1} title={tx("下移", "Down")} aria-label={tx("下移", "Down")} onClick={() => move(index, 1)}><ArrowDown className="h-3.5 w-3.5" /></Button>
              </li>
            ))}
          </ol>
        )}
        <div className="flex flex-wrap items-center gap-1.5 text-sm">
          <span className="text-muted-foreground">{tx("每台间隔", "Wait between machines")}</span>
          <Input className={`w-auto ${cn(field, "w-20")}`} type="number" min={0} max={600} value={seconds} onChange={(event) => setSeconds(event.target.value)} />
          <span className="text-muted-foreground">{tx("秒", "seconds")}</span>
          <Button size="sm" className="ml-auto h-8" disabled={!dirty || working !== ""} onClick={() => void act("order", () => lab("autostart-order", { method: "POST", body: JSON.stringify({ ids: order, delaySec: Number(seconds) }) }), tx("已保存", "Saved"))}>{working && <Loader2 className="h-3.5 w-3.5 animate-spin" />}{tx("保存", "Save")}</Button>
        </div>
      </CardContent>
    </Card>
  );
}

// ---------------------------------------------------------------- resource overview

export function ResourceDialog({ state, onClose, onMove }: { state: LabState; onClose: () => void; onMove: () => void }) {
  const { tx } = useI18n();
  const { engine, machines } = state;
  const running = machines.filter((machine) => machine.status !== "stopped");
  const sum = (list: LabMachine[], pick: (machine: LabMachine) => number) => list.reduce((total, machine) => total + pick(machine), 0);
  const cpuRunning = sum(running, (machine) => machine.cpus);
  const cpuAll = sum(machines, (machine) => machine.cpus);
  const memRunning = sum(running, (machine) => machine.memoryMb);
  const memAll = sum(machines, (machine) => machine.memoryMb);
  const memAutostart = sum(machines.filter((machine) => machine.autostart), (machine) => machine.memoryMb);
  const systemUsed = sum(machines, (machine) => machine.diskMb);
  const dataUsed = sum(machines, (machine) => (machine.disks || []).reduce((total, disk) => total + disk.usedMb, 0));
  const imagesUsed = state.images.filter((image) => image.cached).reduce((total, image) => total + Math.round((image.bytes || 0) / 1048576), 0);
  const templatesUsed = (state.templates || []).reduce((total, template) => total + template.sizeMb, 0);
  const trashUsed = (state.trash || []).reduce((total, item) => total + item.sizeMb, 0);
  const used = systemUsed + dataUsed + imagesUsed + templatesUsed + trashUsed;
  const provisioned = sum(machines, (machine) => (machine.diskGb + (machine.disks || []).reduce((total, disk) => total + disk.sizeGb, 0)) * 1024);
  const canGrow = provisioned - systemUsed - dataUsed;
  const reserve = Math.min(4096, Math.round(engine.memoryMb * 0.2));
  const warnings: string[] = [];
  if (cpuRunning > engine.cpus) warnings.push(tx("运行中的虚拟机共分到 {a} 个 CPU，超过这台电脑的 {b} 个逻辑处理器：可以运行，但同时忙时都会变慢。", "Running machines have {a} CPUs, more than this computer's {b}: they run, but slow down when all are busy.", { a: cpuRunning, b: engine.cpus }));
  if (memRunning > engine.memoryMb - reserve) warnings.push(tx("运行中的虚拟机共分到 {a} 内存，这台电脑一共 {b}，给 Windows 留的不够：电脑会变卡，新开机可能失败。", "Running machines have {a} of memory; this computer has {b}, too little is left for Windows: it slows down and starting more may fail.", { a: gb(memRunning), b: gb(engine.memoryMb) }));
  if (memAutostart > engine.memoryMb - reserve) warnings.push(tx("开机自启的虚拟机共需 {a} 内存，电脑开机后它们无法全部启动。", "Machines that start with the computer need {a} of memory together; they cannot all start.", { a: gb(memAutostart) }));
  if (engine.diskFreeMb && canGrow > engine.diskFreeMb) warnings.push(tx("虚拟硬盘按需占用：全部写满还需要 {a}，而存放位置只剩 {b}。磁盘写满时虚拟机会被暂停。", "Disks take space as they are written: filling them all needs {a} more, and only {b} is free. A full disk pauses the machines.", { a: gb(canGrow), b: gb(engine.diskFreeMb) }));
  const rows: [string, number, number, string][] = [
    ["CPU", cpuRunning, engine.cpus, tx("运行中 {a} / {b} 个逻辑处理器 · 全部虚拟机共 {c}", "{a} running of {b} · {c} across all machines", { a: cpuRunning, b: engine.cpus, c: cpuAll })],
    [tx("内存", "Memory"), memRunning, engine.memoryMb, tx("运行中分到 {a} / 这台电脑 {b} · 全部虚拟机共 {c} · 当前可用 {d}", "{a} given to running machines of {b} · {c} across all · {d} free now", { a: gb(memRunning), b: gb(engine.memoryMb), c: gb(memAll), d: gb(engine.freeMb) })],
  ];
  const parts: [string, number][] = [
    [tx("系统盘", "System disks"), systemUsed], [tx("数据盘", "Data disks"), dataUsed], [tx("镜像", "Images"), imagesUsed], [tx("模板", "Templates"), templatesUsed], [tx("回收站", "Recycle bin"), trashUsed],
  ];
  return (
    <Dialog open onOpenChange={(open) => { if (!open) onClose(); }}>
      <DialogContent className="max-w-xl">
        <DialogHeader>
          <DialogTitle>{tx("资源总览", "Resources")}</DialogTitle>
          <DialogDescription>{tx("虚拟机分到的资源和这台电脑实际拥有的资源对比。", "What the machines are given against what this computer has.")}</DialogDescription>
        </DialogHeader>
        <div className="space-y-4">
          {warnings.length > 0 && (
            <div className="space-y-1.5 rounded-lg border border-warning/40 bg-warning/5 p-2.5 text-sm">
              {warnings.map((warning) => <p key={warning} className="flex items-start gap-1.5"><AlertTriangle className="mt-0.5 h-4 w-4 shrink-0 text-warning" />{warning}</p>)}
            </div>
          )}
          {rows.map(([label, value, total, detail]) => (
            <div key={label} className="space-y-1">
              <div className="flex items-baseline justify-between text-sm"><span className="font-medium">{label}</span><span className="num text-xs text-muted-foreground">{total ? Math.round((value / total) * 100) : 0}%</span></div>
              <div className="h-2 rounded-full bg-muted"><div className={cn("h-2 rounded-full", value > total ? "bg-destructive" : value > total * 0.8 ? "bg-warning" : "bg-primary")} style={{ width: `${Math.max(1, Math.min(100, total ? (value / total) * 100 : 0))}%` }} /></div>
              <p className="text-xs text-muted-foreground">{detail}</p>
            </div>
          ))}
          <div className="space-y-1.5">
            <div className="flex items-baseline justify-between text-sm"><span className="font-medium">{tx("硬盘", "Disk")}</span><span className="num text-xs text-muted-foreground">{tx("实验室占用 {u} · 剩余 {f}", "lab uses {u} · {f} free", { u: gb(used), f: gb(engine.diskFreeMb) })}</span></div>
            <div className="flex h-2 overflow-hidden rounded-full bg-muted">
              {parts.map(([label, value], index) => value > 0 && <div key={label} title={`${label} ${gb(value)}`} className={["bg-primary", "bg-primary/70", "bg-primary/45", "bg-success", "bg-warning"][index]} style={{ width: `${(value / Math.max(1, used + engine.diskFreeMb)) * 100}%` }} />)}
            </div>
            <div className="grid grid-cols-2 gap-x-4 gap-y-0.5 text-xs sm:grid-cols-3">
              {parts.map(([label, value], index) => <span key={label} className="flex items-center gap-1.5"><span className={cn("h-2 w-2 rounded-full", ["bg-primary", "bg-primary/70", "bg-primary/45", "bg-success", "bg-warning"][index])} />{label}<span className="num ml-auto text-muted-foreground">{gb(value)}</span></span>)}
            </div>
            <p className="text-xs text-muted-foreground">{tx("虚拟硬盘共 {p}，按需占用；位置：", "Virtual disks total {p}, used as written; kept in ", { p: gb(provisioned) })}<span className="break-all font-mono text-micro">{state.root}</span>
              <PlainButton type="button" className="ml-1 text-primary hover:underline" onClick={() => { onClose(); onMove(); }}>{tx("更换位置", "Move")}</PlainButton></p>
          </div>
          {machines.length > 0 && (
            <table className="w-full text-xs">
              <thead><tr className="text-left text-muted-foreground"><th className="py-1 font-normal">{tx("虚拟机", "Machine")}</th><th className="font-normal">CPU</th><th className="font-normal">{tx("内存", "Memory")}</th><th className="text-right font-normal">{tx("硬盘占用", "Disk used")}</th></tr></thead>
              <tbody>
                {[...machines].sort((a, b) => b.diskMb - a.diskMb).map((machine) => (
                  <tr key={machine.id} className="border-t">
                    <td className="max-w-0 truncate py-1"><span className={cn("mr-1.5 inline-block h-1.5 w-1.5 rounded-full", machine.status === "stopped" ? "bg-muted-foreground/40" : "bg-success")} />{machine.name}</td>
                    <td className="num">{machine.cpus}</td>
                    <td className="num">{gb(machine.memoryMb)}</td>
                    <td className="num text-right">{gb(machine.diskMb + (machine.disks || []).reduce((total, disk) => total + disk.usedMb, 0))}</td>
                  </tr>
                ))}
              </tbody>
            </table>
          )}
        </div>
      </DialogContent>
    </Dialog>
  );
}

// ---------------------------------------------------------------- first-boot script

export const scriptExample = "#!/bin/sh\n# runs once, as root, on the first boot\napt-get update && apt-get install -y nginx || dnf install -y nginx\nsystemctl enable --now nginx\n";

export function ScriptView({ machine }: { machine: LabMachine }) {
  const { tx } = useI18n();
  if (!machine.script) return null;
  return (
    <Section title={tx("初始化脚本", "First-boot script")}>
      <p className="mb-2 text-xs text-muted-foreground">{tx("创建时填写，首次开机时以 root 运行一次；输出在「日志 → 初始化脚本」。", "Given when it was created; it ran once as root on the first boot. Its output is under Logs → First-boot script.")}</p>
      <pre className="max-h-60 overflow-auto whitespace-pre-wrap break-all rounded-lg bg-muted/50 p-2 font-mono text-xs">{machine.script}</pre>
    </Section>
  );
}

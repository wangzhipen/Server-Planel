// A machine's disks and the files moved in and out of it.
import { Table, TableBody, TableCell, TableRow } from "@/components/ui/table";
import { useCallback, useEffect, useRef, useState, type FormEvent } from "react";
import { ChevronUp, Download, File, Folder, FolderPlus, HardDrive, Loader2, Plus, RefreshCw, Trash2, Upload } from "lucide-react";
import { Badge } from "@/components/ui/badge";
import { Button } from "@/components/ui/button";
import { Section } from "@/components/vmlab/workspace";
import { useConfirm } from "@/components/confirm-dialog";
import { useToast } from "@/components/ui/toast";
import { useI18n } from "@/i18n";
import { cn } from "@/lib/utils";
import { base, gb, lab, labErrorText, type LabFileEntry, type LabMachine } from "@/pages/vmlab-desktop-shared";
import { Input } from "@/components/ui/input";
import { PlainButton } from "@/components/ui/plain-button";
import { bytes, field, messageOf, useAct } from "@/pages/vmlab/desktop-more/shared";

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
            <Table>
              <TableBody>
                {entries.map((entry) => (
                  <TableRow key={entry.name}>
                    <TableCell className="max-w-0">
                      {entry.dir
                        ? <PlainButton type="button" className="flex min-w-0 items-center gap-1.5 text-left hover:underline" onClick={() => void load(join(entry.name))}><Folder className="h-4 w-4 shrink-0 text-primary" /><span className="truncate">{entry.name}</span></PlainButton>
                        : <span className="flex min-w-0 items-center gap-1.5"><File className="h-4 w-4 shrink-0 text-muted-foreground" /><span className="truncate">{entry.name}</span>{entry.link && <span className="text-xs text-muted-foreground">↪</span>}</span>}
                    </TableCell>
                    <TableCell className="num hidden w-24 whitespace-nowrap text-right text-xs text-muted-foreground sm:table-cell">{entry.dir ? "" : bytes(entry.size)}</TableCell>
                    <TableCell className="num hidden w-40 whitespace-nowrap text-xs text-muted-foreground md:table-cell">{new Date(entry.modified).toLocaleString()}</TableCell>
                    <TableCell className="w-20 whitespace-nowrap text-right">
                      {!entry.dir && <Button size="icon" variant="ghost" className="h-7 w-7" title={tx("下载到这台电脑", "Download to this computer")} aria-label={tx("下载", "Download")} disabled={working !== ""} onClick={() => download(entry)}>{working === `download:${entry.name}` ? <Loader2 className="h-3.5 w-3.5 animate-spin" /> : <Download className="h-3.5 w-3.5" />}</Button>}
                      <Button size="icon" variant="ghost" className="h-7 w-7 text-muted-foreground hover:text-destructive" title={tx("删除", "Delete")} aria-label={tx("删除", "Delete")} disabled={working !== ""} onClick={() => void remove(entry)}><Trash2 className="h-3.5 w-3.5" /></Button>
                    </TableCell>
                  </TableRow>
                ))}
              </TableBody>
            </Table>
          )}
      </div>
      <p className="mt-1.5 text-xs text-muted-foreground">{tx("以管理员权限读写；上传到 /home/{user} 下的文件归 {user} 所有。下载的文件保存在「下载」文件夹。单个文件最大 16 GB。", "Read and written as root; uploads under /home/{user} belong to {user}. Downloads go to the Downloads folder. A file is at most 16 GB.", { user: machine.username })}</p>
    </Section>
  );
}

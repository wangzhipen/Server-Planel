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
import "@/i18n/pages/disks-files";

// ---------------------------------------------------------------- data disks

export function DisksPanel({ machine, onChanged }: { machine: LabMachine; onChanged: () => void }) {
  const { t } = useI18n();
  const [confirm, confirmDialog] = useConfirm();
  const { working, act } = useAct(t("disksFiles.theDiskWasNot"), onChanged);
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
    if (!await confirm(t("disksFiles.removeDataDiskSp", { n: id }), { destructive: true, confirmLabel: t("disksFiles.remove"), requireText: `sp-data-${id}` })) return;
    void act(`remove:${id}`, () => lab(`vms/${machine.id}/disks/${id}`, { method: "DELETE" }), t("disksFiles.dataDiskRemoved"));
  };
  return (
    <div className="space-y-3">
      {confirmDialog}
      <Section title={t("disksFiles.systemDisk")}>
        <p className="text-sm"><span className="num">{machine.diskGb} GB</span> <span className="text-muted-foreground">· {t("disksFiles.used", { u: gb(machine.diskMb) })} · /dev/vda</span></p>
        <p className="mt-1 text-xs text-muted-foreground">{t("disksFiles.growItUnderSettings")}</p>
      </Section>
      <Section title={t("disksFiles.dataDisks")}>
        <p className="mb-2 text-xs text-muted-foreground">{t("disksFiles.keptApartFromThe")}</p>
        {disks.length === 0 && <p className="text-sm text-muted-foreground">{t("disksFiles.noDataDisksYet")}</p>}
        <div className="space-y-2">
          {disks.map((disk) => (
            <div key={disk.id} className="rounded-lg border p-2 text-sm">
              <div className="flex flex-wrap items-center gap-2">
                <HardDrive className="h-4 w-4 text-muted-foreground" />
                <span className="font-medium">sp-data-{disk.id}</span>
                <span className="num text-muted-foreground">{disk.sizeGb} GB · {t("disksFiles.used", { u: gb(disk.usedMb) })}</span>
                {disk.mount ? <Badge variant="secondary">{t("disksFiles.at", { m: disk.mount })}</Badge> : <Badge variant="outline">{t("disksFiles.notMounted")}</Badge>}
                <span className="ml-auto flex flex-wrap gap-1">
                  {!disk.mount && <Button size="sm" variant="outline" className="h-7" disabled={busy || !running} title={running ? undefined : t("disksFiles.startItFirst")} onClick={() => { setMounting(disk.id); setMount(`/data${disk.id === 1 ? "" : disk.id}`); }}>{t("disksFiles.formatAndMount")}</Button>}
                  <Button size="sm" variant="ghost" className="h-7" disabled={busy} onClick={() => { setGrowing(disk.id); setGrow(String(disk.sizeGb + 10)); }}>{t("disksFiles.grow")}</Button>
                  <Button size="sm" variant="ghost" className="h-7 text-destructive" disabled={busy || !stopped} title={stopped ? undefined : t("disksFiles.shutDownFirst")} onClick={() => void remove(disk.id)}>{t("disksFiles.remove")}</Button>
                </span>
              </div>
              <p className="mt-1 break-all font-mono text-micro text-muted-foreground">{disk.device}</p>
              {mounting === disk.id && (
                <form className="mt-2 flex flex-wrap items-center gap-1.5 text-xs" onSubmit={(event) => { event.preventDefault(); void act(`mount:${disk.id}`, () => lab(`vms/${machine.id}/disks/${disk.id}/mount`, { method: "POST", body: JSON.stringify({ mount: mount.trim() }) }), t("disksFiles.mounted")).then((ok) => { if (ok) setMounting(null); }); }}>
                  <span className="text-muted-foreground">{t("disksFiles.mountAt")}</span>
                  <Input className={`w-auto ${cn(field, "w-40 font-mono")}`} value={mount} onChange={(event) => setMount(event.target.value)} required autoFocus />
                  <Button type="submit" size="sm" className="h-7" disabled={busy}>{working === `mount:${disk.id}` && <Loader2 className="h-3.5 w-3.5 animate-spin" />}{t("disksFiles.formatAndMount")}</Button>
                  <Button type="button" size="sm" variant="ghost" className="h-7" onClick={() => setMounting(null)}>{t("disksFiles.cancel")}</Button>
                  <span className="basis-full text-muted-foreground">{t("disksFiles.aNewDiskIs")}</span>
                </form>
              )}
              {growing === disk.id && (
                <form className="mt-2 flex flex-wrap items-center gap-1.5 text-xs" onSubmit={(event) => { event.preventDefault(); void act(`grow:${disk.id}`, () => lab(`vms/${machine.id}/disks/${disk.id}/grow`, { method: "POST", body: JSON.stringify({ sizeGb: Number(grow) }) }), t("disksFiles.grown")).then((ok) => { if (ok) setGrowing(null); }); }}>
                  <span className="text-muted-foreground">{t("disksFiles.newSizeGb")}</span>
                  <Input className={`w-auto ${cn(field, "w-24")}`} type="number" min={disk.sizeGb + 1} max={2048} value={grow} onChange={(event) => setGrow(event.target.value)} required autoFocus />
                  <Button type="submit" size="sm" className="h-7" disabled={busy}>{t("disksFiles.grow")}</Button>
                  <Button type="button" size="sm" variant="ghost" className="h-7" onClick={() => setGrowing(null)}>{t("disksFiles.cancel")}</Button>
                  <span className="basis-full text-muted-foreground">{t("disksFiles.itOnlyGrowsWhile")}</span>
                </form>
              )}
            </div>
          ))}
        </div>
        <form className="mt-3 flex flex-wrap items-center gap-1.5 text-xs" onSubmit={(event) => { event.preventDefault(); void act("add", () => lab(`vms/${machine.id}/disks`, { method: "POST", body: JSON.stringify({ sizeGb: Number(size) }) }), t("disksFiles.dataDiskAdded")); }}>
          <span className="text-muted-foreground">{t("disksFiles.newDataDisk")}</span>
          <Input className={`w-auto ${cn(field, "w-20")}`} type="number" min={1} max={2048} value={size} onChange={(event) => setSize(event.target.value)} required />
          <span className="text-muted-foreground">GB</span>
          <Button type="submit" size="sm" className="h-7" disabled={busy || !stopped || disks.length >= 8}>{working === "add" ? <Loader2 className="h-3.5 w-3.5 animate-spin" /> : <Plus className="h-3.5 w-3.5" />}{t("disksFiles.add")}</Button>
          {!stopped && <span className="text-muted-foreground">{t("disksFiles.shutItDownTo")}</span>}
        </form>
      </Section>
    </div>
  );
}

// ---------------------------------------------------------------- files

type Upload = { name: string; loaded: number; total: number };

export function FilesPanel({ machine, onChanged }: { machine: LabMachine; onChanged: () => void }) {
  const { t, tx } = useI18n();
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
  const { working, act } = useAct(t("disksFiles.didNotFinish"));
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
    if (failed.length) toast(t("disksFiles.filesWereNotUploaded", { n: failed.length }), failed.join("\n"));
    else toast(t("disksFiles.filesUploaded", { n: list.length }), dir);
    void load(dir);
    onChanged();
  };
  const download = (entry: LabFileEntry) => void act(`download:${entry.name}`, () => lab<{ path: string }>(`vms/${machine.id}/files/download`, { method: "POST", body: JSON.stringify({ path: join(entry.name) }) })
    .then((answer) => toast(t("disksFiles.downloading"), t("disksFiles.savingToItsFolder", { p: answer.path }))));
  const remove = async (entry: LabFileEntry) => {
    if (!await confirm(entry.dir ? t("disksFiles.deleteTheEmptyFolder", { p: join(entry.name) }) : t("disksFiles.deleteInsideTheMachine", { p: join(entry.name) }), { destructive: true, confirmLabel: t("disksFiles.delete") })) return;
    if (await act(`remove:${entry.name}`, () => lab(`vms/${machine.id}/files/remove`, { method: "POST", body: JSON.stringify({ path: join(entry.name) }) }))) { void load(path); onChanged(); }
  };
  const makeFolder = async (event: FormEvent) => {
    event.preventDefault();
    if (!folder?.trim()) return;
    const target = join(folder.trim());
    if (await act("folder", () => lab(`vms/${machine.id}/files/folder`, { method: "POST", body: JSON.stringify({ path: target }) }))) { setFolder(null); void load(path); }
  };

  if (!running) return <Section><p className="text-sm text-muted-foreground">{t("disksFiles.startTheMachineTo")}</p></Section>;
  return (
    <Section>
      {confirmDialog}
      <div className="flex flex-wrap items-center gap-1.5">
        <Button size="icon" variant="outline" className="h-8 w-8" title={t("disksFiles.up")} aria-label={t("disksFiles.up")} disabled={path === "/" || !path} onClick={() => void load(parent)}><ChevronUp className="h-4 w-4" /></Button>
        <form className="min-w-[10rem] flex-1" onSubmit={(event) => { event.preventDefault(); void load(typed.trim()); }}>
          <Input className={`w-auto ${cn(field, "w-full font-mono")}`} value={typed} onChange={(event) => setTyped(event.target.value)} aria-label={t("disksFiles.path")} spellCheck={false} />
        </form>
        <Button size="icon" variant="ghost" className="h-8 w-8" title={t("disksFiles.refresh")} aria-label={t("disksFiles.refresh")} onClick={() => void load(path)}><RefreshCw className="h-4 w-4" /></Button>
        <Button size="sm" variant="outline" className="h-8" onClick={() => setFolder("")}><FolderPlus className="h-4 w-4" />{t("disksFiles.newFolder")}</Button>
        <Button size="sm" className="h-8" disabled={uploads.length > 0} onClick={() => picker.current?.click()}><Upload className="h-4 w-4" />{t("disksFiles.upload")}</Button>
        <Input ref={picker} type="file" multiple className="hidden" onChange={(event) => void upload(event.target.files)} />
      </div>
      {folder !== null && (
        <form className="mt-2 flex flex-wrap items-center gap-1.5 text-xs" onSubmit={(event) => void makeFolder(event)}>
          <span className="font-mono text-muted-foreground">{path === "/" ? "/" : `${path}/`}</span>
          <Input className={`w-auto ${cn(field, "w-48")}`} value={folder} onChange={(event) => setFolder(event.target.value)} required autoFocus placeholder={t("disksFiles.folderName")} />
          <Button type="submit" size="sm" className="h-7" disabled={working === "folder"}>{t("disksFiles.create")}</Button>
          <Button type="button" size="sm" variant="ghost" className="h-7" onClick={() => setFolder(null)}>{t("disksFiles.cancel")}</Button>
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
        {entries === null ? <p className="flex items-center gap-1.5 p-3 text-sm text-muted-foreground"><Loader2 className="h-4 w-4 animate-spin" />{t("disksFiles.loading")}</p>
          : entries.length === 0 ? <p className="p-3 text-sm text-muted-foreground">{t("disksFiles.emptyDropFilesHere")}</p>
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
                      {!entry.dir && <Button size="icon" variant="ghost" className="h-7 w-7" title={t("disksFiles.downloadToThisComputer")} aria-label={t("disksFiles.download")} disabled={working !== ""} onClick={() => download(entry)}>{working === `download:${entry.name}` ? <Loader2 className="h-3.5 w-3.5 animate-spin" /> : <Download className="h-3.5 w-3.5" />}</Button>}
                      <Button size="icon" variant="ghost" className="h-7 w-7 text-muted-foreground hover:text-destructive" title={t("disksFiles.delete")} aria-label={t("disksFiles.delete")} disabled={working !== ""} onClick={() => void remove(entry)}><Trash2 className="h-3.5 w-3.5" /></Button>
                    </TableCell>
                  </TableRow>
                ))}
              </TableBody>
            </Table>
          )}
      </div>
      <p className="mt-1.5 text-xs text-muted-foreground">{t("disksFiles.readAndWrittenAs", { user: machine.username })}</p>
    </Section>
  );
}

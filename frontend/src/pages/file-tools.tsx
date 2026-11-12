import { useEffect, useMemo, useState } from "react";
import { History, Loader2, RotateCcw, Search, Send, Star, Trash2 } from "lucide-react";
import { v8Api, type V8Host } from "@/api/v8";
import { Badge } from "@/components/ui/badge";
import { Button } from "@/components/ui/button";
import { Dialog, DialogBody, DialogContent, DialogDescription, DialogFooter, DialogHeader, DialogTitle } from "@/components/ui/dialog";
import { useToast } from "@/components/ui/toast";
import { errorMessage } from "@/errors";
import { localize, useI18n } from "@/i18n";
import { formatBytes, formatTimestamp } from "@/lib/formatters";
import { diffStats, foldDiff, folderLabel, lineDiff, permissionsError } from "@/lib/file-tools";
import { cn } from "@/lib/utils";
import { Checkbox } from "@/components/ui/checkbox";
import { Input } from "@/components/ui/input";
import { PlainButton } from "@/components/ui/plain-button";
import { Select } from "@/components/ui/select";

const hostPath = (hostId: string, rest: string) => `/api/v8/hosts/${encodeURIComponent(hostId)}${rest}`;

type TrashItem = { id: string; original: string; isDir: boolean; size: number; username: string; deletedAt: string };

// moveToTrash moves paths into the host's recycle bin.
export async function moveToTrash(hostId: string, paths: string[]) {
  return v8Api.call<{ moved: TrashItem[]; failed: { path: string; error: string }[] }>("POST", hostPath(hostId, "/file-trash"), { paths });
}

// keepVersion records a file's content before it is overwritten; failures
// never block the save.
export async function keepVersion(hostId: string, path: string, content: string) {
  try {
    await v8Api.call("POST", hostPath(hostId, "/file-versions"), { path, content });
  } catch {
    // History is best effort.
  }
}

export function startArchiveTask(hostId: string, request: { mode: "create" | "extract"; dir?: string; items?: string[]; name?: string; format?: string; archive?: string; target?: string }) {
  return v8Api.call<{ taskId: string }>("POST", hostPath(hostId, "/files/archive"), request);
}

export function TrashDialog({ hostId, open, onOpenChange, onRestored }: { hostId: string; open: boolean; onOpenChange: (open: boolean) => void; onRestored: (path: string) => void }) {
  const { t } = useI18n();
  const { toast } = useToast();
  const [items, setItems] = useState<TrashItem[] | null>(null);
  const [retention, setRetention] = useState(7);
  const [error, setError] = useState("");
  const [working, setWorking] = useState("");
  const [purging, setPurging] = useState<TrashItem | null>(null);
  async function load() {
    setError("");
    try {
      const response = await v8Api.call<{ items: TrashItem[]; retentionDays: number }>("GET", hostPath(hostId, "/file-trash"));
      setItems(response.items || []);
      setRetention(response.retentionDays || 7);
    } catch (value) {
      setItems([]);
      setError(errorMessage(value, t));
    }
  }
  useEffect(() => {
    if (open && hostId) { setItems(null); void load(); }
  }, [open, hostId]);
  async function restore(item: TrashItem) {
    setWorking(item.id);
    setError("");
    try {
      await v8Api.call("POST", hostPath(hostId, `/file-trash/${encodeURIComponent(item.id)}/restore`));
      toast(localize("已还原到 {path}", "Restored to {path}", { path: item.original }));
      onRestored(item.original);
      await load();
    } catch (value) {
      setError(errorMessage(value, t));
    } finally {
      setWorking("");
    }
  }
  async function purge(item: TrashItem) {
    setWorking(item.id);
    setError("");
    try {
      await v8Api.call("DELETE", hostPath(hostId, `/file-trash/${encodeURIComponent(item.id)}`));
      setPurging(null);
      await load();
    } catch (value) {
      setError(errorMessage(value, t));
    } finally {
      setWorking("");
    }
  }
  return (
    <>
      <Dialog open={open} onOpenChange={onOpenChange}>
        <DialogContent className="max-w-2xl">
          <DialogHeader>
            <DialogTitle>{localize("回收站", "Recycle bin")}</DialogTitle>
            <DialogDescription>{localize("删除的文件先放在所在磁盘的 .server-panel-trash 目录，保留 {n} 天后自动清除。还原时原位置已有同名文件会失败，不会覆盖。", "Deleted files wait in .server-panel-trash on their own disk and are removed after {n} days. Restoring never overwrites a file that took the original place.", { n: retention })}</DialogDescription>
          </DialogHeader>
          <DialogBody className="space-y-2">
            {error && <p role="alert" className="text-sm text-destructive">{error}</p>}
            {items === null ? <div className="flex justify-center py-8"><Loader2 className="h-5 w-5 animate-spin" /></div> : items.length === 0 ? <p className="py-6 text-center text-sm text-muted-foreground">{localize("回收站是空的", "The recycle bin is empty")}</p> : items.map((item) => {
              const left = Math.max(0, retention - Math.floor((Date.now() - Date.parse(item.deletedAt)) / 86_400_000));
              return (
                <div key={item.id} className="flex flex-wrap items-center gap-2 rounded-lg border px-3 py-2 text-sm">
                  <div className="min-w-0 flex-1">
                    <p className="truncate font-mono" title={item.original}>{item.original}</p>
                    <p className="text-xs text-muted-foreground">{item.isDir ? localize("文件夹", "Folder") : localize("文件", "File")} · {formatBytes(item.size)} · {formatTimestamp(item.deletedAt)}{item.username ? " · " + item.username : ""} · {localize("{n} 天后清除", "removed in {n} d", { n: left })}</p>
                  </div>
                  <Button size="sm" variant="outline" loading={working === item.id} disabled={Boolean(working)} onClick={() => void restore(item)}><RotateCcw className="h-4 w-4" />{localize("还原", "Restore")}</Button>
                  <Button size="sm" variant="ghost" disabled={Boolean(working)} onClick={() => setPurging(item)}><Trash2 className="h-4 w-4" />{localize("彻底删除", "Delete for good")}</Button>
                </div>
              );
            })}
          </DialogBody>
          <DialogFooter><Button variant="outline" onClick={() => onOpenChange(false)}>{localize("关闭", "Close")}</Button></DialogFooter>
        </DialogContent>
      </Dialog>
      <Dialog open={Boolean(purging)} onOpenChange={(value) => { if (!value && !working) setPurging(null); }}>
        <DialogContent>
          <DialogHeader>
            <DialogTitle>{localize("彻底删除？", "Delete for good?")}</DialogTitle>
            <DialogDescription>{localize("{path} 将从磁盘上删除，不能再还原。", "{path} is removed from the disk and cannot be restored.", { path: purging?.original || "" })}</DialogDescription>
          </DialogHeader>
          <DialogFooter>
            <Button variant="outline" disabled={Boolean(working)} onClick={() => setPurging(null)}>{localize("取消", "Cancel")}</Button>
            <Button variant="destructive" loading={Boolean(working)} onClick={() => purging && void purge(purging)}>{localize("彻底删除", "Delete for good")}</Button>
          </DialogFooter>
        </DialogContent>
      </Dialog>
    </>
  );
}

type GrepHit = { path: string; line: number; text: string };

export function ContentSearchDialog({ hostId, dir, open, onOpenChange, onOpenFile }: { hostId: string; dir: string; open: boolean; onOpenChange: (open: boolean) => void; onOpenFile: (path: string) => void }) {
  const { t } = useI18n();
  const [folder, setFolder] = useState(dir);
  const [query, setQuery] = useState("");
  const [ignoreCase, setIgnoreCase] = useState(true);
  const [result, setResult] = useState<{ hits: GrepHit[]; truncated: boolean } | null>(null);
  const [running, setRunning] = useState(false);
  const [error, setError] = useState("");
  useEffect(() => { if (open) { setFolder(dir); setError(""); } }, [open, dir]);
  const grouped = useMemo(() => {
    const map = new Map<string, GrepHit[]>();
    for (const hit of result?.hits || []) map.set(hit.path, [...(map.get(hit.path) || []), hit]);
    return [...map.entries()];
  }, [result]);
  async function run() {
    if (!query.trim() || !folder.trim()) return;
    setRunning(true);
    setError("");
    try {
      const response = await v8Api.call<{ hits: GrepHit[]; truncated: boolean }>("POST", hostPath(hostId, "/files/grep"), { dir: folder.trim(), query, ignoreCase });
      setResult({ hits: response.hits || [], truncated: Boolean(response.truncated) });
    } catch (value) {
      setError(errorMessage(value, t));
    } finally {
      setRunning(false);
    }
  }
  return (
    <Dialog open={open} onOpenChange={(value) => { if (!running) onOpenChange(value); }}>
      <DialogContent className="flex max-h-[min(44rem,calc(100dvh-2rem))] max-w-3xl flex-col">
        <DialogHeader>
          <DialogTitle>{localize("搜索文件内容", "Search file contents")}</DialogTitle>
          <DialogDescription>{localize("在文件夹及子文件夹的文本文件里查找固定文字（跳过二进制文件、.git 和 node_modules；每个文件最多 3 处，共 300 处）。", "Finds the exact text in files under the folder (binary files, .git and node_modules are skipped; up to 3 matches per file, 300 in all).")}</DialogDescription>
        </DialogHeader>
        <form className="grid gap-2 sm:grid-cols-[1fr_1fr_auto]" onSubmit={(event) => { event.preventDefault(); void run(); }}>
          <Input aria-label={localize("搜索的文件夹", "Folder to search")} value={folder} onChange={(event) => setFolder(event.target.value)} className="w-auto h-9 rounded-md border bg-background px-3 font-mono text-sm" />
          <Input aria-label={localize("要找的文字", "Text to find")} autoFocus value={query} onChange={(event) => setQuery(event.target.value)} placeholder={localize("例如 listen 443", "e.g. listen 443")} className="w-auto h-9 rounded-md border bg-background px-3 text-sm" />
          <Button type="submit" size="sm" loading={running} disabled={!query.trim() || !folder.trim()}><Search className="h-4 w-4" />{localize("搜索", "Search")}</Button>
        </form>
        <label className="flex items-center gap-2 text-sm"><Checkbox checked={ignoreCase} onChange={(event) => setIgnoreCase(event.target.checked)} />{localize("不区分大小写", "Ignore case")}</label>
        {error && <p role="alert" className="text-sm text-destructive">{error}</p>}
        <div className="min-h-0 flex-1 space-y-3 overflow-auto">
          {result && (result.hits.length === 0 ? <p className="py-6 text-center text-sm text-muted-foreground">{localize("没有找到", "No matches")}</p> : <p className="text-xs text-muted-foreground">{localize("{n} 处匹配，{f} 个文件{more}", "{n} matches in {f} files{more}", { n: result.hits.length, f: grouped.length, more: result.truncated ? localize("（结果已截断，请缩小范围）", " (truncated; narrow the search)") : "" })}</p>)}
          {grouped.map(([file, hits]) => (
            <div key={file} className="rounded-lg border">
              <PlainButton type="button" className="flex w-full items-center justify-between gap-2 border-b bg-muted/40 px-3 py-1.5 text-left font-mono text-xs hover:bg-muted" onClick={() => onOpenFile(file)} title={localize("打开编辑", "Open in the editor")}>
                <span className="truncate">{file}</span><Badge variant="secondary">{hits.length}</Badge>
              </PlainButton>
              <div className="divide-y">
                {hits.slice(0, 20).map((hit) => <p key={hit.line} className="flex gap-3 px-3 py-1 font-mono text-xs"><span className="w-10 shrink-0 text-right text-muted-foreground">{hit.line}</span><span className="min-w-0 break-all">{hit.text}</span></p>)}
                {hits.length > 20 && <p className="px-3 py-1 text-xs text-muted-foreground">{localize("还有 {n} 处", "{n} more", { n: hits.length - 20 })}</p>}
              </div>
            </div>
          ))}
        </div>
      </DialogContent>
    </Dialog>
  );
}

export function BulkPermissionsDialog({ hostId, paths, open, onOpenChange, onDone }: { hostId: string; paths: string[]; open: boolean; onOpenChange: (open: boolean) => void; onDone: () => void }) {
  const { t } = useI18n();
  const { toast } = useToast();
  const [mode, setMode] = useState("");
  const [owner, setOwner] = useState("");
  const [group, setGroup] = useState("");
  const [recursive, setRecursive] = useState(false);
  const [running, setRunning] = useState(false);
  const [error, setError] = useState("");
  useEffect(() => { if (open) { setMode(""); setOwner(""); setGroup(""); setRecursive(false); setError(""); } }, [open]);
  const problems: Record<string, string> = {
    empty: localize("请填写权限、所有者或用户组中的至少一项", "Enter a mode, owner or group"),
    mode: localize("权限格式不对：用 644、0755 或 u+x,g-w 这样的写法", "Use a mode like 644, 0755 or u+x,g-w"),
    owner: localize("所有者名称不合法", "The owner name is not valid"),
    group: localize("用户组名称不合法", "The group name is not valid"),
  };
  async function run() {
    const problem = permissionsError(mode, owner, group);
    if (problem) { setError(problems[problem]); return; }
    setRunning(true);
    setError("");
    try {
      await v8Api.call("POST", hostPath(hostId, "/files/permissions"), { paths, mode: mode.trim(), owner: owner.trim(), group: group.trim(), recursive });
      toast(localize("已修改 {n} 项的权限", "Permissions changed on {n} items", { n: paths.length }));
      onDone();
      onOpenChange(false);
    } catch (value) {
      setError(errorMessage(value, t));
    } finally {
      setRunning(false);
    }
  }
  return (
    <Dialog open={open} onOpenChange={(value) => { if (!running) onOpenChange(value); }}>
      <DialogContent>
        <DialogHeader>
          <DialogTitle>{localize("批量修改权限和所有者", "Change permissions and owner")}</DialogTitle>
          <DialogDescription>{localize("对所选 {n} 项执行 chmod / chown，留空的项不改。系统目录会被拒绝。", "Runs chmod / chown on the {n} selected items; empty fields are left alone. System folders are refused.", { n: paths.length })}</DialogDescription>
        </DialogHeader>
        <DialogBody className="space-y-3 text-sm">
          <div className="max-h-24 overflow-auto rounded-md bg-muted/40 p-2 font-mono text-xs">{paths.map((item) => <p key={item} className="truncate">{item}</p>)}</div>
          <label className="block space-y-1"><span className="text-muted-foreground">{localize("权限", "Mode")}</span><Input value={mode} onChange={(event) => setMode(event.target.value)} placeholder="755 / u+x" className="h-9 w-full rounded-md border bg-background px-3 font-mono" /></label>
          <div className="grid grid-cols-2 gap-2">
            <label className="block space-y-1"><span className="text-muted-foreground">{localize("所有者", "Owner")}</span><Input value={owner} onChange={(event) => setOwner(event.target.value)} placeholder="www-data" className="h-9 w-full rounded-md border bg-background px-3 font-mono" /></label>
            <label className="block space-y-1"><span className="text-muted-foreground">{localize("用户组", "Group")}</span><Input value={group} onChange={(event) => setGroup(event.target.value)} placeholder="www-data" className="h-9 w-full rounded-md border bg-background px-3 font-mono" /></label>
          </div>
          <label className="flex items-center gap-2"><Checkbox checked={recursive} onChange={(event) => setRecursive(event.target.checked)} />{localize("包含文件夹里的全部内容（-R）", "Include everything inside folders (-R)")}</label>
          {error && <p role="alert" className="text-destructive">{error}</p>}
        </DialogBody>
        <DialogFooter>
          <Button variant="outline" disabled={running} onClick={() => onOpenChange(false)}>{localize("取消", "Cancel")}</Button>
          <Button loading={running} onClick={() => void run()}>{localize("应用", "Apply")}</Button>
        </DialogFooter>
      </DialogContent>
    </Dialog>
  );
}

type Version = { id: string; size: number; username: string; createdAt: string; content?: string };

export function VersionsDialog({ hostId, path, current, open, onOpenChange, onRestore }: { hostId: string; path: string; current: string; open: boolean; onOpenChange: (open: boolean) => void; onRestore: (content: string) => void }) {
  const { t } = useI18n();
  const [versions, setVersions] = useState<Version[] | null>(null);
  const [picked, setPicked] = useState<Version | null>(null);
  const [error, setError] = useState("");
  const [loading, setLoading] = useState(false);
  useEffect(() => {
    if (!open || !hostId || !path) return;
    setVersions(null); setPicked(null); setError("");
    v8Api.call<{ versions: Version[] }>("GET", hostPath(hostId, `/file-versions?path=${encodeURIComponent(path)}`))
      .then((response) => setVersions(response.versions || []))
      .catch((value) => { setVersions([]); setError(errorMessage(value, t)); });
  }, [open, hostId, path, t]);
  async function pick(version: Version) {
    setLoading(true);
    setError("");
    try {
      const response = await v8Api.call<{ version: Version }>("GET", hostPath(hostId, `/file-versions/${encodeURIComponent(version.id)}`));
      setPicked(response.version);
    } catch (value) {
      setError(errorMessage(value, t));
    } finally {
      setLoading(false);
    }
  }
  const diff = useMemo(() => picked ? lineDiff(picked.content || "", current) : [], [picked, current]);
  const stats = diffStats(diff);
  const folded = useMemo(() => foldDiff(diff), [diff]);
  return (
    <Dialog open={open} onOpenChange={onOpenChange}>
      <DialogContent className="flex h-[min(44rem,calc(100dvh-2rem))] max-w-5xl flex-col">
        <DialogHeader>
          <DialogTitle>{localize("历史版本 · {name}", "History · {name}", { name: folderLabel(path) })}</DialogTitle>
          <DialogDescription>{localize("每次在面板里保存前的内容都会留下一份（每个文件最多 20 份、90 天，256 KiB 以内）。选一个版本查看与当前编辑内容的差异。", "Each save from the panel keeps what the file held before (up to 20 per file, 90 days, 256 KiB). Pick one to compare with what is in the editor.")}</DialogDescription>
        </DialogHeader>
        {error && <p role="alert" className="text-sm text-destructive">{error}</p>}
        <div className="grid min-h-0 flex-1 gap-3 md:grid-cols-[14rem_1fr]">
          <div className="min-h-0 space-y-1 overflow-auto">
            {versions === null ? <Loader2 className="mx-auto h-5 w-5 animate-spin" /> : versions.length === 0 ? <p className="text-sm text-muted-foreground">{localize("还没有历史版本", "No history yet")}</p> : versions.map((version) => (
              <PlainButton key={version.id} type="button" onClick={() => void pick(version)} className={cn("w-full rounded-md border px-2 py-1.5 text-left text-xs hover:bg-muted", picked?.id === version.id && "border-primary bg-primary/10")}>
                <p className="font-medium">{formatTimestamp(version.createdAt)}</p>
                <p className="text-muted-foreground">{formatBytes(version.size)}{version.username ? " · " + version.username : ""}</p>
              </PlainButton>
            ))}
          </div>
          <div className="min-h-0 overflow-auto rounded-md border font-mono text-xs">
            {loading ? <Loader2 className="m-4 h-5 w-5 animate-spin" /> : !picked ? <p className="p-4 text-muted-foreground">{localize("选择左侧的版本", "Pick a version on the left")}</p> : stats.added + stats.removed === 0 ? <p className="p-4 text-muted-foreground">{localize("与当前内容相同", "Same as the current content")}</p> : folded.map((line, index) => line === null
              ? <p key={index} className="bg-muted/50 px-2 text-center text-muted-foreground">⋯</p>
              : <p key={index} className={cn("flex whitespace-pre-wrap break-all px-2", line.kind === "add" && "bg-emerald-500/10 text-emerald-700 dark:text-emerald-300", line.kind === "remove" && "bg-red-500/10 text-red-700 dark:text-red-300")}>
                  <span className="w-10 shrink-0 select-none text-right text-muted-foreground">{line.oldLine ?? ""}</span>
                  <span className="w-10 shrink-0 select-none pr-2 text-right text-muted-foreground">{line.newLine ?? ""}</span>
                  <span className="w-4 shrink-0 select-none">{line.kind === "add" ? "+" : line.kind === "remove" ? "-" : " "}</span>
                  <span>{line.text}</span>
                </p>)}
          </div>
        </div>
        <DialogFooter>
          {picked && <span className="mr-auto text-xs text-muted-foreground">{localize("「-」是该版本有、当前没有的行；「+」是当前新增的行 · +{a} −{r}", "\"-\" lines are only in that version, \"+\" lines are new now · +{a} −{r}", { a: stats.added, r: stats.removed })}</span>}
          <Button variant="outline" onClick={() => onOpenChange(false)}>{localize("关闭", "Close")}</Button>
          <Button disabled={!picked} onClick={() => { if (picked) { onRestore(picked.content || ""); onOpenChange(false); } }}><History className="h-4 w-4" />{localize("载入此版本到编辑器", "Load into the editor")}</Button>
        </DialogFooter>
      </DialogContent>
    </Dialog>
  );
}

export function SendToHostDialog({ hostId, hosts, paths, open, onOpenChange }: { hostId: string; hosts: V8Host[]; paths: string[]; open: boolean; onOpenChange: (open: boolean) => void }) {
  const { t } = useI18n();
  const { toast } = useToast();
  const targets = useMemo(() => hosts.filter((item) => item.id !== hostId), [hosts, hostId]);
  const [destination, setDestination] = useState("");
  const [folder, setFolder] = useState("/tmp");
  const [running, setRunning] = useState(false);
  const [error, setError] = useState("");
  useEffect(() => { if (open) { setError(""); setDestination((value) => value && targets.some((item) => item.id === value) ? value : targets[0]?.id || ""); } }, [open, targets]);
  async function run() {
    if (!destination || !/^(\/|[A-Za-z]:[\\/])/.test(folder.trim())) { setError(localize("选择目标主机并填写完整的目标文件夹", "Pick a host and a full destination folder")); return; }
    setRunning(true);
    setError("");
    const base = folder.trim().replace(/[\\/]+$/, "");
    const failures: string[] = [];
    for (const source of paths) {
      const name = source.split(/[\\/]/).pop() || "file";
      try {
        const created = await v8Api.createTransfer({ sourceHostId: hostId, destinationHostId: destination, sourcePath: source, destinationPath: `${base}/${name}` });
        const id = String(created.task?.id || "");
        if (id) await v8Api.startTransfer(id);
      } catch (value) {
        failures.push(`${name}: ${errorMessage(value, t)}`);
      }
    }
    setRunning(false);
    if (failures.length) { setError(failures.join("\n")); return; }
    toast(localize("已创建 {n} 个传输任务", "{n} transfers started", { n: paths.length }), localize("进度在任务中心和上传列表里", "Track them in the Task Center or the transfer list"));
    onOpenChange(false);
  }
  return (
    <Dialog open={open} onOpenChange={(value) => { if (!running) onOpenChange(value); }}>
      <DialogContent>
        <DialogHeader>
          <DialogTitle>{localize("发送到其他主机", "Send to another host")}</DialogTitle>
          <DialogDescription>{localize("由面板在两台主机之间直接传输所选 {n} 个文件，目标已有同名文件时任务会失败而不是覆盖。", "The panel copies the {n} selected files between the hosts; a transfer fails rather than overwrite an existing file.", { n: paths.length })}</DialogDescription>
        </DialogHeader>
        <DialogBody className="space-y-3 text-sm">
          {targets.length === 0 ? <p className="text-muted-foreground">{localize("没有其他可用主机", "There is no other host")}</p> : (
            <>
              <label className="block space-y-1"><span className="text-muted-foreground">{localize("目标主机", "Destination host")}</span>
                <Select value={destination} onChange={(event) => setDestination(event.target.value)} className="h-9 w-full rounded-md border bg-background px-2">{targets.map((item) => <option key={item.id} value={item.id}>{item.name || item.address}</option>)}</Select>
              </label>
              <label className="block space-y-1"><span className="text-muted-foreground">{localize("目标文件夹", "Destination folder")}</span><Input value={folder} onChange={(event) => setFolder(event.target.value)} className="h-9 w-full rounded-md border bg-background px-3 font-mono" /></label>
            </>
          )}
          {error && <p role="alert" className="whitespace-pre-wrap text-destructive">{error}</p>}
        </DialogBody>
        <DialogFooter>
          <Button variant="outline" disabled={running} onClick={() => onOpenChange(false)}>{localize("取消", "Cancel")}</Button>
          <Button loading={running} disabled={!targets.length} onClick={() => void run()}><Send className="h-4 w-4" />{localize("发送", "Send")}</Button>
        </DialogFooter>
      </DialogContent>
    </Dialog>
  );
}

export function FavouriteFolders({ folders, current, onOpen, onToggle, disabled }: { folders: string[]; current: string; onOpen: (folder: string) => void; onToggle: () => void; disabled: boolean }) {
  const starred = folders.includes(current);
  return (
    <div className="mb-3 flex flex-wrap items-center gap-1 text-xs">
      <PlainButton type="button" disabled={disabled || !current} onClick={onToggle} className={cn("inline-flex items-center gap-1 rounded-md border px-2 py-1", starred ? "border-amber-400 bg-amber-400/10 text-amber-700 dark:text-amber-300" : "text-muted-foreground hover:bg-muted")} title={starred ? localize("取消收藏当前文件夹", "Remove this folder from favourites") : localize("收藏当前文件夹", "Add this folder to favourites")}>
        <Star className={cn("h-3.5 w-3.5", starred && "fill-current")} />{starred ? localize("已收藏", "Starred") : localize("收藏", "Star")}
      </PlainButton>
      {folders.map((folder) => <PlainButton key={folder} type="button" disabled={disabled} onClick={() => onOpen(folder)} title={folder} className={cn("max-w-48 truncate rounded-md border px-2 py-1 font-mono", folder === current ? "border-primary bg-primary/10" : "text-muted-foreground hover:bg-muted")}>{folderLabel(folder)}</PlainButton>)}
    </div>
  );
}

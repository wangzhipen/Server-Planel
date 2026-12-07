import { EmptyState, LoadingState } from "@/components/ui/states";
import { useEffect, useMemo, useState } from "react";
import { History, RotateCcw, Search, Send, Star, Trash2 } from "lucide-react";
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
import { RecycleBinDialog } from "@/components/recycle-bin-dialog";
import { Select } from "@/components/ui/select";
import "@/i18n/pages/file-tools";
import { translate } from "@/i18n";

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

// TrashDialog is the file manager's door to the unified recycle bin: every
// recovery point of the host, files and everything else (LA7).
export function TrashDialog({ hostId, open, onOpenChange, onRestored }: { hostId: string; open: boolean; onOpenChange: (open: boolean) => void; onRestored: (path: string) => void }) {
  return <RecycleBinDialog hostId={hostId} open={open} onOpenChange={onOpenChange} onRestored={(point) => onRestored(point.restore?.target || point.object)} />;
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
          <DialogTitle>{translate("fileTools.searchFileContents")}</DialogTitle>
          <DialogDescription>{translate("fileTools.findsTheExactText")}</DialogDescription>
        </DialogHeader>
        <form className="grid gap-2 sm:grid-cols-[1fr_1fr_auto]" onSubmit={(event) => { event.preventDefault(); void run(); }}>
          <Input aria-label={translate("fileTools.folderToSearch")} value={folder} onChange={(event) => setFolder(event.target.value)} className="w-auto h-9 rounded-md border bg-background px-3 font-mono text-sm" />
          <Input aria-label={translate("fileTools.textToFind")} autoFocus value={query} onChange={(event) => setQuery(event.target.value)} placeholder={translate("fileTools.eGListen443")} className="w-auto h-9 rounded-md border bg-background px-3 text-sm" />
          <Button type="submit" size="sm" loading={running} disabled={!query.trim() || !folder.trim()}><Search className="h-4 w-4" />{translate("fileTools.search")}</Button>
        </form>
        <label className="flex items-center gap-2 text-sm"><Checkbox checked={ignoreCase} onChange={(event) => setIgnoreCase(event.target.checked)} />{translate("fileTools.ignoreCase")}</label>
        {error && <p role="alert" className="text-sm text-destructive">{error}</p>}
        <div className="min-h-0 flex-1 space-y-3 overflow-auto">
          {result && (result.hits.length === 0 ? <EmptyState title={translate("fileTools.noMatches")} className="py-6" /> : <p className="text-xs text-muted-foreground">{translate("fileTools.matchesInFiles", { n: result.hits.length, f: grouped.length, more: result.truncated ? translate("fileTools.truncatedNarrowTheSearch") : "" })}</p>)}
          {grouped.map(([file, hits]) => (
            <div key={file} className="rounded-lg border">
              <PlainButton type="button" className="flex w-full items-center justify-between gap-2 border-b bg-muted/40 px-3 py-1.5 text-left font-mono text-xs hover:bg-muted" onClick={() => onOpenFile(file)} title={translate("fileTools.openInTheEditor")}>
                <span className="truncate">{file}</span><Badge variant="secondary">{hits.length}</Badge>
              </PlainButton>
              <div className="divide-y">
                {hits.slice(0, 20).map((hit) => <p key={hit.line} className="flex gap-3 px-3 py-1 font-mono text-xs"><span className="w-10 shrink-0 text-right text-muted-foreground">{hit.line}</span><span className="min-w-0 break-all">{hit.text}</span></p>)}
                {hits.length > 20 && <p className="px-3 py-1 text-xs text-muted-foreground">{translate("fileTools.more", { n: hits.length - 20 })}</p>}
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
    empty: translate("fileTools.enterAModeOwner"),
    mode: translate("fileTools.useAModeLike"),
    owner: translate("fileTools.theOwnerNameIs"),
    group: translate("fileTools.theGroupNameIs"),
  };
  async function run() {
    const problem = permissionsError(mode, owner, group);
    if (problem) { setError(problems[problem]); return; }
    setRunning(true);
    setError("");
    try {
      await v8Api.call("POST", hostPath(hostId, "/files/permissions"), { paths, mode: mode.trim(), owner: owner.trim(), group: group.trim(), recursive });
      toast(translate("fileTools.permissionsChangedOnItems", { n: paths.length }));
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
          <DialogTitle>{translate("fileTools.changePermissionsAndOwner")}</DialogTitle>
          <DialogDescription>{translate("fileTools.runsChmodChownOn", { n: paths.length })}</DialogDescription>
        </DialogHeader>
        <DialogBody className="space-y-3 text-sm">
          <div className="max-h-24 overflow-auto rounded-md bg-muted/40 p-2 font-mono text-xs">{paths.map((item) => <p key={item} className="truncate">{item}</p>)}</div>
          <label className="block space-y-1"><span className="text-muted-foreground">{translate("fileTools.mode")}</span><Input value={mode} onChange={(event) => setMode(event.target.value)} placeholder="755 / u+x" className="h-9 w-full rounded-md border bg-background px-3 font-mono" /></label>
          <div className="grid grid-cols-2 gap-2">
            <label className="block space-y-1"><span className="text-muted-foreground">{translate("fileTools.owner")}</span><Input value={owner} onChange={(event) => setOwner(event.target.value)} placeholder="www-data" className="h-9 w-full rounded-md border bg-background px-3 font-mono" /></label>
            <label className="block space-y-1"><span className="text-muted-foreground">{translate("fileTools.group")}</span><Input value={group} onChange={(event) => setGroup(event.target.value)} placeholder="www-data" className="h-9 w-full rounded-md border bg-background px-3 font-mono" /></label>
          </div>
          <label className="flex items-center gap-2"><Checkbox checked={recursive} onChange={(event) => setRecursive(event.target.checked)} />{translate("fileTools.includeEverythingInsideFolders")}</label>
          {error && <p role="alert" className="text-destructive">{error}</p>}
        </DialogBody>
        <DialogFooter>
          <Button variant="outline" disabled={running} onClick={() => onOpenChange(false)}>{translate("fileTools.cancel")}</Button>
          <Button loading={running} onClick={() => void run()}>{translate("fileTools.apply")}</Button>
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
          <DialogTitle>{translate("fileTools.history", { name: folderLabel(path) })}</DialogTitle>
          <DialogDescription>{translate("fileTools.eachSaveFromThe")}</DialogDescription>
        </DialogHeader>
        {error && <p role="alert" className="text-sm text-destructive">{error}</p>}
        <div className="grid min-h-0 flex-1 gap-3 md:grid-cols-[14rem_1fr]">
          <div className="min-h-0 space-y-1 overflow-auto">
            {versions === null ? <LoadingState className="py-4" /> : versions.length === 0 ? <p className="text-sm text-muted-foreground">{translate("fileTools.noHistoryYet")}</p> : versions.map((version) => (
              <PlainButton key={version.id} type="button" onClick={() => void pick(version)} className={cn("w-full rounded-md border px-2 py-1.5 text-left text-xs hover:bg-muted", picked?.id === version.id && "border-primary bg-primary/10")}>
                <p className="font-medium">{formatTimestamp(version.createdAt)}</p>
                <p className="text-muted-foreground">{formatBytes(version.size)}{version.username ? " · " + version.username : ""}</p>
              </PlainButton>
            ))}
          </div>
          <div className="min-h-0 overflow-auto rounded-md border font-mono text-xs">
            {loading ? <LoadingState className="py-4" /> : !picked ? <p className="p-4 text-muted-foreground">{translate("fileTools.pickAVersionOn")}</p> : stats.added + stats.removed === 0 ? <p className="p-4 text-muted-foreground">{translate("fileTools.sameAsTheCurrent")}</p> : folded.map((line, index) => line === null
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
          {picked && <span className="mr-auto text-xs text-muted-foreground">{translate("fileTools.linesAreOnlyIn", { a: stats.added, r: stats.removed })}</span>}
          <Button variant="outline" onClick={() => onOpenChange(false)}>{translate("fileTools.close")}</Button>
          <Button disabled={!picked} onClick={() => { if (picked) { onRestore(picked.content || ""); onOpenChange(false); } }}><History className="h-4 w-4" />{translate("fileTools.loadIntoTheEditor")}</Button>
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
    if (!destination || !/^(\/|[A-Za-z]:[\\/])/.test(folder.trim())) { setError(translate("fileTools.pickAHostAnd")); return; }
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
    toast(translate("fileTools.transfersStarted", { n: paths.length }), translate("fileTools.trackThemInThe"));
    onOpenChange(false);
  }
  return (
    <Dialog open={open} onOpenChange={(value) => { if (!running) onOpenChange(value); }}>
      <DialogContent>
        <DialogHeader>
          <DialogTitle>{translate("fileTools.sendToAnotherHost")}</DialogTitle>
          <DialogDescription>{translate("fileTools.thePanelCopiesThe", { n: paths.length })}</DialogDescription>
        </DialogHeader>
        <DialogBody className="space-y-3 text-sm">
          {targets.length === 0 ? <p className="text-muted-foreground">{translate("fileTools.thereIsNoOther")}</p> : (
            <>
              <label className="block space-y-1"><span className="text-muted-foreground">{translate("fileTools.destinationHost")}</span>
                <Select value={destination} onChange={(event) => setDestination(event.target.value)} className="h-9 w-full rounded-md border bg-background px-2">{targets.map((item) => <option key={item.id} value={item.id}>{item.name || item.address}</option>)}</Select>
              </label>
              <label className="block space-y-1"><span className="text-muted-foreground">{translate("fileTools.destinationFolder")}</span><Input value={folder} onChange={(event) => setFolder(event.target.value)} className="h-9 w-full rounded-md border bg-background px-3 font-mono" /></label>
            </>
          )}
          {error && <p role="alert" className="whitespace-pre-wrap text-destructive">{error}</p>}
        </DialogBody>
        <DialogFooter>
          <Button variant="outline" disabled={running} onClick={() => onOpenChange(false)}>{translate("fileTools.cancel")}</Button>
          <Button loading={running} disabled={!targets.length} onClick={() => void run()}><Send className="h-4 w-4" />{translate("fileTools.send")}</Button>
        </DialogFooter>
      </DialogContent>
    </Dialog>
  );
}

export function FavouriteFolders({ folders, current, onOpen, onToggle, disabled }: { folders: string[]; current: string; onOpen: (folder: string) => void; onToggle: () => void; disabled: boolean }) {
  const starred = folders.includes(current);
  return (
    <div className="mb-3 flex flex-wrap items-center gap-1 text-xs">
      <PlainButton type="button" disabled={disabled || !current} onClick={onToggle} className={cn("inline-flex items-center gap-1 rounded-md border px-2 py-1", starred ? "border-amber-400 bg-amber-400/10 text-amber-700 dark:text-amber-300" : "text-muted-foreground hover:bg-muted")} title={starred ? translate("fileTools.removeThisFolderFrom") : translate("fileTools.addThisFolderTo")}>
        <Star className={cn("h-3.5 w-3.5", starred && "fill-current")} />{starred ? translate("fileTools.starred") : translate("fileTools.star")}
      </PlainButton>
      {folders.map((folder) => <PlainButton key={folder} type="button" disabled={disabled} onClick={() => onOpen(folder)} title={folder} className={cn("max-w-48 truncate rounded-md border px-2 py-1 font-mono", folder === current ? "border-primary bg-primary/10" : "text-muted-foreground hover:bg-muted")}>{folderLabel(folder)}</PlainButton>)}
    </div>
  );
}

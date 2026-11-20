import { uiLocale } from "@/lib/formatters";
import { useRef, useState } from "react";
import { ArrowUp, Download, File, FileSymlink, Folder, RefreshCw, Trash2, Upload } from "lucide-react";

import { useConfirm } from "@/components/confirm-dialog";
import { Button } from "@/components/ui/button";
import { useToast } from "@/components/ui/toast";
import { useV8Query } from "@/hooks/use-v8-query";
import { localize, listSep } from "@/i18n";
import { cn } from "@/lib/utils";
import { formatBytes, type K8sCluster, type K8sObject } from "./k8s-format";
import { Input } from "@/components/ui/input";
import { PlainButton } from "@/components/ui/plain-button";
import { Select } from "@/components/ui/select";

export type FileEntry = { name: string; type: "dir" | "file" | "link" | "other"; size: number; modified: number; mode: string };

/** Joins a directory and a name into an absolute path. */
export function joinPath(dir: string, name: string) {
  return (dir.endsWith("/") ? dir : dir + "/") + name;
}

/** The parent of an absolute path ("/" stays "/"). */
export function parentPath(path: string) {
  const trimmed = path.replace(/\/+$/, "");
  const index = trimmed.lastIndexOf("/");
  return index <= 0 ? "/" : trimmed.slice(0, index);
}

/** "/a/b" → [["/", "/"], ["a", "/a"], ["b", "/a/b"]] for the breadcrumb. */
export function crumbs(path: string): Array<[string, string]> {
  const out: Array<[string, string]> = [["/", "/"]];
  let at = "";
  for (const part of path.split("/").filter(Boolean)) {
    at += "/" + part;
    out.push([part, at]);
  }
  return out;
}

const base = (clusterId: string) => `/api/v8/k8s/clusters/${encodeURIComponent(clusterId)}/files`;

async function failure(response: Response) {
  try {
    const body = await response.json() as { message?: string };
    return new Error(body.message || `HTTP ${response.status}`);
  } catch {
    return new Error(`HTTP ${response.status}`);
  }
}

/** Browse, download, upload and delete files inside a pod's container. */
export function K8sFiles({ cluster, namespace, pod, containers, object }: { cluster: K8sCluster; namespace: string; pod: string; containers: string[]; object?: K8sObject }) {
  const { toast } = useToast();
  const [confirm, confirmDialog] = useConfirm();
  const [container, setContainer] = useState(containers[0] || "");
  const [path, setPath] = useState("/");
  const [typed, setTyped] = useState("/");
  const [tick, setTick] = useState(0);
  const [progress, setProgress] = useState<{ name: string; percent: number } | null>(null);
  const input = useRef<HTMLInputElement>(null);
  const query = (extra: Record<string, string>) => new URLSearchParams({ namespace, pod, container, ...extra }).toString();
  const listing = useV8Query(`k8s-files:${cluster.id}:${namespace}:${pod}:${container}:${path}`, async (signal) => {
    const response = await fetch(`${base(cluster.id)}?${query({ path })}`, { credentials: "include", signal });
    if (!response.ok) throw await failure(response);
    return ((await response.json()) as { entries: FileEntry[] }).entries;
  }, [cluster.id, namespace, pod, container, path], { refresh: tick, timeoutMs: 30_000, retry: 0 });
  // Mounted volumes are where the data people look for usually lives.
  const mounts: string[] = ((object?.spec?.containers || []) as K8sObject[]).find((item) => item.name === container)?.volumeMounts?.map((mount: K8sObject) => mount.mountPath as string).filter((mount: string) => !mount.startsWith("/var/run/secrets")) || [];
  const go = (next: string) => {
    const clean = next.trim() || "/";
    const absolute = clean.startsWith("/") ? clean : joinPath(path, clean);
    setPath(absolute);
    setTyped(absolute);
  };
  const download = (entry: FileEntry) => {
    const link = document.createElement("a");
    link.href = `${base(cluster.id)}/download?${query({ path: joinPath(path, entry.name), ...(entry.type === "dir" ? { dir: "1" } : {}) })}`;
    link.rel = "noopener";
    document.body.appendChild(link);
    link.click();
    link.remove();
  };
  const remove = async (entry: FileEntry) => {
    const target = joinPath(path, entry.name);
    const ok = await confirm(
      entry.type === "dir"
        ? localize("删除目录 {path} 和其中的全部内容，无法恢复。", "Delete the directory {path} and everything in it. This cannot be undone.", { path: target })
        : localize("删除文件 {path}，无法恢复。", "Delete the file {path}. This cannot be undone.", { path: target }),
      { title: localize("确认删除？", "Delete?"), confirmLabel: localize("删除", "Delete"), destructive: true, requireText: entry.type === "dir" ? entry.name : undefined },
    );
    if (!ok) return;
    try {
      const response = await fetch(`${base(cluster.id)}/delete`, { method: "POST", credentials: "include", headers: { "Content-Type": "application/json" }, body: JSON.stringify({ namespace, pod, container, path: target }) });
      if (!response.ok) throw await failure(response);
      toast(localize("已删除", "Deleted"));
      setTick((value) => value + 1);
    } catch (reason) {
      toast(localize("删除失败", "Delete failed"), (reason as Error).message);
    }
  };
  // XHR rather than fetch: it reports upload progress.
  const uploadOne = (file: globalThis.File) => new Promise<void>((resolve, reject) => {
    const request = new XMLHttpRequest();
    request.open("POST", `${base(cluster.id)}/upload?${query({ path: joinPath(path, file.name) })}`);
    request.withCredentials = true;
    request.upload.onprogress = (event) => event.lengthComputable && setProgress({ name: file.name, percent: Math.round((event.loaded / event.total) * 100) });
    request.onload = () => {
      if (request.status >= 200 && request.status < 300) return resolve();
      try { reject(new Error((JSON.parse(request.responseText) as { message?: string }).message || `HTTP ${request.status}`)); } catch { reject(new Error(`HTTP ${request.status}`)); }
    };
    request.onerror = () => reject(new Error(localize("网络错误", "Network error")));
    request.send(file);
  });
  const upload = async (files: FileList | null) => {
    if (!files?.length) return;
    const existing = new Set((listing.data || []).map((entry) => entry.name));
    const clashes = [...files].filter((file) => existing.has(file.name)).map((file) => file.name);
    if (clashes.length && !(await confirm(localize("{names} 已存在，上传会覆盖。", "{names} already exist and will be replaced.", { names: clashes.slice(0, 5).join(listSep()) }), { title: localize("覆盖文件？", "Replace files?"), confirmLabel: localize("覆盖", "Replace") }))) return;
    let done = 0;
    try {
      for (const file of files) {
        setProgress({ name: file.name, percent: 0 });
        await uploadOne(file);
        done += 1;
      }
      toast(localize("已上传 {n} 个文件", "{n} files uploaded", { n: done }));
    } catch (reason) {
      toast(localize("上传失败", "Upload failed"), (reason as Error).message);
    } finally {
      setProgress(null);
      if (input.current) input.current.value = "";
      setTick((value) => value + 1);
    }
  };
  return (
    <div className="space-y-2">
      {confirmDialog}
      <div className="flex flex-wrap items-center gap-2">
        {containers.length > 1 && (
          <Select className="w-auto h-8 rounded-md border bg-background px-2 text-xs" value={container} onChange={(event) => { setContainer(event.target.value); go("/"); }} aria-label={localize("容器", "Container")}>
            {containers.map((name) => <option key={name} value={name}>{name}</option>)}
          </Select>
        )}
        <form className="flex min-w-0 flex-1 gap-1 max-md:basis-full" onSubmit={(event) => { event.preventDefault(); go(typed); }}>
          <Input className="h-8 min-w-0 flex-1 rounded-md border bg-background px-2 font-mono text-xs outline-none focus:ring-2 focus:ring-ring" value={typed} onChange={(event) => setTyped(event.target.value)} aria-label={localize("路径", "Path")} />
          <Button type="submit" size="sm" variant="outline" className="h-8">{localize("前往", "Go")}</Button>
        </form>
        <Button size="sm" variant="ghost" className="h-8" disabled={path === "/"} onClick={() => go(parentPath(path))} aria-label={localize("上一级", "Up")}><ArrowUp className="h-4 w-4" /></Button>
        <Button size="sm" variant="ghost" className="h-8" onClick={() => setTick((value) => value + 1)} aria-label={localize("刷新", "Refresh")}><RefreshCw className={cn("h-4 w-4", listing.loading && "animate-spin")} /></Button>
        <Button size="sm" variant="outline" className="h-8" disabled={Boolean(progress)} onClick={() => input.current?.click()}><Upload className="h-4 w-4" />{localize("上传", "Upload")}</Button>
        <Input ref={input} type="file" multiple className="hidden" onChange={(event) => void upload(event.target.files)} />
      </div>
      <nav className="flex flex-wrap items-center gap-0.5 text-xs" aria-label={localize("当前位置", "Location")}>
        {crumbs(path).map(([label, at], index) => (
          <span key={at} className="flex items-center gap-0.5">
            {index > 1 && <span className="text-muted-foreground">/</span>}
            <PlainButton type="button" className={cn("rounded px-1 py-0.5 font-mono hover:bg-muted", at === path && "font-semibold")} onClick={() => go(at)}>{label}</PlainButton>
          </span>
        ))}
        {mounts.length > 0 && <span className="ml-2 text-muted-foreground">{localize("挂载的卷：", "Volumes: ")}</span>}
        {mounts.map((mount) => <PlainButton key={mount} type="button" className="rounded bg-muted px-1.5 py-0.5 font-mono hover:bg-accent" onClick={() => go(mount)}>{mount}</PlainButton>)}
      </nav>
      {progress && (
        <div className="space-y-1 rounded-md border p-2 text-xs">
          <p className="truncate">{localize("正在上传 {name}", "Uploading {name}", { name: progress.name })} · {progress.percent}%</p>
          <div className="h-1.5 overflow-hidden rounded-full bg-muted"><div className="h-full bg-primary transition-[width]" style={{ width: `${progress.percent}%` }} /></div>
        </div>
      )}
      {listing.error ? (
        <p className="rounded-md border border-destructive/30 bg-destructive/5 p-3 text-sm">{listing.error.message}</p>
      ) : (
        <ul className="max-h-[60vh] divide-y overflow-y-auto rounded-lg border">
          {(listing.data || []).map((entry) => {
            const Icon = entry.type === "dir" ? Folder : entry.type === "link" ? FileSymlink : File;
            const open = entry.type === "dir" || entry.type === "link";
            return (
              <li key={entry.name} className="group flex items-center gap-2 px-3 py-1.5 text-sm">
                <Icon className={cn("h-4 w-4 shrink-0", entry.type === "dir" ? "text-primary" : "text-muted-foreground")} />
                {open
                  ? <PlainButton type="button" className="min-w-0 flex-1 truncate text-left hover:underline" onClick={() => go(joinPath(path, entry.name))}>{entry.name}</PlainButton>
                  : <span className="min-w-0 flex-1 truncate">{entry.name}</span>}
                <span className="w-20 shrink-0 text-right text-xs tabular-nums text-muted-foreground">{entry.type === "file" ? formatBytes(entry.size) : ""}</span>
                <span className="w-36 shrink-0 text-right text-xs tabular-nums text-muted-foreground max-sm:hidden">{entry.modified ? new Date(entry.modified * 1000).toLocaleString(uiLocale()) : ""}</span>
                <span className="flex shrink-0 gap-0.5 md:opacity-0 md:group-hover:opacity-100 md:group-focus-within:opacity-100">
                  {(entry.type === "file" || entry.type === "dir") && <Button size="sm" variant="ghost" className="h-7 w-7 p-0" title={entry.type === "dir" ? localize("打包下载（.tar）", "Download as .tar") : localize("下载", "Download")} aria-label={localize("下载", "Download")} onClick={() => download(entry)}><Download className="h-3.5 w-3.5" /></Button>}
                  <Button size="sm" variant="ghost" className="h-7 w-7 p-0 text-destructive" aria-label={localize("删除", "Delete")} onClick={() => void remove(entry)}><Trash2 className="h-3.5 w-3.5" /></Button>
                </span>
              </li>
            );
          })}
          {listing.data && listing.data.length === 0 && <li className="px-3 py-6 text-center text-xs text-muted-foreground">{localize("空目录", "Empty directory")}</li>}
          {!listing.data && listing.loading && <li className="px-3 py-6 text-center text-xs text-muted-foreground">{localize("读取中…", "Loading…")}</li>}
        </ul>
      )}
      <p className="text-micro text-muted-foreground">{localize("容器重建后，没有挂载存储卷的目录里的改动会丢失。", "Changes outside mounted volumes are lost when the container is recreated.")}</p>
    </div>
  );
}

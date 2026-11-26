import { useCallback, useEffect, useMemo, useState } from "react";
import { ArrowLeftRight, Download, Loader2, RefreshCw, Upload } from "lucide-react";
import "@/i18n/pages/dir-sync";
import { useI18n } from "@/i18n";
import { Badge } from "@/components/ui/badge";
import { Button } from "@/components/ui/button";
import { Checkbox } from "@/components/ui/checkbox";
import { Dialog, DialogContent, DialogDescription, DialogFooter, DialogHeader, DialogTitle } from "@/components/ui/dialog";
import { Table, TableBody, TableCell, TableHead, TableHeader, TableRow } from "@/components/ui/table";
import { useToast } from "@/components/ui/toast";
import { formatBytes } from "@/lib/formatters";
import { computeDirSyncDiff, summarizeDirSyncDiff, type SyncFileEntry } from "@/lib/dir-sync-diff";
import type { LocalEntry, RemoteDrag } from "@/lib/local-files";

export type DirSyncDialogProps = {
  open: boolean;
  onOpenChange: (open: boolean) => void;
  rootId: string;
  localLabel: string;
  localDir: string;
  localEntries: LocalEntry[];
  remotePath: string;
  remoteFiles: SyncFileEntry[];
  uploadDisabled?: string;
  onUpload: (root: string, entry: LocalEntry) => void;
  onDownload: (drag: RemoteDrag, root: string, dir: string) => void;
};

type ManifestEntry = LocalEntry & { rel?: string };

export default function DirSyncDialog({
  open,
  onOpenChange,
  rootId,
  localLabel,
  localDir,
  localEntries,
  remotePath,
  remoteFiles,
  uploadDisabled,
  onUpload,
  onDownload,
}: DirSyncDialogProps) {
  const { t } = useI18n();
  const { toast } = useToast();
  const [recursive, setRecursive] = useState(false);
  const [hideSame, setHideSame] = useState(true);
  const [loading, setLoading] = useState(false);
  const [truncated, setTruncated] = useState(false);
  const [manifestEntries, setManifestEntries] = useState<ManifestEntry[]>([]);
  const [selected, setSelected] = useState<Record<string, boolean>>({});

  const scanRecursive = useCallback(async () => {
    if (!rootId) return;
    setLoading(true);
    try {
      const res = await fetch(
        `/__local/manifest?root=${encodeURIComponent(rootId)}&path=${encodeURIComponent(localDir)}`,
        { credentials: "same-origin" },
      );
      const data = (await res.json()) as { entries?: ManifestEntry[]; truncated?: boolean; error?: string };
      if (!res.ok) throw new Error(data.error || res.statusText);
      setManifestEntries(Array.isArray(data.entries) ? data.entries : []);
      setTruncated(Boolean(data.truncated));
    } catch {
      setManifestEntries([]);
      setTruncated(false);
    } finally {
      setLoading(false);
    }
  }, [rootId, localDir]);

  useEffect(() => {
    if (open && recursive) {
      void scanRecursive();
    }
  }, [open, recursive, scanRecursive]);

  const localSyncFiles = useMemo<SyncFileEntry[]>(() => {
    if (recursive) {
      return manifestEntries.map((item) => ({
        rel: item.rel || item.name,
        name: item.name,
        path: item.path,
        size: item.size,
        modified: item.modified,
      }));
    }
    return localEntries
      .filter((item) => !item.dir)
      .map((item) => ({
        rel: item.name,
        name: item.name,
        path: item.path,
        size: item.size,
        modified: item.modified,
      }));
  }, [recursive, manifestEntries, localEntries]);

  const diff = useMemo(() => computeDirSyncDiff(localSyncFiles, remoteFiles), [localSyncFiles, remoteFiles]);
  const summary = useMemo(() => summarizeDirSyncDiff(diff), [diff]);
  const visible = useMemo(() => (hideSame ? diff.filter((item) => item.status !== "same") : diff), [diff, hideSame]);

  useEffect(() => {
    if (!open) return;
    const defaults: Record<string, boolean> = {};
    for (const item of diff) {
      if (item.status === "add" || item.status === "update") {
        // Only auto-select current-folder files so one-click upload works directly.
        if (!item.rel.includes("/")) defaults[item.rel] = true;
      }
    }
    setSelected(defaults);
  }, [open, diff]);

  const uploadable = useMemo(
    () => diff.filter((item) => selected[item.rel] && item.local && !item.rel.includes("/")),
    [diff, selected],
  );
  const downloadable = useMemo(
    () => diff.filter((item) => selected[item.rel] && item.remote),
    [diff, selected],
  );

  function runUpload() {
    if (!uploadable.length || uploadDisabled) return;
    for (const item of uploadable) {
      if (!item.local) continue;
      onUpload(rootId, {
        name: item.local.name,
        path: item.local.path,
        dir: false,
        size: item.local.size,
        modified: item.local.modified,
      });
    }
    toast(t("dirSync.syncStarted", { n: uploadable.length }));
    onOpenChange(false);
  }

  function runDownload() {
    if (!downloadable.length) return;
    for (const item of downloadable) {
      if (!item.remote) continue;
      onDownload({ path: item.remote.path, name: item.remote.name, size: item.remote.size }, rootId, localDir);
    }
    toast(t("dirSync.syncStarted", { n: downloadable.length }));
    onOpenChange(false);
  }

  function statusBadge(status: "add" | "update" | "remoteOnly" | "same") {
    switch (status) {
      case "add":
        return <Badge variant="success">{t("dirSync.statusAdd")}</Badge>;
      case "update":
        return <Badge variant="warning">{t("dirSync.statusUpdate")}</Badge>;
      case "remoteOnly":
        return <Badge variant="secondary">{t("dirSync.statusRemoteOnly")}</Badge>;
      default:
        return <Badge variant="outline">{t("dirSync.statusSame")}</Badge>;
    }
  }

  return (
    <Dialog open={open} onOpenChange={onOpenChange}>
      <DialogContent className="max-w-3xl">
        <DialogHeader>
          <DialogTitle className="flex items-center gap-2">
            <ArrowLeftRight className="h-4 w-4 text-primary" />
            {t("dirSync.title")}
          </DialogTitle>
          <DialogDescription>{t("dirSync.description")}</DialogDescription>
        </DialogHeader>

        <div className="space-y-3">
          <div className="grid gap-2 rounded-lg border bg-muted/30 p-2.5 text-xs sm:grid-cols-2">
            <div className="min-w-0">
              <span className="text-muted-foreground">{t("dirSync.localDir")}: </span>
              <span className="break-all font-mono">{localLabel}</span>
            </div>
            <div className="min-w-0">
              <span className="text-muted-foreground">{t("dirSync.remoteDir")}: </span>
              <span className="break-all font-mono">{remotePath || "/"}</span>
            </div>
          </div>

          <div className="flex flex-wrap items-center gap-2 text-xs">
            <Badge variant="success">+{summary.add} {t("dirSync.statusAdd")}</Badge>
            <Badge variant="warning">~{summary.update} {t("dirSync.statusUpdate")}</Badge>
            <Badge variant="secondary">{summary.remoteOnly} {t("dirSync.statusRemoteOnly")}</Badge>
            <Badge variant="outline">{summary.same} {t("dirSync.statusSame")}</Badge>
            <span className="flex-1" />
            <label className="inline-flex cursor-pointer items-center gap-1.5">
              <Checkbox checked={hideSame} onChange={(e) => setHideSame(e.target.checked)} />
              <span>{t("dirSync.hideSame")}</span>
            </label>
            <label className="inline-flex cursor-pointer items-center gap-1.5">
              <Checkbox checked={recursive} onChange={(e) => setRecursive(e.target.checked)} />
              <span>{t("dirSync.includeSubdirs")}</span>
            </label>
            {recursive && (
              <Button size="sm" variant="ghost" onClick={() => void scanRecursive()} disabled={loading}>
                <RefreshCw className={`h-3.5 w-3.5 ${loading ? "animate-spin" : ""}`} />
                {t("dirSync.rescan")}
              </Button>
            )}
          </div>

          {recursive && truncated && (
            <p className="rounded-md border border-warning/40 bg-warning/10 px-2.5 py-1.5 text-xs text-warning-foreground">
              {t("dirSync.truncated")}
            </p>
          )}

          <div className="max-h-80 overflow-auto rounded-lg border">
            {loading ? (
              <div className="flex justify-center py-8"><Loader2 className="h-5 w-5 animate-spin text-muted-foreground" /></div>
            ) : visible.length === 0 ? (
              <p className="py-8 text-center text-sm text-muted-foreground">{t("dirSync.emptyDiff")}</p>
            ) : (
              <Table>
                <TableHeader>
                  <TableRow>
                    <TableHead className="w-9" />
                    <TableHead>{t("dirSync.colFile")}</TableHead>
                    <TableHead className="w-24">{t("dirSync.colStatus")}</TableHead>
                    <TableHead className="w-24 text-right">{t("dirSync.colLocal")}</TableHead>
                    <TableHead className="w-24 text-right">{t("dirSync.colRemote")}</TableHead>
                  </TableRow>
                </TableHeader>
                <TableBody>
                  {visible.map((item) => {
                    const isNested = item.rel.includes("/");
                    return (
                      <TableRow key={item.rel}>
                        <TableCell>
                          <Checkbox
                            checked={Boolean(selected[item.rel])}
                            disabled={item.status === "same" || (isNested && !item.remote)}
                            title={isNested && !item.remote ? t("dirSync.subdirUploadHint") : undefined}
                            onChange={(e) => setSelected((prev) => ({ ...prev, [item.rel]: e.target.checked }))}
                          />
                        </TableCell>
                        <TableCell className="max-w-xs truncate font-mono text-xs" title={item.rel}>{item.rel}</TableCell>
                        <TableCell>{statusBadge(item.status)}</TableCell>
                        <TableCell className="text-right tabular-nums text-xs text-muted-foreground">
                          {item.local ? formatBytes(item.local.size) : "—"}
                        </TableCell>
                        <TableCell className="text-right tabular-nums text-xs text-muted-foreground">
                          {item.remote ? formatBytes(item.remote.size) : "—"}
                        </TableCell>
                      </TableRow>
                    );
                  })}
                </TableBody>
              </Table>
            )}
          </div>
        </div>

        <DialogFooter className="flex-wrap gap-2">
          <Button variant="outline" onClick={() => onOpenChange(false)}>{t("dirSync.close")}</Button>
          <Button variant="outline" disabled={!downloadable.length} onClick={runDownload}>
            <Download className="h-4 w-4" />
            {t("dirSync.downloadSelected", { n: downloadable.length })}
          </Button>
          <Button disabled={!uploadable.length || Boolean(uploadDisabled)} title={uploadDisabled} onClick={runUpload}>
            <Upload className="h-4 w-4" />
            {t("dirSync.uploadSelected", { n: uploadable.length })}
          </Button>
        </DialogFooter>
      </DialogContent>
    </Dialog>
  );
}

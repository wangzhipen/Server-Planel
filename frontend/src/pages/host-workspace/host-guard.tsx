// A host's directory guard (log audit LA8): which directories get hourly
// snapshots and bulk delete checks, and whether auditd records who deletes.
import "@/i18n/pages/host-guard";
import { useState } from "react";
import { Camera, FolderLock, Plus, Trash2 } from "lucide-react";
import { v8Api } from "@/api/v8";
import { ErrorNotice } from "@/components/error-notice";
import { Badge } from "@/components/ui/badge";
import { Button } from "@/components/ui/button";
import { Card, CardContent, CardDescription, CardHeader, CardTitle } from "@/components/ui/card";
import { Checkbox } from "@/components/ui/checkbox";
import { Dialog, DialogContent, DialogDescription, DialogFooter, DialogHeader, DialogTitle } from "@/components/ui/dialog";
import { Input } from "@/components/ui/input";
import { Switch } from "@/components/ui/switch";
import { useToast } from "@/components/ui/toast";
import { errorMessage } from "@/errors";
import { useV8Query } from "@/hooks/use-v8-query";
import { useI18n } from "@/i18n";
import { formatBytes, formatTimestamp } from "@/lib/formatters";

export type GuardDir = { hostId: string; path: string; textOnly: boolean; default: boolean; lastSnapshot?: string; lastCheck?: string; files: number; bytes: number; error?: string };
export type GuardSnapshot = { hostId: string; path: string; stamp: string; at: string; files: number; bytes: number };
export type GuardSettings = { host: { enabled: boolean; auditd: boolean; discovered: boolean; auditdError?: string }; dirs: GuardDir[]; snapshots: GuardSnapshot[] };

function seen(value?: string) {
  return Boolean(value && !value.startsWith("0001"));
}

export function HostGuardCard({ hostId, canEdit }: { hostId: string; canEdit: boolean }) {
  const { t } = useI18n();
  const { toast } = useToast();
  const path = `/api/v8/hosts/${encodeURIComponent(hostId)}/guard`;
  const query = useV8Query((signal) => v8Api.call<{ settings: GuardSettings }>("GET", path, undefined, { signal }), [path], { passSignal: true });
  const [settings, setSettings] = useState<GuardSettings | null>(null);
  const [busy, setBusy] = useState("");
  const [error, setError] = useState("");
  const [newPath, setNewPath] = useState("");
  const [newTextOnly, setNewTextOnly] = useState(false);
  const [removing, setRemoving] = useState<GuardDir | null>(null);
  const data = settings || query.data?.settings;

  const send = async (key: string, method: string, url: string, body: unknown, done?: string) => {
    setBusy(key);
    setError("");
    try {
      const response = await v8Api.call<{ settings: GuardSettings }>(method, url, body);
      setSettings(response.settings);
      if (done) toast(done);
      return true;
    } catch (value) {
      setError(errorMessage(value, t));
      return false;
    } finally {
      setBusy("");
    }
  };
  const update = (enabled: boolean, auditd: boolean) => void send("host", "PUT", path, { enabled, auditd }, t("hostGuard.saved"));
  const add = async () => {
    if (await send("add", "POST", `${path}/dirs`, { path: newPath.trim(), textOnly: newTextOnly }, t("hostGuard.saved"))) {
      setNewPath("");
      setNewTextOnly(false);
    }
  };
  const errorText = (value: string) => {
    const code = value.split(" ")[0];
    return ["missing", "space", "store"].includes(code) ? t(`hostGuard.error_${code}`) : t("hostGuard.error_other", { error: value });
  };

  return (
    <Card>
      <CardHeader>
        <CardTitle className="flex items-center gap-2"><FolderLock className="h-4 w-4" />{t("hostGuard.title")}</CardTitle>
        <CardDescription>{t("hostGuard.description")}</CardDescription>
      </CardHeader>
      <CardContent className="space-y-4">
        {query.error ? <ErrorNotice error={query.error} onRetry={query.reload} compact />
          : !data ? <p className="text-sm text-muted-foreground">{t("hostGuard.loading")}</p>
          : (
            <>
              <div className="space-y-3">
                <label className="flex items-center justify-between gap-3 text-sm">
                  <span>{t("hostGuard.enabled")}</span>
                  <Switch checked={data.host.enabled} disabled={!canEdit || Boolean(busy)} aria-label={t("hostGuard.enabled")} onCheckedChange={(value) => update(value, data.host.auditd)} />
                </label>
                <div className="space-y-1">
                  <label className="flex items-center justify-between gap-3 text-sm">
                    <span>{t("hostGuard.auditd")}</span>
                    <Switch checked={data.host.auditd} disabled={!canEdit || Boolean(busy) || !data.host.enabled} aria-label={t("hostGuard.auditd")} onCheckedChange={(value) => update(data.host.enabled, value)} />
                  </label>
                  <p className="text-xs text-muted-foreground">{t("hostGuard.auditdHint")}</p>
                  {data.host.auditd && data.host.auditdError && <p role="status" className="rounded-md border border-warning/30 bg-warning/10 p-2 text-xs text-warning">{t("hostGuard.auditdError", { error: data.host.auditdError })}</p>}
                </div>
              </div>
              {error && <p role="alert" className="text-sm text-destructive">{error}</p>}
              <div className="space-y-2">
                <h3 className="text-sm font-medium">{t("hostGuard.dirs")}</h3>
                {data.dirs.length === 0 ? <p className="text-sm text-muted-foreground">{t("hostGuard.none")}</p> : (
                  <ul className="divide-y rounded-lg border">
                    {data.dirs.map((dir) => {
                      const kept = data.snapshots.filter((item) => item.path === dir.path);
                      const count = kept.length;
                      const last = kept.reduce((latest, item) => (item.at > latest ? item.at : latest), seen(dir.lastSnapshot) ? dir.lastSnapshot || "" : "");
                      return (
                        <li key={dir.path} className="flex flex-wrap items-center gap-2 px-3 py-2 text-sm">
                          <div className="min-w-48 flex-1 space-y-1">
                            <div className="flex min-w-0 flex-wrap items-center gap-2">
                              <span className="truncate font-mono" title={dir.path}>{dir.path}</span>
                              {dir.default && <Badge variant="outline">{t("hostGuard.isDefault")}</Badge>}
                              {dir.textOnly && <Badge variant="secondary">{t("hostGuard.textOnly")}</Badge>}
                            </div>
                            <p className="text-xs text-muted-foreground">
                              {count > 0 && last ? t("hostGuard.lastSnapshot", { time: formatTimestamp(last) }) : t("hostGuard.noSnapshot")}
                              {count > 0 ? " · " + t("hostGuard.snapshots", { n: count }) : ""}
                              {seen(dir.lastCheck) ? " · " + t("hostGuard.counted", { files: dir.files, size: formatBytes(dir.bytes) }) : ""}
                            </p>
                            {dir.error && <p className="text-xs text-warning">{errorText(dir.error)}</p>}
                          </div>
                          {canEdit && <Button size="sm" variant="outline" loading={busy === `snap:${dir.path}`} disabled={Boolean(busy) || !data.host.enabled} onClick={() => void send(`snap:${dir.path}`, "POST", `${path}/snapshot`, { path: dir.path }, t("hostGuard.snapshotDone"))}><Camera className="h-3.5 w-3.5" />{t("hostGuard.snapshotNow")}</Button>}
                          {canEdit && <Button size="sm" variant="ghost" disabled={Boolean(busy)} onClick={() => setRemoving(dir)}><Trash2 className="h-3.5 w-3.5" />{t("hostGuard.remove")}</Button>}
                        </li>
                      );
                    })}
                  </ul>
                )}
              </div>
              {canEdit && (
                <div className="space-y-2">
                  <div className="flex flex-wrap items-center gap-2">
                    <Input className="min-w-48 flex-1 font-mono" value={newPath} placeholder={t("hostGuard.addPlaceholder")} aria-label={t("hostGuard.addPath")} onChange={(event) => setNewPath(event.target.value)} />
                    <Button size="sm" variant="outline" loading={busy === "add"} disabled={!newPath.trim() || Boolean(busy)} onClick={() => void add()}><Plus className="h-3.5 w-3.5" />{t("hostGuard.add")}</Button>
                  </div>
                  <label className="flex items-center gap-2 text-xs text-muted-foreground">
                    <Checkbox checked={newTextOnly} onChange={(event) => setNewTextOnly(event.target.checked)} />
                    {t("hostGuard.addTextOnly")}
                  </label>
                </div>
              )}
            </>
          )}
      </CardContent>
      <Dialog open={Boolean(removing)} onOpenChange={(open) => { if (!open && !busy) setRemoving(null); }}>
        <DialogContent>
          <DialogHeader>
            <DialogTitle>{t("hostGuard.removeTitle", { path: removing?.path || "" })}</DialogTitle>
            <DialogDescription>{t("hostGuard.removeDescription")}</DialogDescription>
          </DialogHeader>
          <DialogFooter>
            <Button variant="outline" disabled={Boolean(busy)} onClick={() => setRemoving(null)}>{t("hostGuard.cancel")}</Button>
            <Button variant="destructive" loading={busy === "remove"} onClick={() => removing && void send("remove", "POST", `${path}/dirs/remove`, { path: removing.path }, t("hostGuard.saved")).then((ok) => ok && setRemoving(null))}>{t("hostGuard.remove")}</Button>
          </DialogFooter>
        </DialogContent>
      </Dialog>
    </Card>
  );
}

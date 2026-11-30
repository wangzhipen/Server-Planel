// A static site's staging copy (internal/sitestage): made, looked at on a port
// of its own, published over the live folder and taken back.
import { useCallback, useEffect, useState } from "react";
import { FolderOpen, Loader2, RefreshCw, Rocket, Trash2, Undo2 } from "lucide-react";
import { v8Api } from "@/api/v8";
import { useConfirm } from "@/components/confirm-dialog";
import { Badge } from "@/components/ui/badge";
import { Button } from "@/components/ui/button";
import { Dialog, DialogContent, DialogDescription, DialogHeader, DialogTitle } from "@/components/ui/dialog";
import { Field } from "@/components/ui/field";
import { Input } from "@/components/ui/input";
import { LoadingState } from "@/components/ui/states";
import { useToast } from "@/components/ui/toast";
import { errorMessage } from "@/errors";
import { useI18n } from "@/i18n";
import { formatBytes, formatTimestamp } from "@/lib/formatters";
import "@/i18n/pages/batch466";

type Change = { kind: "A" | "M" | "D"; path: string };
type Status = { root: string; sizeKb: number; exists: boolean; files: string; port: number; allow: string[]; createdAt: string; publishedAt: string; canRollback: boolean; drift: boolean; changeCount: number; changes: Change[] };
type Action = "create" | "configure" | "refresh" | "publish" | "rollback" | "remove";

const kinds = { A: "success", M: "warning", D: "danger" } as const;

export function SiteStagingDialog({ hostId, domain, onClose }: { hostId: string; domain: string; onClose: () => void }) {
  const { t } = useI18n();
  const { toast } = useToast();
  const [confirm, confirmDialog] = useConfirm();
  const [status, setStatus] = useState<Status | null>(null);
  const [port, setPort] = useState("8008");
  const [allow, setAllow] = useState("");
  const [busy, setBusy] = useState<Action | "load" | "">("load");
  const [problem, setProblem] = useState("");

  const show = useCallback((next: Status, form: boolean) => {
    setStatus(next);
    if (form && next.port) {
      setPort(String(next.port));
      setAllow(next.allow.join(" "));
    }
  }, []);
  const load = useCallback(async () => {
    setBusy("load");
    setProblem("");
    try {
      const response = await v8Api.call<{ status: Status }>("POST", "/api/v8/site-staging/status", { hostId, domain });
      show(response.status, true);
    } catch (error) {
      setProblem(errorMessage(error, t));
    } finally {
      setBusy("");
    }
  }, [hostId, domain, show, t]);
  useEffect(() => { void load(); }, [hostId, domain]);

  async function run(action: Action, force = false) {
    setBusy(action);
    setProblem("");
    try {
      const response = await v8Api.call<{ status: Status }>("POST", "/api/v8/site-staging/action", { hostId, domain, action, port: Number(port) || 0, allow: allow.split(/[\s,，]+/).filter(Boolean), force });
      show(response.status, action === "create" || action === "configure");
      toast(t(`staging.done_${action}`), domain);
    } catch (error) {
      setProblem(errorMessage(error, t));
    } finally {
      setBusy("");
    }
  }
  async function ask(action: Action, destructive = false) {
    const drift = action === "publish" && Boolean(status?.drift);
    const text = t(drift ? "staging.ask_drift" : `staging.ask_${action}`);
    if (await confirm(text, { title: t(`staging.title_${action}`), confirmLabel: t(`staging.${action}`), destructive: destructive || drift })) await run(action, drift);
  }
  const icon = (action: Action, shown: typeof Rocket) => {
    const Icon = busy === action ? Loader2 : shown;
    return <Icon className={busy === action ? "h-4 w-4 animate-spin" : "h-4 w-4"} />;
  };
  const working = Boolean(busy);
  const changedAddress = status?.exists && (String(status.port) !== port || status.allow.join(" ") !== allow.trim());

  return (
    <Dialog open onOpenChange={(open) => { if (!open && (!working || busy === "load")) onClose(); }}>
      <DialogContent className="max-w-2xl">
        {confirmDialog}
        <DialogHeader>
          <DialogTitle>{t("staging.title", { domain })}</DialogTitle>
          <DialogDescription>{t("staging.description")}</DialogDescription>
        </DialogHeader>
        <div className="space-y-4">
          {!status && busy === "load" && <LoadingState />}
          {status && (
            <>
              <div className="space-y-1 text-sm text-muted-foreground">
                <p className="break-all">{t("staging.live")} <span className="font-mono text-xs">{status.root}</span>{!status.exists && status.sizeKb ? ` · ${formatBytes(status.sizeKb * 1024)}` : ""}</p>
                {status.exists && <p className="break-all">{t("staging.copy")} <span className="font-mono text-xs">{status.files}</span></p>}
                {status.exists && <p>{status.createdAt ? t("staging.createdAt", { time: formatTimestamp(status.createdAt) }) : ""}{status.publishedAt ? ` · ${t("staging.publishedAt", { time: formatTimestamp(status.publishedAt) })}` : ""}</p>}
              </div>
              <div className="grid items-start gap-4 sm:grid-cols-2">
                <Field label={t("staging.port")} hint={t("staging.portHint", { port })}>
                  <Input type="number" min={1024} max={65535} value={port} onChange={(event) => setPort(event.target.value)} />
                </Field>
                <Field label={t("staging.allow")} hint={t("staging.allowHint")}>
                  <Input value={allow} maxLength={500} autoComplete="off" spellCheck={false} onChange={(event) => setAllow(event.target.value)} />
                </Field>
              </div>
              {!status.exists ? (
                <div className="flex flex-wrap gap-2">
                  <Button disabled={working || !port} onClick={() => void run("create")}>{icon("create", Rocket)}{t("staging.create")}</Button>
                  {status.canRollback && <Button variant="outline" disabled={working} onClick={() => void ask("rollback")}>{icon("rollback", Undo2)}{t("staging.rollback")}</Button>}
                </div>
              ) : (
                <>
                  {changedAddress && <Button size="sm" variant="outline" disabled={working || !port} onClick={() => void run("configure")}>{busy === "configure" && <Loader2 className="h-4 w-4 animate-spin" />}{t("staging.configure")}</Button>}
                  {status.drift && <p role="status" className="rounded-xl border border-warning/40 bg-warning/10 p-3 text-sm">{t("staging.drift")}</p>}
                  <div className="space-y-2">
                    <div className="flex items-center justify-between gap-2">
                      <p className="text-sm font-medium">{status.changeCount ? t("staging.changes", { count: status.changeCount }) : t("staging.same")}</p>
                      <Button size="sm" variant="ghost" disabled={working} onClick={() => void load()}><RefreshCw className={`h-4 w-4 ${busy === "load" ? "animate-spin" : ""}`} />{t("common.refresh")}</Button>
                    </div>
                    {status.changes.length > 0 && (
                      <ul className="max-h-56 divide-y overflow-auto rounded-lg border text-sm">
                        {status.changes.map((change) => (
                          <li key={`${change.kind} ${change.path}`} className="flex items-center gap-2 px-3 py-1.5">
                            <Badge variant={kinds[change.kind]} className="shrink-0 whitespace-nowrap">{t(`staging.kind${change.kind}`)}</Badge>
                            <span className="min-w-0 break-all font-mono text-xs">{change.path}</span>
                          </li>
                        ))}
                      </ul>
                    )}
                    {status.changeCount > status.changes.length && <p className="text-xs text-muted-foreground">{t("staging.more", { count: status.changes.length })}</p>}
                  </div>
                  <div className="flex flex-wrap gap-2">
                    <Button disabled={working || !status.changeCount} onClick={() => void ask("publish")}>{icon("publish", Rocket)}{t("staging.publish")}</Button>
                    <Button variant="outline" disabled={working} onClick={() => { window.dispatchEvent(new CustomEvent("server-panel:navigate", { detail: { path: `/hosts/${encodeURIComponent(hostId)}/files?path=${encodeURIComponent(status.files)}` } })); }}><FolderOpen className="h-4 w-4" />{t("staging.files")}</Button>
                    {status.canRollback && <Button variant="outline" disabled={working} onClick={() => void ask("rollback")}>{icon("rollback", Undo2)}{t("staging.rollback")}</Button>}
                    <Button variant="outline" disabled={working} onClick={() => void ask("refresh", true)}>{icon("refresh", RefreshCw)}{t("staging.refresh")}</Button>
                    <Button variant="outline" className="text-destructive" disabled={working} onClick={() => void ask("remove", true)}>{icon("remove", Trash2)}{t("staging.remove")}</Button>
                  </div>
                </>
              )}
            </>
          )}
          {problem && <p role="alert" className="break-words text-sm text-destructive">{problem}</p>}
        </div>
      </DialogContent>
    </Dialog>
  );
}

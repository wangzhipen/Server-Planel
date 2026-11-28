// The preview before a policy is applied: for each host, every setting of
// the version with its current and target value, changes first. Replaces a
// one-line summary that only named the changes (r391 optimisation 11).
import { Table, TableBody, TableCell, TableHead, TableHeader, TableRow } from "@/components/ui/table";
import "@/i18n/pages/policy-diff";
import "@/i18n/pages/security-policy";
import { useState } from "react";
import { Loader2, Send, Undo2 } from "lucide-react";
import { Badge } from "@/components/ui/badge";
import { Button } from "@/components/ui/button";
import { PlainButton } from "@/components/ui/plain-button";
import { useI18n } from "@/i18n";

export interface PolicyChange { setting: string; current: string; target: string }
export interface HostPreview { hostId: string; name: string; changes: PolicyChange[]; unchanged: PolicyChange[]; warnings: string[]; blockers: string[]; error?: string }
export interface PolicyPreview { version: number; rollback: boolean; hosts: HostPreview[] }

export interface DiffRow extends PolicyChange { changed: boolean }

/** Changes first, then the settings the host already has. */
export function diffRows(changes: PolicyChange[], unchanged: PolicyChange[], showSame: boolean): DiffRow[] {
  const rows = changes.map((change) => ({ ...change, changed: true }));
  return showSame ? [...rows, ...unchanged.map((item) => ({ ...item, changed: false }))] : rows;
}

/** Hosts that can take the version: no blocker and the preview could be read. */
export function runnableHosts(preview: PolicyPreview): string[] {
  return preview.hosts.filter((host) => !host.error && !host.blockers.length).map((host) => host.hostId);
}

export function PolicyDiffPanel({ preview, what, safeguards, busy, onApply, onCancel }: { preview: PolicyPreview; what: string; safeguards: string; busy: boolean; onApply: (hostIds: string[]) => void; onCancel: () => void }) {
  const { t } = useI18n();
  const runnable = runnableHosts(preview);
  return (
    <div className="space-y-3 rounded-lg border p-3 text-sm" role="alert">
      <p className="font-medium">{t(preview.rollback ? "policyDiff.rollbackTitle" : "policyDiff.title", { what, version: preview.version })}</p>
      {!runnable.length ? <p className="text-xs text-muted-foreground">{t("securityPolicy.nothingTitle")} · {t("securityPolicy.nothingHint")}</p> : null}
      {preview.hosts.map((host) => <HostDiff key={host.hostId} host={host} />)}
      {runnable.length ? <p className="text-xs text-muted-foreground">{safeguards}</p> : null}
      <div className="flex flex-wrap justify-end gap-2">
        <Button size="sm" variant="outline" onClick={onCancel}>{runnable.length ? t("policyDiff.cancel") : t("securityPolicy.dismiss")}</Button>
        {runnable.length ? <Button size="sm" variant="destructive" disabled={busy} onClick={() => onApply(runnable)}>{busy ? <Loader2 className="h-4 w-4 animate-spin" /> : preview.rollback ? <Undo2 className="h-4 w-4" /> : <Send className="h-4 w-4" />}{preview.rollback ? t("policyDiff.rollback", { version: preview.version }) : t("policyDiff.apply", { n: runnable.length })}</Button> : null}
      </div>
    </div>
  );
}

function HostDiff({ host }: { host: HostPreview }) {
  const { t } = useI18n();
  const [showSame, setShowSame] = useState(false);
  const blocked = Boolean(host.error || host.blockers.length);
  const rows = diffRows(host.changes, host.unchanged, showSame);
  return (
    <div className="rounded-md border">
      <div className="flex flex-wrap items-center gap-2 border-b bg-muted/40 px-3 py-1.5">
        <span className="font-medium">{host.name}</span>
        {blocked ? <Badge variant="danger">{t("policyDiff.skipped")}</Badge> : host.changes.length ? <Badge variant="warning">{t("policyDiff.changes", { n: host.changes.length })}</Badge> : <Badge variant="success">{t("policyDiff.noChanges")}</Badge>}
        {host.unchanged.length ? <PlainButton type="button" className="ml-auto text-xs text-primary" onClick={() => setShowSame((value) => !value)}>{showSame ? t("policyDiff.hideSame") : t("policyDiff.showSame", { n: host.unchanged.length })}</PlainButton> : null}
      </div>
      {host.error || host.blockers.length ? <p className="whitespace-pre-wrap break-words px-3 py-2 text-xs text-destructive">{host.error || host.blockers.join(" ")}</p> : null}
      {rows.length ? (
        <div className="overflow-x-auto">
          <Table dense>
            <TableHeader><TableRow><TableHead>{t("policyDiff.setting")}</TableHead><TableHead>{t("policyDiff.current")}</TableHead><TableHead>{t("policyDiff.target")}</TableHead></TableRow></TableHeader>
            <TableBody>
              {rows.map((row, index) => (
                <TableRow key={index} className={`${row.changed ? "" : "text-muted-foreground"}`}>
                  <TableCell>{row.setting}</TableCell>
                  <TableCell className="font-mono">{row.current || "—"}</TableCell>
                  <TableCell className={`font-mono ${row.changed ? "font-semibold text-foreground" : ""}`}>{row.changed ? `→ ${row.target}` : t("policyDiff.same")}</TableCell>
                </TableRow>
              ))}
            </TableBody>
          </Table>
        </div>
      ) : null}
      {host.warnings.map((warning, index) => <p key={index} className="border-t px-3 py-1.5 text-xs text-warning">⚠ {warning}</p>)}
    </div>
  );
}

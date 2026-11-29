// A group's "should look alike" check (O3): the daily switch, a check now,
// and the hosts that differed from the rest last time.
import { ErrorNotice } from "@/components/error-notice";
import { useState } from "react";
import { Loader2 } from "lucide-react";
import { v8Api } from "@/api/v8";
import { useI18n } from "@/i18n";
import "@/i18n/pages/changes";
import { stateSubject } from "@/pages/change-text";
import { stateValue } from "@/pages/host-state-compare";
import { useV8Query } from "@/hooks/use-v8-query";
import { errorMessage } from "@/errors";
import { formatTimestamp } from "@/lib/formatters";
import { useToast } from "@/components/ui/toast";
import { Button } from "@/components/ui/button";
import { Switch } from "@/components/ui/switch";
import { Dialog, DialogBody, DialogContent, DialogDescription, DialogHeader, DialogTitle } from "@/components/ui/dialog";

type T = (key: string, values?: Record<string, string | number>) => string;
type Entry = { category: string; key: string; value?: string; usual?: string; missing?: boolean; usualMissing?: boolean };
type Outlier = { hostId: string; name: string; count: number; entries: Entry[] };
export type GroupCheck = { groupId: string; enabled: boolean; checkedAt?: string; hosts: number; outliers: Outlier[]; error?: string };

const path = (groupId: string) => `/api/v8/host-groups/${encodeURIComponent(groupId)}/consistency`;

function entryValue(category: string, value: string | undefined, missing: boolean | undefined, t: T) {
  return missing ? t("changes.missingEntry") : stateValue(category, "value", value, t);
}

export function GroupConsistencyDialog({ groupId, groupName, open, onOpenChange }: { groupId: string; groupName: string; open: boolean; onOpenChange: (open: boolean) => void }) {
  const { t } = useI18n();
  const { toast } = useToast();
  const [busy, setBusy] = useState(false);
  const query = useV8Query<{ check: GroupCheck }>((signal) => v8Api.call("GET", path(groupId), undefined, { signal }), [groupId, open], { passSignal: true, enabled: open, dedupKey: `group-check:${groupId}` });
  const [override, setOverride] = useState<GroupCheck | null>(null);
  const check = override ?? query.data?.check;

  async function send(method: "PUT" | "POST", body?: unknown) {
    setBusy(true);
    try {
      const response = await v8Api.call<{ check: GroupCheck }>(method, method === "PUT" ? path(groupId) : `${path(groupId)}/check`, body);
      setOverride(response.check);
    } catch (error) {
      toast(t("changes.groupCheckFailed"), errorMessage(error, t));
    } finally {
      setBusy(false);
    }
  }

  return (
    <Dialog open={open} onOpenChange={(next) => { if (!next) setOverride(null); onOpenChange(next); }}>
      <DialogContent className="max-w-2xl">
        <DialogHeader>
          <DialogTitle>{t("changes.groupCheck")} · {groupName}</DialogTitle>
          <DialogDescription>{t("changes.groupCheckHint")}</DialogDescription>
        </DialogHeader>
        <DialogBody className="space-y-3">
          {query.error && !check ? <ErrorNotice error={query.error} onRetry={query.reload} compact /> : !check ? <div className="h-16 animate-pulse rounded-lg bg-muted/60" /> : (
            <GroupCheckView check={check} busy={busy} onToggle={(enabled) => void send("PUT", { enabled })} onRun={() => void send("POST")} />
          )}
        </DialogBody>
      </DialogContent>
    </Dialog>
  );
}

export function GroupCheckView({ check, busy, onToggle, onRun }: { check: GroupCheck; busy: boolean; onToggle: (enabled: boolean) => void; onRun: () => void }) {
  const { t } = useI18n();
  return (
    <>
      <div className="flex flex-wrap items-center gap-3 text-sm">
        <label className="flex items-center gap-2">
          <Switch checked={check.enabled} disabled={busy} onCheckedChange={onToggle} aria-label={t("changes.groupCheckOn")} />
          {t("changes.groupCheckOn")}
        </label>
        <Button size="sm" variant="outline" disabled={busy} onClick={onRun}>{busy && <Loader2 className="h-4 w-4 animate-spin" />}{t("changes.groupCheckRun")}</Button>
        <span className="ml-auto text-xs text-muted-foreground">{check.checkedAt ? t("changes.groupCheckAt", { at: formatTimestamp(check.checkedAt), n: check.hosts }) : t("changes.groupCheckNever")}</span>
      </div>
      {check.error && <p className="text-sm text-destructive">{check.error}</p>}
      {check.checkedAt && check.hosts < 2 ? <p className="text-sm text-muted-foreground">{t("changes.groupCheckTooFew")}</p> : check.checkedAt && !check.outliers.length ? (
        <p className="py-4 text-center text-sm text-muted-foreground">{t("changes.groupCheckSame")}</p>
      ) : (
        <div className="space-y-3">
          {check.outliers.map((outlier) => (
            <section key={outlier.hostId} className="rounded-lg border border-border/70 px-3 py-2">
              <p className="text-sm font-medium">{t("changes.groupCheckOutlier", { name: outlier.name || outlier.hostId, n: outlier.count })}</p>
              <ul className="mt-1 divide-y divide-border/60 text-sm">
                {outlier.entries.map((entry) => (
                  <li key={`${entry.category}:${entry.key}`} className="flex flex-wrap items-baseline gap-x-2 py-1.5">
                    <span className="min-w-0 break-all">{stateSubject(entry.category, entry.key, t)}</span>
                    <span className="text-xs text-muted-foreground">{entryValue(entry.category, entry.value, entry.missing, t)}</span>
                    {(entry.usual !== undefined || entry.usualMissing) && <span className="text-xs text-muted-foreground">· {t("changes.groupCheckUsual", { value: entryValue(entry.category, entry.usual, entry.usualMissing, t) })}</span>}
                  </li>
                ))}
              </ul>
            </section>
          ))}
        </div>
      )}
    </>
  );
}

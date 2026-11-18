// Asks for the object's name before a delete that keeps no recovery point
// (loaded by components/recovery-confirm-host on the first refusal).
import { useEffect, useRef, useState, type FormEvent } from "react";
import { Button } from "@/components/ui/button";
import { Dialog, DialogContent, DialogDescription, DialogFooter, DialogHeader, DialogTitle } from "@/components/ui/dialog";
import { Input } from "@/components/ui/input";
import { useI18n } from "@/i18n";
import { formatBytes, formatTimestamp } from "@/lib/formatters";
import type { RecoveryConfirmOpener, Unprotected } from "@/components/recovery-confirm-host";
import "@/i18n/pages/recycle-bin";

export function RecoveryConfirmDialog({ onReady }: { onReady: (open: RecoveryConfirmOpener | null) => void }) {
  const { t } = useI18n();
  const [refusal, setRefusal] = useState<Unprotected | null>(null);
  const [typed, setTyped] = useState("");
  const resolver = useRef<((name: string | null) => void) | null>(null);

  useEffect(() => {
    onReady((next) => new Promise<string | null>((resolve) => {
      resolver.current = resolve;
      setTyped("");
      setRefusal(next);
    }));
    return () => {
      onReady(null);
      resolver.current?.(null);
    };
  }, [onReady]);

  const finish = (name: string | null) => {
    setRefusal(null);
    resolver.current?.(name);
    resolver.current = null;
  };

  const object = refusal?.object || "";
  // The server accepts the full name or its last path element.
  const last = object.split("/").filter(Boolean).pop() || object;
  const matches = typed.trim() !== "" && (typed.trim() === object || typed.trim() === last);
  const values = { object, size: formatBytes(refusal?.size || 0), limit: formatBytes(refusal?.limit || 0), detail: refusal?.detail || "" };
  const reason = refusal?.reason === "total_limit" || refusal?.reason === "capture_failed" ? refusal.reason : "item_limit";

  const submit = (event: FormEvent) => {
    event.preventDefault();
    if (matches) finish(typed.trim());
  };

  return (
    <Dialog open={Boolean(refusal)} onOpenChange={(value) => { if (!value) finish(null); }}>
      <DialogContent>
        <form onSubmit={submit} className="space-y-4">
          <DialogHeader>
            <DialogTitle>{t("recycleBin.unprotectedTitle")}</DialogTitle>
            <DialogDescription>{t(`recycleBin.reason_${reason}`, values)}</DialogDescription>
          </DialogHeader>
          <p className="text-sm text-muted-foreground">{refusal?.latestBackupAt ? t("recycleBin.latestBackup", { time: formatTimestamp(refusal.latestBackupAt) }) : t("recycleBin.noBackup")}</p>
          <label className="block space-y-2 text-sm">
            <span>{t("recycleBin.typeName", { object })}</span>
            <Input className="font-mono" autoFocus autoComplete="off" spellCheck={false} value={typed} onChange={(event) => setTyped(event.target.value)} />
          </label>
          <DialogFooter>
            <Button type="button" variant="outline" onClick={() => finish(null)}>{t("recycleBin.cancel")}</Button>
            <Button type="submit" variant="destructive" disabled={!matches}>{t("recycleBin.deleteAnyway")}</Button>
          </DialogFooter>
        </form>
      </DialogContent>
    </Dialog>
  );
}

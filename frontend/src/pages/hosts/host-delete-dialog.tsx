// Deleting a host: lists what points at it and deletes the ticked items too.
import "@/i18n/pages/host-dependents";
import { useEffect, useState } from "react";
import { Loader2 } from "lucide-react";
import { Button } from "@/components/ui/button";
import { Checkbox } from "@/components/ui/checkbox";
import { Dialog, DialogContent, DialogDescription, DialogHeader, DialogTitle } from "@/components/ui/dialog";
import { useToast } from "@/components/ui/toast";
import { useI18n, listSep } from "@/i18n";
import { listHostDependents, removeHostDependents, type HostDependent, type HostDependentKind } from "@/lib/host-dependents";

const kindKey: Record<HostDependentKind, "hostDependents.kindBackup" | "hostDependents.kindMapping" | "hostDependents.kindAiTask" | "hostDependents.kindGitDeploy"> = {
  backup: "hostDependents.kindBackup",
  mapping: "hostDependents.kindMapping",
  aiTask: "hostDependents.kindAiTask",
  gitDeploy: "hostDependents.kindGitDeploy",
};

const itemKey = (item: HostDependent) => `${item.kind}:${item.id}`;

export function HostDeleteDialog({ hostId, hostName, busy, onCancel, onDelete }: { hostId: string | null; hostName: string; busy: boolean; onCancel: () => void; onDelete: (hostId: string) => Promise<boolean> }) {
  const { t } = useI18n();
  const { toast } = useToast();
  const [items, setItems] = useState<HostDependent[] | null>(null);
  const [ticked, setTicked] = useState<Set<string>>(new Set());
  useEffect(() => {
    setItems(null);
    if (!hostId) return;
    let current = true;
    void listHostDependents(hostId).then((found) => {
      if (!current) return;
      setItems(found);
      setTicked(new Set(found.map(itemKey)));
    });
    return () => { current = false; };
  }, [hostId]);

  const confirm = async () => {
    if (!hostId) return;
    const chosen = (items || []).filter((item) => ticked.has(itemKey(item)));
    if (!(await onDelete(hostId))) return;
    if (!chosen.length) return;
    const { removed, failed } = await removeHostDependents(chosen);
    if (failed.length) toast(t("hostDependents.notRemoved", { names: failed.map((item) => `${t(kindKey[item.kind])} ${item.name}`).join(listSep()) }));
    else toast(t("hostDependents.removed", { n: removed }));
  };

  return (
    <Dialog open={Boolean(hostId)} onOpenChange={(open) => { if (!open && !busy) onCancel(); }}>
      <DialogContent>
        <DialogHeader>
          <DialogTitle>{t("hostDependents.title", { name: hostName })}</DialogTitle>
          <DialogDescription>{t("core.confirmRemove")}</DialogDescription>
        </DialogHeader>
        <div className="space-y-2 text-sm">
          {items === null ? (
            <p className="flex items-center gap-2 text-muted-foreground"><Loader2 className="h-4 w-4 animate-spin" />{t("hostDependents.loading")}</p>
          ) : !items.length ? (
            <p className="text-muted-foreground">{t("hostDependents.none")}</p>
          ) : (
            <>
              <p>{t("hostDependents.found")}</p>
              <ul className="max-h-56 space-y-1 overflow-auto rounded-md border p-2">
                {items.map((item) => (
                  <li key={itemKey(item)}>
                    <label className="flex items-center gap-2">
                      <Checkbox checked={ticked.has(itemKey(item))} onChange={(event) => setTicked((value) => { const next = new Set(value); if (event.target.checked) next.add(itemKey(item)); else next.delete(itemKey(item)); return next; })} />
                      <span className="shrink-0 text-xs text-muted-foreground">{t(kindKey[item.kind])}</span>
                      <span className="min-w-0 truncate">{item.name}</span>
                    </label>
                  </li>
                ))}
              </ul>
              <p className="text-xs text-muted-foreground">{t("hostDependents.together")}</p>
            </>
          )}
        </div>
        <div className="flex justify-end gap-2">
          <Button variant="outline" disabled={busy} onClick={onCancel}>{t("common.cancel")}</Button>
          <Button variant="destructive" disabled={busy || items === null} onClick={() => void confirm().finally(onCancel)}>
            {busy && <Loader2 className="h-4 w-4 animate-spin" />}
            {t("core.delete")}
          </Button>
        </div>
      </DialogContent>
    </Dialog>
  );
}

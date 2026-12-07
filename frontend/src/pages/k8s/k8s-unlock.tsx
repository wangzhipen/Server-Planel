import { uiLocale } from "@/lib/formatters";
import { useState } from "react";
import { LockKeyhole, LockKeyholeOpen } from "lucide-react";

import { v8Api } from "@/api/v8";
import { Button } from "@/components/ui/button";
import { useToast } from "@/components/ui/toast";
import { errorMessage } from "@/errors";
import { localize, useI18n } from "@/i18n";
import "@/i18n/pages/k8s-unlock";
import { translate } from "@/i18n";

/** Namespaces the panel keeps read-only until an administrator unlocks them. */
export const SYSTEM_NAMESPACES = new Set(["kube-system", "kube-public", "kube-node-lease", "server-panel-system"]);

// When each unlock ends, per cluster and namespace (the server keeps the
// real state; this only lets the banner show it after a remount).
const unlocks = new Map<string, number>();

export const isSystemLockError = (message: string) => /system namespace .* is read-only/i.test(message);

export async function unlockNamespace(clusterId: string, namespace: string, minutes = 15) {
  const response = await v8Api.unlockK8sNamespace(clusterId, { namespace, minutes });
  if (!response.success) throw new Error((response as { message?: string }).message || "unlock failed");
  const until = Date.parse(String(response.until || "")) || Date.now() + minutes * 60_000;
  unlocks.set(`${clusterId}/${namespace}`, until);
  return until;
}

const clock = (time: number) => new Date(time).toLocaleTimeString(uiLocale(), { hour: "2-digit", minute: "2-digit" });

/** A notice on objects in system namespaces: they are read-only, and an
 * administrator can unlock the namespace for a while to change them. */
export function SystemNamespaceLock({ clusterId, namespace, admin }: { clusterId: string; namespace: string; admin: boolean }) {
  const { t } = useI18n();
  const { toast } = useToast();
  const [until, setUntil] = useState(() => unlocks.get(`${clusterId}/${namespace}`) || 0);
  const [busy, setBusy] = useState(false);
  if (!SYSTEM_NAMESPACES.has(namespace)) return null;
  const open = until > Date.now();
  const unlock = async () => {
    setBusy(true);
    try {
      setUntil(await unlockNamespace(clusterId, namespace));
      toast(translate("k8sUnlock.unlockedFor15Minutes", { ns: namespace }));
    } catch (reason) {
      toast(translate("k8sUnlock.unlockFailed"), errorMessage(reason, t));
    } finally {
      setBusy(false);
    }
  };
  return (
    <div className={`flex flex-wrap items-center gap-2 rounded-md px-3 py-2 text-xs ${open ? "bg-warning/10 text-warning" : "bg-muted/60 text-muted-foreground"}`}>
      {open ? <LockKeyholeOpen className="h-3.5 w-3.5 shrink-0" /> : <LockKeyhole className="h-3.5 w-3.5 shrink-0" />}
      <span className="min-w-0 flex-1">
        {open
          ? translate("k8sUnlock.isUnlockedUntil", { ns: namespace, time: clock(until) })
          : admin
            ? translate("k8sUnlock.isASystemNamespace", { ns: namespace })
            : translate("k8sUnlock.isASystemNamespace2", { ns: namespace })}
      </span>
      {admin && !open && <Button size="sm" variant="outline" className="h-7" disabled={busy} onClick={() => void unlock()}>{translate("k8sUnlock.unlockFor15Min")}</Button>}
    </div>
  );
}

import { uiLocale } from "@/lib/formatters";
import { useState } from "react";
import { LockKeyhole, LockKeyholeOpen } from "lucide-react";

import { v8Api } from "@/api/v8";
import { Button } from "@/components/ui/button";
import { useToast } from "@/components/ui/toast";
import { errorMessage } from "@/errors";
import { localize, useI18n } from "@/i18n";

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
      toast(localize("已解锁 {ns} 15 分钟", "{ns} unlocked for 15 minutes", { ns: namespace }));
    } catch (reason) {
      toast(localize("解锁失败", "Unlock failed"), errorMessage(reason, t));
    } finally {
      setBusy(false);
    }
  };
  return (
    <div className={`flex flex-wrap items-center gap-2 rounded-md px-3 py-2 text-xs ${open ? "bg-warning/10 text-warning" : "bg-muted/60 text-muted-foreground"}`}>
      {open ? <LockKeyholeOpen className="h-3.5 w-3.5 shrink-0" /> : <LockKeyhole className="h-3.5 w-3.5 shrink-0" />}
      <span className="min-w-0 flex-1">
        {open
          ? localize("{ns} 已临时解锁，{time} 前可以修改和删除其中的对象。", "{ns} is unlocked until {time}.", { ns: namespace, time: clock(until) })
          : admin
            ? localize("{ns} 是系统命名空间，默认只读，防止误改集群组件。需要修改时先临时解锁。", "{ns} is a system namespace, read-only to protect cluster components. Unlock it for a while to change it.", { ns: namespace })
            : localize("{ns} 是系统命名空间，只有管理员临时解锁后才能修改。", "{ns} is a system namespace; only an administrator can unlock it.", { ns: namespace })}
      </span>
      {admin && !open && <Button size="sm" variant="outline" className="h-7" disabled={busy} onClick={() => void unlock()}>{localize("临时解锁 15 分钟", "Unlock for 15 min")}</Button>}
    </div>
  );
}

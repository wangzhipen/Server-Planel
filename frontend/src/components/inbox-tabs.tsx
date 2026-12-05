// 待处理: alerts, notifications and background tasks are one entry in the
// navigation; their pages share this tab strip.
import type { ReactNode } from "react";
import { ModuleTabs } from "@/components/ui/module-tabs";
import { useI18n } from "@/i18n";
import { useNavGroups } from "@/components/sidebar";
import "@/i18n/pages/inbox";

export type InboxTab = "alerts" | "notifications" | "tasks";

export function InboxFrame({ active, onNavigate, children }: { active: InboxTab; onNavigate: (path: string) => void; children: ReactNode }) {
  const { t } = useI18n();
  // An auditor has only the notifications page; no strip then.
  const shown = useNavGroups().some((group) => group.keys.includes("inbox"));
  if (!shown) return <>{children}</>;
  return (
    <div className="flex min-h-0 flex-col gap-3">
      <div className="px-4 pt-3 sm:px-6">
        <ModuleTabs<InboxTab> label={t("inbox.label")} value={active} onValueChange={(key) => onNavigate(`/${key}`)}
          items={[
            { value: "alerts", label: t("inbox.alerts") },
            { value: "notifications", label: t("inbox.notifications") },
            { value: "tasks", label: t("inbox.tasks") },
          ]} />
      </div>
      <div className="min-h-0 flex-1">{children}</div>
    </div>
  );
}

// The sensitive abilities a panel's pages may use on this computer without
// asking again, each revocable (the client asks natively the next time).
import "@/i18n/pages/desktop-grants";
import { ShieldCheck } from "lucide-react";
import { Button } from "@/components/ui/button";
import { useI18n } from "@/i18n";
import { desktopPost } from "@/lib/desktop";
import type { NativePanel } from "@/desktop/native";

const known = new Set(["shell", "files", "launch", "lab"]);

export function PanelGrants({ panel }: { panel: NativePanel }) {
  const { t } = useI18n();
  const grants = (panel.grants || []).filter((item) => known.has(item));
  return (
    <div className="space-y-2">
      <p className="flex items-center gap-1.5 text-body-sm font-medium"><ShieldCheck className="h-3.5 w-3.5 text-muted-foreground" />{t("desktopGrants.title")}</p>
      <p className="text-xs text-muted-foreground">{grants.length ? t("desktopGrants.hint") : t("desktopGrants.none")}</p>
      {grants.length > 0 && (
        <ul className="space-y-1">
          {grants.map((item) => (
            <li key={item} className="flex items-center justify-between gap-2 rounded-md border px-3 py-1.5 text-sm">
              <span className="min-w-0 truncate">{t(`desktopGrants.${item}`)}</span>
              <Button type="button" size="sm" variant="ghost" onClick={() => desktopPost({ t: "grantRevoke", id: panel.id, key: item })}>{t("desktopGrants.revoke")}</Button>
            </li>
          ))}
        </ul>
      )}
    </div>
  );
}

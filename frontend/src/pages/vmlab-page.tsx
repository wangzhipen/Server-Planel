import { ModuleTabs } from "@/components/ui/module-tabs";
import { lazy, Suspense, useState } from "react";
import { Download, Loader2 } from "lucide-react";
import { Card, CardContent } from "@/components/ui/card";
import { Tabs, TabsContent } from "@/components/ui/tabs";
import { useI18n } from "@/i18n";
import { isDesktop } from "@/lib/desktop";

const DesktopVMLab = lazy(() => import("@/pages/vmlab-desktop").then((m) => ({ default: m.DesktopVMLab })));
const RemoteComputers = lazy(() => import("@/pages/vmlab-remote").then((m) => ({ default: m.RemoteComputers })));
const ServerVMLab = lazy(() => import("@/pages/vmlab-server").then((m) => ({ default: m.ServerVMLab })));

// Two labs: machines on this computer (the client runs them with QEMU) and
// machines on a panel server (KVM). The web page can only offer the second.
export function VMLabPage({ onNavigate }: { onNavigate: (path: string) => void }) {
  const { t, tx } = useI18n();
  const desktop = isDesktop();
  const [tab, setTab] = useState(() => {
    try { return window.localStorage.getItem("server-panel-vmlab-tab") || (desktop ? "local" : "server"); } catch { return desktop ? "local" : "server"; }
  });
  const choose = (next: string) => {
    setTab(next);
    try { window.localStorage.setItem("server-panel-vmlab-tab", next); } catch { /* not kept */ }
  };
  const fallback = <div className="flex items-center justify-center py-16 text-sm text-muted-foreground"><Loader2 className="mr-2 h-4 w-4 animate-spin" />{tx("正在加载虚拟机实验室…", "Loading VM Lab…")}</div>;
  return (
    <Tabs value={tab} onValueChange={choose}>
      <ModuleTabs label={t("moduleTabs.vmlab")} value={tab} onValueChange={choose} items={[{ value: "local", label: tx("这台电脑", "This computer") }, { value: "server", label: tx("服务器", "Server") }]} />
      <TabsContent value="local">
        <Suspense fallback={fallback}>
          {desktop ? <DesktopVMLab onNavigate={onNavigate} /> : (
            <div className="space-y-4"><RemoteComputers onNavigate={onNavigate} />
            <Card><CardContent className="space-y-2 p-5 text-sm">
              <p className="font-medium">{tx("在 Windows 客户端里使用", "Use it in the Windows client")}</p>
              <p className="text-muted-foreground">{tx("本机虚拟机运行在你自己的电脑上，需要用面板的 Windows 客户端打开这个页面。", "Machines on your own computer run through the panel's Windows client; open this page there.")}</p>
              <a href="/desktop/ServerPanel.exe" className="inline-flex h-8 items-center gap-1.5 rounded-lg border px-3 text-sm font-medium hover:bg-accent"><Download className="h-4 w-4" />{tx("下载 Windows 客户端", "Download Windows client")}</a>
            </CardContent></Card></div>
          )}
        </Suspense>
      </TabsContent>
      <TabsContent value="server"><Suspense fallback={fallback}><ServerVMLab onNavigate={onNavigate} /></Suspense></TabsContent>
    </Tabs>
  );
}

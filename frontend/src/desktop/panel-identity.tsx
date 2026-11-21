import { useEffect, useRef, useState, type ReactNode } from "react";
import { Activity, Boxes, Database, Globe, Globe2, HardDriveDownload, ImagePlus, Layers, ShieldCheck, Sparkles, TerminalSquare, Trash2 } from "lucide-react";
import { Button } from "@/components/ui/button";
import { Dialog, DialogContent, DialogDescription, DialogFooter, DialogHeader, DialogTitle } from "@/components/ui/dialog";
import { useI18n } from "@/i18n";
import { clientVersionLabel, desktopPost } from "@/lib/desktop";
import { cn } from "@/lib/utils";
import { PanelAddresses } from "@/desktop/panel-address";
import { PanelGrants } from "@/desktop/panel-grants";
import type { NativePanel } from "@/desktop/native";
import { Input } from "@/components/ui/input";

/** A panel's own picture, or the client's mark when it has none. */
export function PanelMark({ icon, size = 24, className }: { icon?: string; size?: number; className?: string }) {
  const [broken, setBroken] = useState(false);
  useEffect(() => setBroken(false), [icon]);
  const style = { width: size, height: size, borderRadius: Math.round(size * 0.29) };
  if (icon && !broken) return <img src={icon} alt="" draggable={false} onError={() => setBroken(true)} className={cn("shrink-0 object-cover", className)} style={style} />;
  return <span className={cn("dt-brand-mark", className)} style={style}><Layers style={{ width: size * 0.6, height: size * 0.6 }} strokeWidth={2.4} /></span>;
}

export function panelTitle(panel: Pick<NativePanel, "name" | "url">) {
  return panel.name || panel.url.replace(/^https?:\/\//, "");
}

const iconSize = 96;
const iconLimit = 40 << 10;

/** Any picture becomes a small square kept in the client's own settings. */
export function squareIcon(file: File) {
  return new Promise<string>((resolve, reject) => {
    const url = URL.createObjectURL(file);
    const image = new Image();
    image.onerror = () => { URL.revokeObjectURL(url); reject(new Error("unreadable")); };
    image.onload = () => {
      URL.revokeObjectURL(url);
      const side = Math.min(image.naturalWidth, image.naturalHeight);
      const canvas = document.createElement("canvas");
      canvas.width = canvas.height = iconSize;
      const context = canvas.getContext("2d");
      if (!side || !context) { reject(new Error("unreadable")); return; }
      context.imageSmoothingQuality = "high";
      context.drawImage(image, (image.naturalWidth - side) / 2, (image.naturalHeight - side) / 2, side, side, 0, 0, iconSize, iconSize);
      const png = canvas.toDataURL("image/png");
      const small = png.length <= iconLimit ? png : canvas.toDataURL("image/webp", 0.82);
      if (small.length > iconLimit || !small.startsWith("data:image/")) { reject(new Error("large")); return; }
      resolve(small);
    };
    image.src = url;
  });
}

/** Name, picture and addresses of one panel; they change everywhere at once. */
export function PanelIdentityDialog({ panel, onClose }: { panel: NativePanel | null; onClose: () => void }) {
  const { tx } = useI18n();
  const [name, setName] = useState("");
  const [icon, setIcon] = useState("");
  const [error, setError] = useState("");
  const picker = useRef<HTMLInputElement>(null);
  useEffect(() => {
    setName(panel?.name || "");
    setIcon(panel?.icon || "");
    setError("");
  }, [panel?.id]);// eslint-disable-line react-hooks/exhaustive-deps
  const choose = async (file?: File) => {
    if (!file) return;
    setError("");
    if (file.size > 20 << 20) { setError(tx("图片太大，请选一张 20 MB 以内的。", "That picture is too large; choose one under 20 MB.")); return; }
    try {
      setIcon(await squareIcon(file));
    } catch {
      setError(tx("打不开这张图片，请换一张 PNG、JPG、WebP 或 SVG。", "That picture can't be opened; try a PNG, JPG, WebP or SVG."));
    }
  };
  const save = () => {
    if (panel) desktopPost({ t: "panelEdit", id: panel.id, name: name.trim(), icon });
    onClose();
  };
  return (
    <Dialog open={!!panel} onOpenChange={(open) => { if (!open) onClose(); }}>
      <DialogContent className="max-w-md overflow-y-auto">
        <DialogHeader>
          <DialogTitle>{tx("名称、图标和地址", "Name, picture and addresses")}</DialogTitle>
          <DialogDescription>{tx("只保存在这台电脑上，不影响面板本身。", "Kept on this computer only; the panel itself doesn't change.")}</DialogDescription>
        </DialogHeader>
        <form id="panel-identity" onSubmit={(event) => { event.preventDefault(); save(); }} className="space-y-4">
          <div className="flex items-center gap-3">
            <PanelMark icon={icon} size={56} />
            <div className="flex flex-wrap gap-2">
              <Button type="button" size="sm" variant="outline" onClick={() => picker.current?.click()}><ImagePlus className="h-3.5 w-3.5" />{tx("选择图片", "Choose picture")}</Button>
              {icon && <Button type="button" size="sm" variant="ghost" onClick={() => { setIcon(""); setError(""); }}><Trash2 className="h-3.5 w-3.5" />{tx("恢复默认", "Use default")}</Button>}
            </div>
            <Input ref={picker} type="file" accept=".png,.jpg,.jpeg,.webp,.gif,.svg,.ico" className="hidden" onChange={(event) => { void choose(event.target.files?.[0]); event.target.value = ""; }} />
          </div>
          {error && <p role="alert" className="dt-form-error">{error}</p>}
          <label className="dt-field">
            <span>{tx("名称", "Name")}</span>
            <Input className="w-auto" autoFocus value={name} maxLength={40} placeholder={panel ? panel.url.replace(/^https?:\/\//, "") : ""} onChange={(event) => setName(event.target.value)} />
          </label>
          <p className="text-xs text-muted-foreground">{tx("名称留空时显示地址。", "Leave the name empty to show the address.")}</p>
        </form>
        {panel && <PanelAddresses panel={panel} />}
        {panel && <PanelGrants panel={panel} />}
        <DialogFooter>
          <Button type="button" variant="ghost" onClick={onClose}>{tx("取消", "Cancel")}</Button>
          <Button type="submit" form="panel-identity">{tx("保存", "Save")}</Button>
        </DialogFooter>
      </DialogContent>
    </Dialog>
  );
}

/** The window before the workspace: what the panel and the client do on the
 * left, kept dense so it fits a small window, and the form on the right. */
export function AuthLayout({ children, panel }: { children: ReactNode; panel?: { name: string; url: string; icon?: string } }) {
  const { tx } = useI18n();
  const version = clientVersionLabel();
  const modules = [
    { icon: Activity, title: tx("监控与告警", "Monitoring and alerts"), text: tx("CPU、内存、磁盘、三网延迟，邮件、钉钉等通知", "CPU, memory, disk, network lines; mail and chat alerts") },
    { icon: TerminalSquare, title: tx("终端、文件、远程桌面", "Terminal, files, desktop"), text: tx("多标签并排，断线自动重连", "Side by side in tabs, reconnecting by themselves") },
    { icon: Globe2, title: tx("网站与证书", "Sites and certificates"), text: tx("一键建站、反向代理、SSL 自动续期", "Sites, reverse proxies, SSL renewed for you") },
    { icon: Database, title: tx("数据库", "Databases"), text: tx("MySQL、PostgreSQL、Redis 管理与查询", "MySQL, PostgreSQL and Redis, browse and query") },
    { icon: Boxes, title: tx("容器与 K8s", "Containers and K8s"), text: tx("Docker、Compose、集群工作负载与事件", "Docker, Compose, cluster workloads and events") },
    { icon: ShieldCheck, title: tx("安全中心", "Security center"), text: tx("防火墙、SSH 防爆破、登录审计", "Firewall, SSH brute-force guard, sign-in audit") },
    { icon: HardDriveDownload, title: tx("备份与恢复", "Backups"), text: tx("定时备份，S3 / SFTP 异地保存", "Scheduled, kept offsite on S3 or SFTP") },
    { icon: Sparkles, title: tx("AI 助手", "AI assistant"), text: tx("排查故障、写脚本，一句话建站部署", "Troubleshoots, writes scripts, builds and deploys") },
  ];
  const extras = [tx("托盘告警提醒", "Tray alerts"), tx("同时管理多个面板", "Several panels"), tx("本机终端", "Local terminal"), tx("拖拽上传下载", "Drag-and-drop files"), tx("自动更新", "Updates itself")];
  return (
    <div className="dt-auth">
      <aside className="dt-auth-side" aria-hidden={false}>
        <div className="dt-auth-brand">
          <PanelMark icon={panel?.icon} size={panel ? 40 : 34} />
          <div className="min-w-0">
            <p className="truncate text-title font-semibold">{panel ? panelTitle(panel) : "Server Panel"}</p>
            {panel && panelTitle(panel) !== panel.url.replace(/^https?:\/\//, "") ? <p className="flex items-center gap-1 truncate text-xs text-muted-foreground"><Globe className="h-3 w-3 shrink-0" />{panel.url.replace(/^https?:\/\//, "")}</p> : <p className="text-xs text-muted-foreground">{tx("轻量的个人服务器面板", "A light personal server panel")}</p>}
          </div>
        </div>
        <div className="dt-auth-copy">
          <h2>{tx("你的服务器，都在手边", "Your servers, right at hand")}</h2>
          <p className="dt-auth-lead">{tx("在主机上装好 Agent，就能在这里看状态、开终端、管网站和容器，出了问题会第一时间告诉你，并给出修复建议。", "Install the Agent on a host and you can watch it, open a terminal and run its sites and containers from here; when something breaks you hear about it first, with a suggested fix.")}</p>
          <ul className="dt-auth-modules">
            {modules.map((item) => (
              <li key={item.title}>
                <span className="dt-auth-feature-icon"><item.icon className="h-3.5 w-3.5" /></span>
                <div className="min-w-0"><p className="font-medium">{item.title}</p><p className="text-muted-foreground">{item.text}</p></div>
              </li>
            ))}
          </ul>
          <div className="dt-auth-extras">
            <p>{tx("客户端独有", "Only in the client")}</p>
            <div>{extras.map((item) => <span key={item}><Layers className="h-3 w-3" />{item}</span>)}</div>
          </div>
        </div>
        <p className="dt-auth-foot">Server Panel{version ? ` ${version}` : ""} · {tx("登录信息只保存在这台电脑", "Sign-ins stay on this computer")}</p>
      </aside>
      <main className="dt-auth-main">
        {children}
        <AuthTips />
      </main>
    </div>
  );
}

/** A few lines under the form that answer the first questions people have. */
function AuthTips() {
  const { tx } = useI18n();
  const tips = [
    [tx("第一次用？", "First time?"), tx("用安装面板时设置的管理员账号登录；其他人的账号由管理员在面板里添加。", "Sign in with the administrator set up when the panel was installed; an administrator adds accounts for others.")],
    [tx("手机扫码", "Phone sign-in"), tx("已在手机浏览器登录面板时，选「扫码登录」，用手机扫一下就能进来。", "Signed in on your phone? Choose QR code and scan it with the phone.")],
    [tx("快捷键", "Shortcuts"), tx("登录后按 Ctrl+K 搜索主机和页面，F12 打开下拉终端，Ctrl+T 新建标签。", "After signing in, Ctrl+K finds hosts and pages, F12 drops down a terminal, Ctrl+T opens a tab.")],
  ];
  return (
    <dl className="dt-auth-tips">
      {tips.map(([title, text]) => <div key={title}><dt>{title}</dt><dd>{text}</dd></div>)}
    </dl>
  );
}

import { useEffect, useRef, useState, type ReactNode } from "react";
import { Globe, ImagePlus, Layers, Server, Sparkles, TerminalSquare, Trash2 } from "lucide-react";
import { Button } from "@/components/ui/button";
import { Dialog, DialogContent, DialogDescription, DialogFooter, DialogHeader, DialogTitle } from "@/components/ui/dialog";
import { useI18n } from "@/i18n";
import { desktopPost } from "@/lib/desktop";
import { cn } from "@/lib/utils";
import { PanelAddresses } from "@/desktop/panel-address";
import type { NativePanel } from "@/desktop/native";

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
      <DialogContent className="top-[calc(50%+29px)] max-h-[calc(100dvh-74px)] max-w-md overflow-y-auto">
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
            <input ref={picker} type="file" accept="image/*" className="hidden" onChange={(event) => { void choose(event.target.files?.[0]); event.target.value = ""; }} />
          </div>
          {error && <p role="alert" className="dt-form-error">{error}</p>}
          <label className="dt-field">
            <span>{tx("名称", "Name")}</span>
            <input autoFocus value={name} maxLength={40} placeholder={panel ? panel.url.replace(/^https?:\/\//, "") : ""} onChange={(event) => setName(event.target.value)} />
          </label>
          <p className="text-xs text-muted-foreground">{tx("名称留空时显示地址。", "Leave the name empty to show the address.")}</p>
        </form>
        {panel && <PanelAddresses panel={panel} />}
        <DialogFooter>
          <Button type="button" variant="ghost" onClick={onClose}>{tx("取消", "Cancel")}</Button>
          <Button type="submit" form="panel-identity">{tx("保存", "Save")}</Button>
        </DialogFooter>
      </DialogContent>
    </Dialog>
  );
}

/** The window before the workspace: the client on the left, the form on the right. */
export function AuthLayout({ children, panel }: { children: ReactNode; panel?: { name: string; url: string; icon?: string } }) {
  const { tx } = useI18n();
  const version = window.__SP_DESKTOP__?.version;
  const features = [
    { icon: Server, title: tx("一个窗口管好所有主机", "Every host in one window"), text: tx("监控、网站、数据库、容器和告警都在这里", "Monitoring, sites, databases, containers and alerts") },
    { icon: TerminalSquare, title: tx("终端、文件和远程桌面", "Terminal, files and remote desktop"), text: tx("多标签并排打开，断线自动重连", "Side by side in tabs, reconnecting by themselves") },
    { icon: Sparkles, title: tx("能动手的 AI", "An AI that gets things done"), text: tx("联网查资料、写代码，一句话做网站并部署", "Searches the web, writes code, builds and deploys a site from one sentence") },
  ];
  return (
    <div className="dt-auth">
      <aside className="dt-auth-side" aria-hidden={false}>
        <svg className="dt-auth-art" viewBox="0 0 400 120" preserveAspectRatio="none" aria-hidden="true">
          <path d="M0 78 C 50 50, 90 96, 140 70 S 230 22, 280 44 S 360 16, 400 6" fill="none" stroke="currentColor" strokeOpacity="0.3" strokeWidth="2" vectorEffect="non-scaling-stroke" />
          <path d="M0 108 C 60 88, 100 116, 160 94 S 260 66, 310 80 S 380 58, 400 50" fill="none" stroke="currentColor" strokeOpacity="0.15" strokeWidth="2" vectorEffect="non-scaling-stroke" />
        </svg>
        <div className="dt-auth-brand">
          <PanelMark icon={panel?.icon} size={panel ? 44 : 36} />
          <div className="min-w-0">
            <p className="truncate text-[15px] font-semibold">{panel ? panelTitle(panel) : "Server Panel"}</p>
            {panel && panelTitle(panel) !== panel.url.replace(/^https?:\/\//, "") && <p className="flex items-center gap-1 truncate text-xs text-muted-foreground"><Globe className="h-3 w-3 shrink-0" />{panel.url.replace(/^https?:\/\//, "")}</p>}
          </div>
        </div>
        <div className="dt-auth-copy">
          <h2>{tx("你的服务器，都在手边", "Your servers, right at hand")}</h2>
          <ul>
            {features.map((feature) => (
              <li key={feature.title}>
                <span className="dt-auth-feature-icon"><feature.icon className="h-4 w-4" /></span>
                <div className="min-w-0"><p className="font-medium">{feature.title}</p><p className="text-muted-foreground">{feature.text}</p></div>
              </li>
            ))}
          </ul>
        </div>
        <p className="dt-auth-foot">Server Panel{version ? ` ${version}` : ""}</p>
      </aside>
      <main className="dt-auth-main">{children}</main>
    </div>
  );
}

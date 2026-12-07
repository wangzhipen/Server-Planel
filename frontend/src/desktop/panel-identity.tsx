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
import "@/i18n/pages/panel-identity";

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
  const { t } = useI18n();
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
    if (file.size > 20 << 20) { setError(t("panelIdentity.thatPictureIsToo")); return; }
    try {
      setIcon(await squareIcon(file));
    } catch {
      setError(t("panelIdentity.thatPictureCanT"));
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
          <DialogTitle>{t("panelIdentity.namePictureAndAddresses")}</DialogTitle>
          <DialogDescription>{t("panelIdentity.keptOnThisComputer")}</DialogDescription>
        </DialogHeader>
        <form id="panel-identity" onSubmit={(event) => { event.preventDefault(); save(); }} className="space-y-4">
          <div className="flex items-center gap-3">
            <PanelMark icon={icon} size={56} />
            <div className="flex flex-wrap gap-2">
              <Button type="button" size="sm" variant="outline" onClick={() => picker.current?.click()}><ImagePlus className="h-3.5 w-3.5" />{t("panelIdentity.choosePicture")}</Button>
              {icon && <Button type="button" size="sm" variant="ghost" onClick={() => { setIcon(""); setError(""); }}><Trash2 className="h-3.5 w-3.5" />{t("panelIdentity.useDefault")}</Button>}
            </div>
            <Input ref={picker} type="file" accept=".png,.jpg,.jpeg,.webp,.gif,.svg,.ico" className="hidden" onChange={(event) => { void choose(event.target.files?.[0]); event.target.value = ""; }} />
          </div>
          {error && <p role="alert" className="dt-form-error">{error}</p>}
          <label className="dt-field">
            <span>{t("panelIdentity.name")}</span>
            <Input className="w-auto" autoFocus value={name} maxLength={40} placeholder={panel ? panel.url.replace(/^https?:\/\//, "") : ""} onChange={(event) => setName(event.target.value)} />
          </label>
          <p className="text-xs text-muted-foreground">{t("panelIdentity.leaveTheNameEmpty")}</p>
        </form>
        {panel && <PanelAddresses panel={panel} />}
        {panel && <PanelGrants panel={panel} />}
        <DialogFooter>
          <Button type="button" variant="ghost" onClick={onClose}>{t("panelIdentity.cancel")}</Button>
          <Button type="submit" form="panel-identity">{t("panelIdentity.save")}</Button>
        </DialogFooter>
      </DialogContent>
    </Dialog>
  );
}

/** The window before the workspace: what the panel and the client do on the
 * left, kept dense so it fits a small window, and the form on the right. */
export function AuthLayout({ children, panel }: { children: ReactNode; panel?: { name: string; url: string; icon?: string } }) {
  const { t } = useI18n();
  const version = clientVersionLabel();
  const modules = [
    { icon: Activity, title: t("panelIdentity.monitoringAndAlerts"), text: t("panelIdentity.cpuMemoryDiskNetwork") },
    { icon: TerminalSquare, title: t("panelIdentity.terminalFilesDesktop"), text: t("panelIdentity.sideBySideIn") },
    { icon: Globe2, title: t("panelIdentity.sitesAndCertificates"), text: t("panelIdentity.sitesReverseProxiesSsl") },
    { icon: Database, title: t("panelIdentity.databases"), text: t("panelIdentity.mysqlPostgresqlAndRedis") },
    { icon: Boxes, title: t("panelIdentity.containersAndK8s"), text: t("panelIdentity.dockerComposeClusterWorkloads") },
    { icon: ShieldCheck, title: t("panelIdentity.securityCenter"), text: t("panelIdentity.firewallSshBruteForce") },
    { icon: HardDriveDownload, title: t("panelIdentity.backups"), text: t("panelIdentity.scheduledKeptOffsiteOn") },
    { icon: Sparkles, title: t("panelIdentity.aiAssistant"), text: t("panelIdentity.troubleshootsWritesScriptsBuilds") },
  ];
  const extras = [t("panelIdentity.trayAlerts"), t("panelIdentity.severalPanels"), t("panelIdentity.localTerminal"), t("panelIdentity.dragAndDropFiles"), t("panelIdentity.updatesItself")];
  return (
    <div className="dt-auth">
      <aside className="dt-auth-side" aria-hidden={false}>
        <div className="dt-auth-brand">
          <PanelMark icon={panel?.icon} size={panel ? 40 : 34} />
          <div className="min-w-0">
            <p className="truncate text-title font-semibold">{panel ? panelTitle(panel) : "Server Panel"}</p>
            {panel && panelTitle(panel) !== panel.url.replace(/^https?:\/\//, "") ? <p className="flex items-center gap-1 truncate text-xs text-muted-foreground"><Globe className="h-3 w-3 shrink-0" />{panel.url.replace(/^https?:\/\//, "")}</p> : <p className="text-xs text-muted-foreground">{t("panelIdentity.aLightPersonalServer")}</p>}
          </div>
        </div>
        <div className="dt-auth-copy">
          <h2>{t("panelIdentity.yourServersRightAt")}</h2>
          <p className="dt-auth-lead">{t("panelIdentity.installTheAgentOn")}</p>
          <ul className="dt-auth-modules">
            {modules.map((item) => (
              <li key={item.title}>
                <span className="dt-auth-feature-icon"><item.icon className="h-3.5 w-3.5" /></span>
                <div className="min-w-0"><p className="font-medium">{item.title}</p><p className="text-muted-foreground">{item.text}</p></div>
              </li>
            ))}
          </ul>
          <div className="dt-auth-extras">
            <p>{t("panelIdentity.onlyInTheClient")}</p>
            <div>{extras.map((item) => <span key={item}><Layers className="h-3 w-3" />{item}</span>)}</div>
          </div>
        </div>
        <p className="dt-auth-foot">Server Panel{version ? ` ${version}` : ""} · {t("panelIdentity.signInsStayOn")}</p>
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
  const { t } = useI18n();
  const tips = [
    [t("panelIdentity.firstTime"), t("panelIdentity.signInWithThe")],
    [t("panelIdentity.phoneSignIn"), t("panelIdentity.signedInOnYour")],
    [t("panelIdentity.shortcuts"), t("panelIdentity.afterSigningInCtrl")],
  ];
  return (
    <dl className="dt-auth-tips">
      {tips.map(([title, text]) => <div key={title}><dt>{title}</dt><dd>{text}</dd></div>)}
    </dl>
  );
}

import { useEffect, useRef, useState, type FormEvent, type ReactNode } from "react";
import { Layers, Loader2, Pencil, ShieldAlert, Trash2 } from "lucide-react";
import { Button } from "@/components/ui/button";
import { useI18n } from "@/i18n";
import { desktopPost } from "@/lib/desktop";
import { useNativeEvent, useNativeState } from "@/desktop/native";
import { ResizeGrips, WindowControls, dragHandlers } from "@/desktop/window-controls";
import { AuthLayout, PanelIdentityDialog, PanelMark, panelTitle } from "@/desktop/panel-identity";

/** The bar of a window that has no workspace yet: sign-in and connect. */
export function PlainTitleBar({ title }: { title: string }) {
  return (
    <div className="dt-titlebar" {...dragHandlers()}>
      <ResizeGrips />
      <div className="dt-plain-title"><Layers className="h-4 w-4 text-primary" />{title}</div>
      <div className="flex-1 self-stretch" {...dragHandlers()} />
      <WindowControls />
    </div>
  );
}

/** The panels this client knows, to switch to or remove. */
export function PanelList({ children }: { children?: ReactNode }) {
  const { tx } = useI18n();
  const { panels } = useNativeState();
  const [removing, setRemoving] = useState("");
  const [editing, setEditing] = useState("");
  return (
    <ul className="divide-y rounded-lg border">
      <PanelIdentityDialog panel={panels.find((panel) => panel.id === editing) || null} onClose={() => setEditing("")} />
      {panels.map((panel) => (
        <li key={panel.id} className="flex items-center gap-3 px-3 py-2">
          <PanelMark icon={panel.icon} size={28} />
          <div className="min-w-0 flex-1">
            <p className="truncate text-[13px] font-medium">{panelTitle(panel)}{panel.current && <span className="ml-2 rounded bg-accent px-1.5 py-0.5 text-[11px] font-normal text-accent-foreground">{tx("当前", "Current")}</span>}</p>
            {panel.name && <p className="truncate text-xs text-muted-foreground">{panel.url}</p>}
          </div>
          {!panel.current && <Button type="button" size="sm" variant="ghost" onClick={() => desktopPost({ t: "switchPanel", id: panel.id })}>{tx("切换", "Switch")}</Button>}
          <Button type="button" size="icon" variant="ghost" className="h-8 w-8" aria-label={tx("名称和图标", "Name and picture")} title={tx("名称和图标", "Name and picture")} onClick={() => setEditing(panel.id)}><Pencil className="h-3.5 w-3.5" /></Button>
          {removing === panel.id
            ? <Button type="button" size="sm" variant="destructive" onClick={() => { desktopPost({ t: "removePanel", id: panel.id }); setRemoving(""); }}>{tx("确认移除并退出登录", "Remove and sign out")}</Button>
            : <Button type="button" size="icon" variant="ghost" className="h-8 w-8" aria-label={tx("移除", "Remove")} title={tx("移除", "Remove")} onClick={() => setRemoving(panel.id)}><Trash2 className="h-4 w-4" /></Button>}
        </li>
      ))}
      {children}
    </ul>
  );
}

type Result = { ok: boolean; code?: string; url?: string; fingerprint?: string };

export function ConnectView() {
  const { tx } = useI18n();
  const { panels } = useNativeState();
  const [address, setAddress] = useState("");
  const [name, setName] = useState("");
  const [busy, setBusy] = useState(false);
  const [result, setResult] = useState<Result | null>(null);
  const input = useRef<HTMLInputElement>(null);
  useEffect(() => { input.current?.focus(); }, []);
  useNativeEvent("connectResult", (event) => {
    setBusy(false);
    setResult(event as unknown as Result);
  });
  const connect = (options: { pin?: string; force?: boolean } = {}) => {
    setBusy(true);
    setResult(null);
    desktopPost({ t: "connect", url: address, name, ...options });
  };
  const submit = (event: FormEvent) => {
    event.preventDefault();
    if (address.trim()) connect();
  };
  const message = result && !result.ok
    ? result.code === "invalid" ? tx("这个地址不正确，请输入例如 1.2.3.4:8080 或 https://panel.example.com。", "That address is not valid. Enter something like 1.2.3.4:8080 or https://panel.example.com.")
    : result.code === "unreachable" ? tx("连不上 {url}。请确认地址和端口，以及这台电脑能访问它。", "Cannot reach {url}. Check the address and port, and that this computer can reach it.", { url: result.url || "" })
    : result.code === "notPanel" ? tx("{url} 有响应，但看起来不是服务器面板。", "{url} answered, but does not look like a Server Panel.", { url: result.url || "" })
    : "" : "";
  return (
    <div className="dt-shell">
      <PlainTitleBar title="Server Panel" />
      <AuthLayout>
        <form className="dt-card" onSubmit={submit}>
          <h1 className="text-lg font-semibold tracking-tight">{tx("连接面板", "Connect to a panel")}</h1>
          <p className="mt-1 text-[13px] text-muted-foreground">{tx("输入服务器面板的地址，之后在这里登录和管理你的服务器。", "Enter your Server Panel's address. You sign in and manage your servers from here.")}</p>
          {panels.length > 0 && <div className="mt-4 max-h-44 overflow-y-auto"><PanelList /></div>}
          <label className="dt-field mt-5">
            <span>{tx("面板地址", "Panel address")}</span>
            <input ref={input} value={address} spellCheck={false} autoCapitalize="none" placeholder="1.2.3.4:8080" onChange={(event) => { setAddress(event.target.value); setResult(null); }} />
          </label>
          <label className="dt-field mt-3">
            <span>{tx("名称（可选）", "Name (optional)")}</span>
            <input value={name} placeholder={tx("例如：家里的服务器", "For example: home servers")} onChange={(event) => setName(event.target.value)} />
          </label>
          {message && <p role="alert" className="dt-form-error mt-3">{message}</p>}
          {result && !result.ok && result.code === "notPanel" && <button type="button" className="dt-link mt-2" onClick={() => connect({ force: true })}>{tx("仍然连接", "Connect anyway")}</button>}
          {result?.code === "certificate" && (
            <div role="alert" className="mt-3 rounded-lg border border-amber-500/40 bg-amber-500/5 p-3 text-[13px]">
              <p className="flex items-center gap-2 font-medium"><ShieldAlert className="h-4 w-4 text-amber-600" />{tx("这台电脑不信任它的证书", "This computer does not trust its certificate")}</p>
              <p className="mt-1 text-xs text-muted-foreground">{tx("只有当下面的指纹和面板服务器上的一致时才继续。之后证书一旦变化，客户端会拒绝连接。", "Continue only if this fingerprint matches the one on the panel server. If the certificate later changes, the client refuses to connect.")}</p>
              <code className="mt-2 block break-all rounded bg-muted p-2 text-[11px]">{result.fingerprint || tx("无法读取证书", "Could not read the certificate")}</code>
              {result.fingerprint && <Button type="button" size="sm" variant="outline" className="mt-2" onClick={() => connect({ pin: result.fingerprint })}>{tx("我已核对，信任这个证书", "I checked it; trust this certificate")}</Button>}
            </div>
          )}
          <div className="mt-5 flex justify-end gap-2">
            {panels.length > 0 && <Button type="button" variant="ghost" onClick={() => desktopPost({ t: "cancelConnect" })}>{tx("返回", "Back")}</Button>}
            <Button type="submit" disabled={busy || !address.trim()}>{busy && <Loader2 className="h-4 w-4 animate-spin" />}{busy ? tx("正在连接…", "Connecting…") : tx("连接", "Connect")}</Button>
          </div>
        </form>
      </AuthLayout>
    </div>
  );
}

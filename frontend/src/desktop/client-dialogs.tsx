import "@/i18n/pages/client-version";
import "@/i18n/pages/client-ai";
import { DiagnosticsUploadButton, useDiagnosticsUpload } from "@/desktop/diagnostics-upload";
import { useDesktopRequest } from "@/lib/desktop-request";
import { ClientSyncRow } from "@/desktop/client-sync";
import { AISettingsRows } from "@/desktop/ai-settings";
import { useState } from "react";
import { Plus } from "lucide-react";
import { PanelList } from "@/desktop/connect-view";
import { Button } from "@/components/ui/button";
import { Dialog, DialogContent, DialogDescription, DialogHeader, DialogTitle } from "@/components/ui/dialog";
import { useI18n, listSep } from "@/i18n";
import { clientProductVersion, desktopPost } from "@/lib/desktop";
import { hotkeyFromEvent } from "@/lib/hotkey";
import { cn } from "@/lib/utils";
import { useNativeEvent, useNativeState, type ClientSettings, type LockSettings } from "@/desktop/native";
import { isProxyAddress } from "@/desktop/panel-connection";
import { openUpdateDialog } from "@/desktop/update-dialog";
import { ForwardsDialog } from "@/desktop/forwards-dialog";
import { Checkbox } from "@/components/ui/checkbox";
import { Input } from "@/components/ui/input";
import { PlainButton } from "@/components/ui/plain-button";
import { Select } from "@/components/ui/select";

function Row({ label, hint, children }: { label: string; hint?: string; children: React.ReactNode }) {
  return (
    <div className="flex items-center justify-between gap-6 py-2.5">
      <div className="min-w-0">
        <p className="text-body-sm font-medium">{label}</p>
        {hint && <p className="mt-0.5 text-xs text-muted-foreground">{hint}</p>}
      </div>
      <div className="shrink-0">{children}</div>
    </div>
  );
}

function Toggle({ on, label, onChange }: { on: boolean; label: string; onChange: (on: boolean) => void }) {
  return (
    <PlainButton type="button" role="switch" aria-checked={on} aria-label={label} className={cn("dt-switch", on && "dt-switch-on")} onClick={() => onChange(!on)}>
      <span />
    </PlainButton>
  );
}

const set = (key: keyof ClientSettings, value: unknown) => desktopPost({ t: "set", key, value });

function HotkeyInput({ value, other, label, failed, onChange }: { value: string; other: string; label: string; failed: boolean; onChange: (value: string) => void }) {
  const { tx } = useI18n();
  const [recording, setRecording] = useState(false);
  const [refused, setRefused] = useState(false);
  const record = (on: boolean) => {
    setRecording(on);
    setRefused(false);
    desktopPost({ t: "hotkeyRecording", on });
  };
  return (
    <PlainButton
      type="button"
      aria-label={label}
      className={cn("h-8 min-w-36 rounded-md border bg-background px-2.5 text-xs", recording && "border-primary", failed && !recording && "border-destructive text-destructive")}
      onClick={() => record(!recording)}
      onBlur={() => { if (recording) record(false); }}
      onKeyDown={(event) => {
        if (!recording) return;
        event.preventDefault();
        event.stopPropagation();
        if (event.key === "Escape") { record(false); return; }
        const pressed = hotkeyFromEvent(event);
        if (pressed === "") return;
        if (pressed === null || pressed === other) { setRefused(true); return; }
        record(false);
        onChange(pressed);
      }}
    >
      {!recording ? value : refused ? tx("换一个组合键", "Try another") : tx("按下组合键…", "Press keys…")}
    </PlainButton>
  );
}

/** How the client reaches its panels: directly, the way Windows is set, or through one proxy. */
function ProxyRow({ value }: { value: string }) {
  const { tx } = useI18n();
  const saved = value === "" ? "none" : value === "system" ? "system" : "manual";
  const [mode, setMode] = useState<"none" | "system" | "manual">(saved);
  const [address, setAddress] = useState(saved === "manual" ? value : "");
  const [wrong, setWrong] = useState(false);
  const choose = (next: typeof mode) => {
    setMode(next);
    setWrong(false);
    if (next !== "manual") set("proxy", next === "system" ? "system" : "");
  };
  const save = () => {
    const text = address.trim();
    if (!isProxyAddress(text)) return setWrong(true);
    setWrong(false);
    set("proxy", text);
  };
  const choices = [["none", tx("不使用", "None")], ["system", tx("跟随系统", "System")], ["manual", tx("手动", "Manual")]] as const;
  return (
    <div>
      <Row label={tx("代理", "Proxy")} hint={tx("只影响客户端连接面板（页面、终端、更新），不支持 PAC 脚本和需要密码的代理", "Only for the client's connections to panels (pages, terminals, updates); PAC scripts and proxies needing a password are not supported")}>
        <div className="dt-segments" role="radiogroup" aria-label={tx("代理", "Proxy")}>
          {choices.map(([key, label]) => <PlainButton key={key} type="button" role="radio" aria-checked={mode === key} className={cn(mode === key && "dt-segment-on")} onClick={() => choose(key)}>{label}</PlainButton>)}
        </div>
      </Row>
      {mode === "manual" && (
        <form className="flex items-center gap-2 pb-2.5" onSubmit={(event) => { event.preventDefault(); save(); }}>
          <Input aria-label={tx("代理地址", "Proxy address")} value={address} spellCheck={false} placeholder="http://10.0.0.1:3128" className="h-8 min-w-0 flex-1 rounded-md border bg-background px-2 font-mono text-body-sm" onChange={(event) => { setAddress(event.target.value); setWrong(false); }} />
          <Button size="sm" variant="outline" type="submit" disabled={address.trim() === value}>{address.trim() === value && value ? tx("已保存", "Saved") : tx("保存", "Save")}</Button>
        </form>
      )}
      {wrong && <p role="alert" className="-mt-1 pb-2.5 text-xs text-destructive">{tx("请填 http://、https:// 或 socks5:// 开头的地址和端口，不带账号密码", "Enter an address and port starting with http://, https:// or socks5://, without a user name or password")}</p>}
    </div>
  );
}

/** Pausing notifications for a while, and when they come back. */
function MuteRow({ mutedUntil }: { mutedUntil: number }) {
  const { tx } = useI18n();
  const until = mutedUntil ? new Date(mutedUntil * 1000).toLocaleTimeString([], { hour: "2-digit", minute: "2-digit" }) : "";
  return (
    <Row label={tx("暂停通知", "Pause notifications")} hint={mutedUntil ? tx("已暂停，{time} 恢复", "Paused until {time}", { time: until }) : tx("开会或专注时先别打扰，到时自动恢复", "For a meeting or focused work; they come back by themselves")}>
      {mutedUntil
        ? <Button size="sm" variant="outline" onClick={() => desktopPost({ t: "mute", minutes: 0 })}>{tx("恢复通知", "Resume")}</Button>
        : <div className="flex gap-1.5">
            <Button size="sm" variant="outline" onClick={() => desktopPost({ t: "mute", minutes: 60 })}>{tx("1 小时", "1 hour")}</Button>
            <Button size="sm" variant="outline" onClick={() => desktopPost({ t: "mute", minutes: 240 })}>{tx("4 小时", "4 hours")}</Button>
          </div>}
    </Row>
  );
}

/** Covering the client with Windows Hello when the person steps away. */
function LockRows({ lock }: { lock: LockSettings }) {
  const { tx } = useI18n();
  const [checking, setChecking] = useState(false);
  const [problem, setProblem] = useState("");
  const save = (next: Partial<LockSettings>) => set("lock", { ...lock, ...next });
  useNativeEvent("helloResult", (event) => {
    if (event.kind !== "testHello") return;
    setChecking(false);
    if (event.result === "verified") { setProblem(""); save({ enabled: true }); return; }
    setProblem(helloProblem(String(event.result), tx));
  });
  return (
    <div className="divide-y">
      <Row label={tx("客户端锁定", "Client lock")} hint={problem || tx("离开时遮住所有窗口，用 Windows Hello（PIN、指纹或人脸）解锁", "Covers every window while you're away; Windows Hello (PIN, fingerprint or face) unlocks it")}>
        <Toggle on={lock.enabled} label={tx("客户端锁定", "Client lock")} onChange={(on) => {
          if (!on) { save({ enabled: false }); return; }
          // Turned on only once Hello has shown it works here, so no one is locked out.
          setChecking(true);
          setProblem("");
          desktopPost({ t: "testHello" });
        }} />
      </Row>
      {checking && <p className="py-2 text-xs text-muted-foreground">{tx("请在 Windows 安全中心窗口中确认身份…", "Confirm it's you in the Windows Security window…")}</p>}
      {lock.enabled && <>
        <Row label={tx("无操作多久后锁定", "Lock after being idle for")}>
          <Select aria-label={tx("无操作多久后锁定", "Lock after being idle for")} value={lock.idleMinutes} className="w-auto h-8 min-h-0 rounded-md border bg-background px-2 text-body-sm" onChange={(event) => save({ idleMinutes: Number(event.target.value) })}>
            {[[0, tx("不自动锁定", "Never")], [5, tx("5 分钟", "5 minutes")], [15, tx("15 分钟", "15 minutes")], [30, tx("30 分钟", "30 minutes")], [60, tx("1 小时", "1 hour")]].map(([value, label]) => <option key={value} value={value}>{label}</option>)}
          </Select>
        </Row>
        <Row label={tx("Windows 锁屏时一起锁定", "Lock when Windows locks")}><Toggle on={lock.withWindows} label={tx("Windows 锁屏时一起锁定", "Lock when Windows locks")} onChange={(on) => save({ withWindows: on })} /></Row>
        <Row label={tx("现在锁定", "Lock now")} hint={tx("也可以在托盘菜单或任务栏跳转列表里锁定", "Also in the tray menu and the taskbar jump list")}><Button size="sm" variant="outline" onClick={() => desktopPost({ t: "lockNow" })}>{tx("锁定", "Lock")}</Button></Row>
      </>}
    </div>
  );
}

export function helloProblem(result: string, tx: (zh: string, en: string) => string) {
  switch (result) {
    case "noDevice": return tx("这台电脑没有可用的 Windows Hello 设备。", "This computer has no Windows Hello device.");
    case "notSetUp": return tx("还没有设置 Windows Hello，请先在 Windows 设置 → 账户 → 登录选项中设置 PIN。", "Windows Hello isn't set up; add a PIN in Windows Settings → Accounts → Sign-in options first.");
    case "disabled": return tx("Windows Hello 被策略禁用了。", "Windows Hello is turned off by policy.");
    case "busy": return tx("Windows Hello 正忙，请稍后再试。", "Windows Hello is busy; try again shortly.");
    case "tooManyTries": return tx("尝试次数过多，请稍后再试。", "Too many tries; wait a moment.");
    case "cancelled": return tx("已取消。", "Cancelled.");
    default: return tx("无法使用 Windows Hello。", "Windows Hello isn't available.");
  }
}

/** A file to hand to whoever helps with a problem. */
function DiagnosticsRow() {
  const { tx } = useI18n();
  const request = useDesktopRequest();
  const uploader = useDiagnosticsUpload();
  const [state, setState] = useState<"idle" | "busy" | "done" | "failed">("idle");
  useNativeEvent("diagnostics", (event) => setState(event.cancelled ? "idle" : event.ok ? "done" : "failed"));
  const hint = state === "busy" ? tx("正在检查各面板的连接并打包…", "Checking each panel's connection and packing…")
    : state === "done" ? tx("已保存。", "Saved.")
    : state === "failed" ? tx("保存失败，请换个位置再试。", "Could not save it; try another location.")
    : uploader.note || tx("日志和连接检查结果，已去掉地址、账号和密钥，可以发给别人帮你排查。", "Logs and connection checks, without addresses, accounts or secrets, to send to whoever helps you.");
  return (
    <Row label={tx("诊断信息", "Diagnostics")} hint={hint}>
      <div className="flex gap-2">
      {state === "done"
        ? <Button size="sm" variant="outline" onClick={() => desktopPost({ t: "revealDiagnostics" })}>{tx("在文件夹中显示", "Show in folder")}</Button>
        : <Button size="sm" variant="outline" disabled={state === "busy"} onClick={() => { setState("busy"); request({ t: "exportDiagnostics" }, () => setState("idle")); }}>{tx("导出", "Export")}</Button>}
      <DiagnosticsUploadButton upload={() => void uploader.upload()} busy={uploader.busy || state === "busy"} label={uploader.label} />
      </div>
    </Row>
  );
}

export function updateText(update: { state: string; version?: string; downloadFailed?: boolean }, tx: (zh: string, en: string, values?: Record<string, string | number>) => string) {
  switch (update.state) {
    case "checking": return tx("正在检查更新…", "Checking for updates…");
    case "available": return tx("有新版本 {version}，可以查看更新内容后下载", "Version {version} is available; see what changed, then download it", { version: update.version || "" });
    case "downloading": return tx("正在下载 {version}…", "Downloading {version}…", { version: update.version || "" });
    case "ready": return tx("{version} 已下载，点「立即重启」完成更新", "{version} is ready; choose Restart now to finish", { version: update.version || "" });
    case "latest": return tx("已是最新版本", "Up to date");
    case "failed": return update.downloadFailed ? tx("{version} 下载失败，可以重试", "Downloading {version} failed; you can retry", { version: update.version || "" }) : tx("检查更新失败，稍后会自动重试", "Update check failed; it retries later");
    default: return "";
  }
}

export function ClientSettingsDialog({ open, onOpenChange }: { open: boolean; onOpenChange: (open: boolean) => void }) {
  const { t, tx } = useI18n();
  const request = useDesktopRequest();
  const { settings, update, forwards } = useNativeState();
  const [forwardsOpen, setForwardsOpen] = useState(false);
  const version = window.__SP_DESKTOP__?.version || "";
  const product = clientProductVersion();
  const closeChoices: Array<[ClientSettings["closeAction"], string]> = [["ask", tx("每次询问", "Ask each time")], ["tray", tx("隐藏到托盘", "Hide to tray")], ["quit", tx("退出程序", "Quit")]];
  return (
    <Dialog open={open} onOpenChange={onOpenChange}>
      <DialogContent className="max-w-xl">
        <DialogHeader>
          <DialogTitle>{tx("客户端设置", "Client settings")}</DialogTitle>
          <DialogDescription>{tx("只影响这台电脑上的客户端，面板本身的设置在「设置」页。", "These apply to the client on this computer; the panel's own settings are on the Settings page.")}</DialogDescription>
        </DialogHeader>
        <div className="mt-2 min-h-0 flex-1 overflow-y-auto pr-1">
          <h3 className="dt-section-title">{tx("面板", "Panels")}</h3>
          <PanelList>
            <li><PlainButton type="button" className="flex w-full items-center gap-2 px-3 py-2 text-body-sm text-muted-foreground hover:text-foreground" onClick={() => desktopPost({ t: "showConnect" })}><Plus className="h-4 w-4" />{tx("连接其他面板", "Connect to another panel")}</PlainButton></li>
          </PanelList>

          <h3 className="dt-section-title">{tx("窗口", "Window")}</h3>
          <div className="divide-y">
            <Row label={tx("关闭窗口时", "When closing the window")}>
              <div className="dt-segments" role="radiogroup" aria-label={tx("关闭窗口时", "When closing the window")}>
                {closeChoices.map(([value, label]) => <PlainButton key={value} type="button" role="radio" aria-checked={settings.closeAction === value} className={cn(settings.closeAction === value && "dt-segment-on")} onClick={() => set("closeAction", value)}>{label}</PlainButton>)}
              </div>
            </Row>
            <Row label={tx("界面缩放", "Interface zoom")}>
              <Select aria-label={tx("界面缩放", "Interface zoom")} value={settings.zoom} className="w-auto h-8 min-h-0 rounded-md border bg-background px-2 text-body-sm" onChange={(event) => set("zoom", Number(event.target.value))}>
                {[0.75, 0.9, 1, 1.1, 1.25, 1.5].map((zoom) => <option key={zoom} value={zoom}>{Math.round(zoom * 100)}%</option>)}
              </Select>
            </Row>
            <Row label={tx("开机时启动", "Start with Windows")} hint={tx("在托盘中运行，继续接收告警", "Runs in the tray and keeps receiving alerts")}><Toggle on={settings.autostart} label={tx("开机时启动", "Start with Windows")} onChange={(on) => set("autostart", on)} /></Row>
            <Row label={tx("告警系统通知", "System notifications for alerts")} hint={tx("在屏幕角落弹出，可直接查看或 1 小时内不再提醒", "Pop up in the corner of the screen, to look at or put off for an hour")}><Toggle on={settings.notify} label={tx("告警系统通知", "System notifications for alerts")} onChange={(on) => set("notify", on)} /></Row>
            {settings.notify && <MuteRow mutedUntil={settings.mutedUntil} />}
            <Row label={tx("同时下载", "Downloads at once")} hint={tx("更多的下载排队等候", "More downloads wait their turn")}>
              <Select aria-label={tx("同时下载", "Downloads at once")} value={settings.downloadConcurrency} className="w-auto h-8 min-h-0 rounded-md border bg-background px-2 text-body-sm" onChange={(event) => set("downloadConcurrency", Number(event.target.value))}>
                {[1, 2, 3, 4, 6, 8, 10].map((count) => <option key={count} value={count}>{count}</option>)}
              </Select>
            </Row>
            <Row label={tx("下载限速", "Download speed limit")} hint={tx("所有下载共用，避免占满带宽", "Shared by all downloads, to leave room on the line")}>
              <Select aria-label={tx("下载限速", "Download speed limit")} value={settings.downloadRateKB} className="w-auto h-8 min-h-0 rounded-md border bg-background px-2 text-body-sm" onChange={(event) => set("downloadRateKB", Number(event.target.value))}>
                {[0, 256, 512, 1024, 2048, 5120, 10240, 20480].map((rate) => <option key={rate} value={rate}>{rate === 0 ? tx("不限速", "No limit") : rate >= 1024 ? `${rate / 1024} MB/s` : `${rate} KB/s`}</option>)}
              </Select>
            </Row>
            <Row label={tx("迷你监控", "Mini monitor")} hint={tx("一个置顶的小窗口，显示主机负载和告警", "A small window on top, with your hosts' load and alerts")}><Button size="sm" variant="outline" onClick={() => desktopPost({ t: "openMini" })}>{tx("打开", "Open")}</Button></Row>
            <Row label={tx("全局快捷键", "Global shortcuts")} hint={tx("在任何程序里都能使用", "Work from any program")}><Toggle on={settings.hotkey} label={tx("全局快捷键", "Global shortcuts")} onChange={(on) => set("hotkey", on)} /></Row>
            {settings.hotkey && <>
              <Row label={tx("快速搜索", "Quick search")} hint={tx("打开搜索跳到页面或服务器，按 Esc 回到原来的程序", "Opens search to jump to a page or server; Esc goes back to where you were")}><HotkeyInput value={settings.hotkeyPalette} other={settings.hotkeyShow} failed={settings.hotkeyFailed.includes(settings.hotkeyPalette)} label={tx("快速搜索快捷键", "Quick search shortcut")} onChange={(value) => set("hotkeyPalette", value)} /></Row>
              <Row label={tx("下拉终端", "Drop-down terminal")} hint={tx("从窗口顶部滑出终端，执行完再按一次收起", "Slides a terminal down from the top; press again to hide it")}><HotkeyInput value={settings.hotkeyDrop} other={settings.hotkeyPalette} failed={settings.hotkeyFailed.includes(settings.hotkeyDrop)} label={tx("下拉终端快捷键", "Drop-down terminal shortcut")} onChange={(value) => set("hotkeyDrop", value)} /></Row>
              <Row label={tx("AI 随手问", "Quick AI")} hint={tx("在任何程序里唤出 AI 助手，带上当前页面；可一键分析剪贴板里的日志或报错", "Brings up the assistant from any program with the current page; can analyse a log or error on the clipboard in one click")}><HotkeyInput value={settings.hotkeyAI || "Ctrl+Alt+I"} other={settings.hotkeyPalette} failed={settings.hotkeyFailed.includes(settings.hotkeyAI)} label={tx("AI 随手问快捷键", "Quick AI shortcut")} onChange={(value) => set("hotkeyAI", value)} /></Row>
              <Row label={tx("显示或隐藏客户端", "Show or hide the client")}><HotkeyInput value={settings.hotkeyShow} other={settings.hotkeyPalette} failed={settings.hotkeyFailed.includes(settings.hotkeyShow)} label={tx("显示或隐藏客户端的快捷键", "Show or hide shortcut")} onChange={(value) => set("hotkeyShow", value)} /></Row>
              {settings.hotkeyFailed.length > 0 && <p role="alert" className="pb-2 text-xs text-destructive">{tx("{keys} 已被其他程序占用，暂时不可用。点击它换一个组合键。", "{keys} is taken by another program and won't work. Click it to choose another.", { keys: settings.hotkeyFailed.join(listSep()) })}</p>}
            </>}
          </div>

          <h3 className="dt-section-title">{tx("安全", "Security")}</h3>
          <LockRows lock={settings.lock} />

          <h3 className="dt-section-title">{t("clientAI.section")}</h3>
          <AISettingsRows Row={Row} open={open} />

          <h3 className="dt-section-title">{t("clientSync.section")}</h3>
          <ClientSyncRow Row={Row} Toggle={Toggle} />

          <h3 className="dt-section-title">{tx("网络", "Network")}</h3>
          <ProxyRow value={settings.proxy} />
          <Row label={tx("端口转发", "Port forwarding")} hint={forwards.length ? tx("{on} 个开启，共 {n} 个", "{on} of {n} on", { on: forwards.filter((item) => item.enabled).length, n: forwards.length }) : tx("把主机上的数据库等端口映射到本机，本地工具直接连", "Map a database or other port on a host to this computer for local tools")}>
            <Button size="sm" variant="outline" onClick={() => setForwardsOpen(true)}>{tx("管理", "Manage")}</Button>
          </Row>
          <ForwardsDialog open={forwardsOpen} onOpenChange={setForwardsOpen} />

          <h3 className="dt-section-title">{tx("关于", "About")}</h3>
          <Row label={`Server Panel ${product}`} hint={[product !== version ? t("clientVersion.build", { build: version }) : "", updateText(update, tx)].filter(Boolean).join(" · ")}>
            {update.state === "ready"
              ? <Button size="sm" onClick={() => desktopPost({ t: "applyUpdate" })}>{tx("立即重启", "Restart now")}</Button>
              : update.state === "available" || update.state === "downloading" || (update.state === "failed" && update.downloadFailed)
              ? <Button size="sm" onClick={openUpdateDialog}>{tx("查看更新", "See the update")}</Button>
              : <Button size="sm" variant="outline" disabled={update.state === "checking"} onClick={() => request({ t: "checkUpdate" })}>{tx("检查更新", "Check for updates")}</Button>}
          </Row>
          <Row label={tx("更新通道", "Update channel")} hint={tx("测试版先拿到新功能，可能不够稳定", "Beta gets new features first and may be less stable")}>
            <div className="dt-segments" role="radiogroup" aria-label={tx("更新通道", "Update channel")}>
              {([["stable", tx("稳定版", "Stable")], ["beta", tx("测试版", "Beta")]] as const).map(([value, label]) => <PlainButton key={value} type="button" role="radio" aria-checked={settings.updateChannel === value} className={cn(settings.updateChannel === value && "dt-segment-on")} onClick={() => set("updateChannel", value)}>{label}</PlainButton>)}
            </div>
          </Row>
          {settings.prevVersion && (
            <Row label={tx("上一个版本 {version}", "Previous version {version}", { version: settings.prevVersion })} hint={tx("新版本有问题时可以退回去", "Go back if the new version gives you trouble")}>
              <Button size="sm" variant="outline" onClick={() => desktopPost({ t: "rollbackUpdate" })}>{tx("退回", "Go back")}</Button>
            </Row>
          )}
          <Row label={tx("运行日志", "Logs")} hint={tx("出问题时可以查看 desktop.log 和 crash.log", "desktop.log and crash.log help when something goes wrong")}>
            <Button size="sm" variant="outline" onClick={() => desktopPost({ t: "openLogs" })}>{tx("打开文件夹", "Open folder")}</Button>
          </Row>
          <DiagnosticsRow />
        </div>
      </DialogContent>
    </Dialog>
  );
}

export function CloseAskDialog({ open, onOpenChange }: { open: boolean; onOpenChange: (open: boolean) => void }) {
  const { tx } = useI18n();
  const [remember, setRemember] = useState(false);
  const choose = (choice: "tray" | "quit") => {
    onOpenChange(false);
    desktopPost({ t: "closeChoice", choice, remember });
  };
  return (
    <Dialog open={open} onOpenChange={onOpenChange}>
      <DialogContent className="max-w-md">
        <DialogHeader>
          <DialogTitle>{tx("关闭 Server Panel", "Close Server Panel")}</DialogTitle>
          <DialogDescription>{tx("隐藏到托盘后会继续运行并提醒告警；退出后不再接收。", "In the tray it keeps running and alerting you; after quitting it does not.")}</DialogDescription>
        </DialogHeader>
        <label className="mt-3 flex items-center gap-2 text-body-sm"><Checkbox checked={remember} onChange={(event) => setRemember(event.target.checked)} />{tx("记住我的选择（可在客户端设置中修改）", "Remember my choice (change it in client settings)")}</label>
        <div className="mt-4 flex justify-end gap-2">
          <Button variant="outline" onClick={() => choose("quit")}>{tx("退出程序", "Quit")}</Button>
          <Button autoFocus onClick={() => choose("tray")}>{tx("隐藏到托盘", "Hide to tray")}</Button>
        </div>
      </DialogContent>
    </Dialog>
  );
}

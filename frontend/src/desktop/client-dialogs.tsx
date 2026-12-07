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
import "@/i18n/pages/client-dialogs";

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
  const { t } = useI18n();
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
      {!recording ? value : refused ? t("clientDialogs.tryAnother") : t("clientDialogs.pressKeys")}
    </PlainButton>
  );
}

/** How the client reaches its panels: directly, the way Windows is set, or through one proxy. */
function ProxyRow({ value }: { value: string }) {
  const { t } = useI18n();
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
  const choices = [["none", t("clientDialogs.none")], ["system", t("clientDialogs.system")], ["manual", t("clientDialogs.manual")]] as const;
  return (
    <div>
      <Row label={t("clientDialogs.proxy")} hint={t("clientDialogs.onlyForTheClient")}>
        <div className="dt-segments" role="radiogroup" aria-label={t("clientDialogs.proxy")}>
          {choices.map(([key, label]) => <PlainButton key={key} type="button" role="radio" aria-checked={mode === key} className={cn(mode === key && "dt-segment-on")} onClick={() => choose(key)}>{label}</PlainButton>)}
        </div>
      </Row>
      {mode === "manual" && (
        <form className="flex items-center gap-2 pb-2.5" onSubmit={(event) => { event.preventDefault(); save(); }}>
          <Input aria-label={t("clientDialogs.proxyAddress")} value={address} spellCheck={false} placeholder="http://10.0.0.1:3128" className="h-8 min-w-0 flex-1 rounded-md border bg-background px-2 font-mono text-body-sm" onChange={(event) => { setAddress(event.target.value); setWrong(false); }} />
          <Button size="sm" variant="outline" type="submit" disabled={address.trim() === value}>{address.trim() === value && value ? t("clientDialogs.saved") : t("clientDialogs.save")}</Button>
        </form>
      )}
      {wrong && <p role="alert" className="-mt-1 pb-2.5 text-xs text-destructive">{t("clientDialogs.enterAnAddressAnd")}</p>}
    </div>
  );
}

/** Pausing notifications for a while, and when they come back. */
function MuteRow({ mutedUntil }: { mutedUntil: number }) {
  const { t } = useI18n();
  const until = mutedUntil ? new Date(mutedUntil * 1000).toLocaleTimeString([], { hour: "2-digit", minute: "2-digit" }) : "";
  return (
    <Row label={t("clientDialogs.pauseNotifications")} hint={mutedUntil ? t("clientDialogs.pausedUntil", { time: until }) : t("clientDialogs.forAMeetingOr")}>
      {mutedUntil
        ? <Button size="sm" variant="outline" onClick={() => desktopPost({ t: "mute", minutes: 0 })}>{t("clientDialogs.resume")}</Button>
        : <div className="flex gap-1.5">
            <Button size="sm" variant="outline" onClick={() => desktopPost({ t: "mute", minutes: 60 })}>{t("clientDialogs.n1Hour")}</Button>
            <Button size="sm" variant="outline" onClick={() => desktopPost({ t: "mute", minutes: 240 })}>{t("clientDialogs.n4Hours")}</Button>
          </div>}
    </Row>
  );
}

/** Covering the client with Windows Hello when the person steps away. */
function LockRows({ lock }: { lock: LockSettings }) {
  const { t, tx } = useI18n();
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
      <Row label={t("clientDialogs.clientLock")} hint={problem || t("clientDialogs.coversEveryWindowWhile")}>
        <Toggle on={lock.enabled} label={t("clientDialogs.clientLock")} onChange={(on) => {
          if (!on) { save({ enabled: false }); return; }
          // Turned on only once Hello has shown it works here, so no one is locked out.
          setChecking(true);
          setProblem("");
          desktopPost({ t: "testHello" });
        }} />
      </Row>
      {checking && <p className="py-2 text-xs text-muted-foreground">{t("clientDialogs.confirmItSYou")}</p>}
      {lock.enabled && <>
        <Row label={t("clientDialogs.lockAfterBeingIdle")}>
          <Select aria-label={t("clientDialogs.lockAfterBeingIdle")} value={lock.idleMinutes} className="w-auto h-8 min-h-0 rounded-md border bg-background px-2 text-body-sm" onChange={(event) => save({ idleMinutes: Number(event.target.value) })}>
            {[[0, t("clientDialogs.never")], [5, t("clientDialogs.n5Minutes")], [15, t("clientDialogs.n15Minutes")], [30, t("clientDialogs.n30Minutes")], [60, t("clientDialogs.n1Hour")]].map(([value, label]) => <option key={value} value={value}>{label}</option>)}
          </Select>
        </Row>
        <Row label={t("clientDialogs.lockWhenWindowsLocks")}><Toggle on={lock.withWindows} label={t("clientDialogs.lockWhenWindowsLocks")} onChange={(on) => save({ withWindows: on })} /></Row>
        <Row label={t("clientDialogs.lockNow")} hint={t("clientDialogs.alsoInTheTray")}><Button size="sm" variant="outline" onClick={() => desktopPost({ t: "lockNow" })}>{t("clientDialogs.lock")}</Button></Row>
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
  const { t } = useI18n();
  const request = useDesktopRequest();
  const uploader = useDiagnosticsUpload();
  const [state, setState] = useState<"idle" | "busy" | "done" | "failed">("idle");
  useNativeEvent("diagnostics", (event) => setState(event.cancelled ? "idle" : event.ok ? "done" : "failed"));
  const hint = state === "busy" ? t("clientDialogs.checkingEachPanelS")
    : state === "done" ? t("clientDialogs.saved2")
    : state === "failed" ? t("clientDialogs.couldNotSaveIt")
    : uploader.note || t("clientDialogs.logsAndConnectionChecks");
  return (
    <Row label={t("clientDialogs.diagnostics")} hint={hint}>
      <div className="flex gap-2">
      {state === "done"
        ? <Button size="sm" variant="outline" onClick={() => desktopPost({ t: "revealDiagnostics" })}>{t("clientDialogs.showInFolder")}</Button>
        : <Button size="sm" variant="outline" disabled={state === "busy"} onClick={() => { setState("busy"); request({ t: "exportDiagnostics" }, () => setState("idle")); }}>{t("clientDialogs.export")}</Button>}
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
  const closeChoices: Array<[ClientSettings["closeAction"], string]> = [["ask", t("clientDialogs.askEachTime")], ["tray", t("clientDialogs.hideToTray")], ["quit", t("clientDialogs.quit")]];
  return (
    <Dialog open={open} onOpenChange={onOpenChange}>
      <DialogContent className="max-w-xl">
        <DialogHeader>
          <DialogTitle>{t("clientDialogs.clientSettings")}</DialogTitle>
          <DialogDescription>{t("clientDialogs.theseApplyToThe")}</DialogDescription>
        </DialogHeader>
        <div className="mt-2 min-h-0 flex-1 overflow-y-auto pr-1">
          <h3 className="dt-section-title">{t("clientDialogs.panels")}</h3>
          <PanelList>
            <li><PlainButton type="button" className="flex w-full items-center gap-2 px-3 py-2 text-body-sm text-muted-foreground hover:text-foreground" onClick={() => desktopPost({ t: "showConnect" })}><Plus className="h-4 w-4" />{t("clientDialogs.connectToAnotherPanel")}</PlainButton></li>
          </PanelList>

          <h3 className="dt-section-title">{t("clientDialogs.window")}</h3>
          <div className="divide-y">
            <Row label={t("clientDialogs.whenClosingTheWindow")}>
              <div className="dt-segments" role="radiogroup" aria-label={t("clientDialogs.whenClosingTheWindow")}>
                {closeChoices.map(([value, label]) => <PlainButton key={value} type="button" role="radio" aria-checked={settings.closeAction === value} className={cn(settings.closeAction === value && "dt-segment-on")} onClick={() => set("closeAction", value)}>{label}</PlainButton>)}
              </div>
            </Row>
            <Row label={t("clientDialogs.interfaceZoom")}>
              <Select aria-label={t("clientDialogs.interfaceZoom")} value={settings.zoom} className="w-auto h-8 min-h-0 rounded-md border bg-background px-2 text-body-sm" onChange={(event) => set("zoom", Number(event.target.value))}>
                {[0.75, 0.9, 1, 1.1, 1.25, 1.5].map((zoom) => <option key={zoom} value={zoom}>{Math.round(zoom * 100)}%</option>)}
              </Select>
            </Row>
            <Row label={t("clientDialogs.startWithWindows")} hint={t("clientDialogs.runsInTheTray")}><Toggle on={settings.autostart} label={t("clientDialogs.startWithWindows")} onChange={(on) => set("autostart", on)} /></Row>
            <Row label={t("clientDialogs.systemNotificationsForAlerts")} hint={t("clientDialogs.popUpInThe")}><Toggle on={settings.notify} label={t("clientDialogs.systemNotificationsForAlerts")} onChange={(on) => set("notify", on)} /></Row>
            {settings.notify && <MuteRow mutedUntil={settings.mutedUntil} />}
            <Row label={t("clientDialogs.downloadsAtOnce")} hint={t("clientDialogs.moreDownloadsWaitTheir")}>
              <Select aria-label={t("clientDialogs.downloadsAtOnce")} value={settings.downloadConcurrency} className="w-auto h-8 min-h-0 rounded-md border bg-background px-2 text-body-sm" onChange={(event) => set("downloadConcurrency", Number(event.target.value))}>
                {[1, 2, 3, 4, 6, 8, 10].map((count) => <option key={count} value={count}>{count}</option>)}
              </Select>
            </Row>
            <Row label={t("clientDialogs.downloadSpeedLimit")} hint={t("clientDialogs.sharedByAllDownloads")}>
              <Select aria-label={t("clientDialogs.downloadSpeedLimit")} value={settings.downloadRateKB} className="w-auto h-8 min-h-0 rounded-md border bg-background px-2 text-body-sm" onChange={(event) => set("downloadRateKB", Number(event.target.value))}>
                {[0, 256, 512, 1024, 2048, 5120, 10240, 20480].map((rate) => <option key={rate} value={rate}>{rate === 0 ? t("clientDialogs.noLimit") : rate >= 1024 ? `${rate / 1024} MB/s` : `${rate} KB/s`}</option>)}
              </Select>
            </Row>
            <Row label={t("clientDialogs.miniMonitor")} hint={t("clientDialogs.aSmallWindowOn")}><Button size="sm" variant="outline" onClick={() => desktopPost({ t: "openMini" })}>{t("clientDialogs.open")}</Button></Row>
            <Row label={t("clientDialogs.globalShortcuts")} hint={t("clientDialogs.workFromAnyProgram")}><Toggle on={settings.hotkey} label={t("clientDialogs.globalShortcuts")} onChange={(on) => set("hotkey", on)} /></Row>
            {settings.hotkey && <>
              <Row label={t("clientDialogs.quickSearch")} hint={t("clientDialogs.opensSearchToJump")}><HotkeyInput value={settings.hotkeyPalette} other={settings.hotkeyShow} failed={settings.hotkeyFailed.includes(settings.hotkeyPalette)} label={t("clientDialogs.quickSearchShortcut")} onChange={(value) => set("hotkeyPalette", value)} /></Row>
              <Row label={t("clientDialogs.dropDownTerminal")} hint={t("clientDialogs.slidesATerminalDown")}><HotkeyInput value={settings.hotkeyDrop} other={settings.hotkeyPalette} failed={settings.hotkeyFailed.includes(settings.hotkeyDrop)} label={t("clientDialogs.dropDownTerminalShortcut")} onChange={(value) => set("hotkeyDrop", value)} /></Row>
              <Row label={t("clientDialogs.quickAi")} hint={t("clientDialogs.bringsUpTheAssistant")}><HotkeyInput value={settings.hotkeyAI || "Ctrl+Alt+I"} other={settings.hotkeyPalette} failed={settings.hotkeyFailed.includes(settings.hotkeyAI)} label={t("clientDialogs.quickAiShortcut")} onChange={(value) => set("hotkeyAI", value)} /></Row>
              <Row label={t("clientDialogs.showOrHideThe")}><HotkeyInput value={settings.hotkeyShow} other={settings.hotkeyPalette} failed={settings.hotkeyFailed.includes(settings.hotkeyShow)} label={t("clientDialogs.showOrHideShortcut")} onChange={(value) => set("hotkeyShow", value)} /></Row>
              {settings.hotkeyFailed.length > 0 && <p role="alert" className="pb-2 text-xs text-destructive">{t("clientDialogs.isTakenByAnother", { keys: settings.hotkeyFailed.join(listSep()) })}</p>}
            </>}
          </div>

          <h3 className="dt-section-title">{t("clientDialogs.security")}</h3>
          <LockRows lock={settings.lock} />

          <h3 className="dt-section-title">{t("clientAI.section")}</h3>
          <AISettingsRows Row={Row} open={open} />

          <h3 className="dt-section-title">{t("clientSync.section")}</h3>
          <ClientSyncRow Row={Row} Toggle={Toggle} />

          <h3 className="dt-section-title">{t("clientDialogs.network")}</h3>
          <ProxyRow value={settings.proxy} />
          <Row label={t("clientDialogs.portForwarding")} hint={forwards.length ? t("clientDialogs.ofOn", { on: forwards.filter((item) => item.enabled).length, n: forwards.length }) : t("clientDialogs.mapADatabaseOr")}>
            <Button size="sm" variant="outline" onClick={() => setForwardsOpen(true)}>{t("clientDialogs.manage")}</Button>
          </Row>
          <ForwardsDialog open={forwardsOpen} onOpenChange={setForwardsOpen} />

          <h3 className="dt-section-title">{t("clientDialogs.about")}</h3>
          <Row label={`Server Panel ${product}`} hint={[product !== version ? t("clientVersion.build", { build: version }) : "", updateText(update, tx)].filter(Boolean).join(" · ")}>
            {update.state === "ready"
              ? <Button size="sm" onClick={() => desktopPost({ t: "applyUpdate" })}>{t("clientDialogs.restartNow")}</Button>
              : update.state === "available" || update.state === "downloading" || (update.state === "failed" && update.downloadFailed)
              ? <Button size="sm" onClick={openUpdateDialog}>{t("clientDialogs.seeTheUpdate")}</Button>
              : <Button size="sm" variant="outline" disabled={update.state === "checking"} onClick={() => request({ t: "checkUpdate" })}>{t("clientDialogs.checkForUpdates")}</Button>}
          </Row>
          <Row label={t("clientDialogs.updateChannel")} hint={t("clientDialogs.betaGetsNewFeatures")}>
            <div className="dt-segments" role="radiogroup" aria-label={t("clientDialogs.updateChannel")}>
              {([["stable", t("clientDialogs.stable")], ["beta", t("clientDialogs.beta")]] as const).map(([value, label]) => <PlainButton key={value} type="button" role="radio" aria-checked={settings.updateChannel === value} className={cn(settings.updateChannel === value && "dt-segment-on")} onClick={() => set("updateChannel", value)}>{label}</PlainButton>)}
            </div>
          </Row>
          {settings.prevVersion && (
            <Row label={t("clientDialogs.previousVersion", { version: settings.prevVersion })} hint={t("clientDialogs.goBackIfThe")}>
              <Button size="sm" variant="outline" onClick={() => desktopPost({ t: "rollbackUpdate" })}>{t("clientDialogs.goBack")}</Button>
            </Row>
          )}
          <Row label={t("clientDialogs.logs")} hint={t("clientDialogs.desktopLogAndCrash")}>
            <Button size="sm" variant="outline" onClick={() => desktopPost({ t: "openLogs" })}>{t("clientDialogs.openFolder")}</Button>
          </Row>
          <DiagnosticsRow />
        </div>
      </DialogContent>
    </Dialog>
  );
}

export function CloseAskDialog({ open, onOpenChange }: { open: boolean; onOpenChange: (open: boolean) => void }) {
  const { t } = useI18n();
  const [remember, setRemember] = useState(false);
  const choose = (choice: "tray" | "quit") => {
    onOpenChange(false);
    desktopPost({ t: "closeChoice", choice, remember });
  };
  return (
    <Dialog open={open} onOpenChange={onOpenChange}>
      <DialogContent className="max-w-md">
        <DialogHeader>
          <DialogTitle>{t("clientDialogs.closeServerPanel")}</DialogTitle>
          <DialogDescription>{t("clientDialogs.inTheTrayIt")}</DialogDescription>
        </DialogHeader>
        <label className="mt-3 flex items-center gap-2 text-body-sm"><Checkbox checked={remember} onChange={(event) => setRemember(event.target.checked)} />{t("clientDialogs.rememberMyChoiceChange")}</label>
        <div className="mt-4 flex justify-end gap-2">
          <Button variant="outline" onClick={() => choose("quit")}>{t("clientDialogs.quit")}</Button>
          <Button autoFocus onClick={() => choose("tray")}>{t("clientDialogs.hideToTray")}</Button>
        </div>
      </DialogContent>
    </Dialog>
  );
}

import { useCallback, useEffect, useState } from "react";
import { CheckCircle2, KeyRound, Loader2, Plus, RefreshCw, Trash2, UserRound, XCircle } from "lucide-react";
import { v8Api } from "@/api/v8";
import { useI18n } from "@/i18n";
import { errorMessage } from "@/errors";
import { useToast } from "@/components/ui/toast";
import { useConfirm } from "@/components/confirm-dialog";
import { Badge } from "@/components/ui/badge";
import { Button } from "@/components/ui/button";
import { cn } from "@/lib/utils";
import { Input } from "@/components/ui/input";

type Account = { name: string; enabled: boolean; managed: boolean; remoteGroup?: boolean };
type Desktop = { session: string; xrdp: boolean; install?: "running" | "done" | "failed" | ""; installTail?: string; fullDesktop: boolean; installAvailable: boolean };
type Overview = { platform: "windows" | "linux"; edition?: string; rdpOff?: boolean; accounts: Account[]; desktop?: Desktop };
type Test = { name: string; password: string; result?: { valid: boolean; message: string }; busy?: boolean };

const field = "h-9 w-full rounded-lg border bg-background px-2.5 text-sm";

/** Sign-in accounts for the remote desktop: create one, test it, then use it
 * to connect. The panel can manage them because it already controls the host
 * through the Agent or SSH. */
export function DesktopAccounts({ hostId, protocol, onUse, hideInstall = false }: { hostId: string; protocol: "rdp" | "vnc"; onUse: (name: string, password: string, windows: boolean) => void; hideInstall?: boolean }) {
  return <HostDesktopAccounts key={hostId} hostId={hostId} protocol={protocol} onUse={onUse} hideInstall={hideInstall} />;
}

function HostDesktopAccounts({ hostId, protocol, onUse, hideInstall }: { hostId: string; protocol: "rdp" | "vnc"; onUse: (name: string, password: string, windows: boolean) => void; hideInstall: boolean }) {
  const { t, tx } = useI18n();
  const { toast } = useToast();
  const [confirm, confirmDialog] = useConfirm();
  const [overview, setOverview] = useState<Overview | null>(null);
  const [error, setError] = useState("");
  const [busy, setBusy] = useState("");
  const [draft, setDraft] = useState<{ name: string; password: string; again: string } | null>(null);
  const [test, setTest] = useState<Test | null>(null);
  const [reset, setReset] = useState<{ name: string; password: string } | null>(null);

  const load = useCallback(async () => {
    setError("");
    try {
      const response = await v8Api.call<{ overview: Overview }>("POST", "/api/v8/desktop/accounts", { hostId });
      setOverview(response.overview);
    } catch (value) {
      setOverview(null);
      setError(errorMessage(value, t));
    }
  }, [hostId, t]);
  useEffect(() => { setOverview(null); setTest(null); setDraft(null); void load(); }, [load]);
  const installing = overview?.desktop?.install === "running";
  useEffect(() => {
    if (!installing) return;
    const timer = window.setInterval(() => void load(), 8000);
    return () => window.clearInterval(timer);
  }, [installing, load]);

  const windows = overview?.platform === "windows";
  const home = windows && /home|家庭/i.test(overview?.edition || "");
  const passwordRule = windows ? tx("8–64 位，包含大写、小写、数字、符号中的三类", "8–64 characters with three of: upper, lower, digit, symbol") : tx("8–64 位", "8–64 characters");

  async function run(name: string, action: () => Promise<unknown>, done: string) {
    setBusy(name);
    try {
      await action();
      toast(done);
      await load();
      return true;
    } catch (value) {
      toast(tx("操作失败", "Action failed"), errorMessage(value, t));
      return false;
    } finally {
      setBusy("");
    }
  }

  async function create() {
    if (!draft) return;
    if (draft.password !== draft.again) { toast(tx("两次输入的密码不一致", "The passwords do not match")); return; }
    const ok = await run("create", () => v8Api.call("POST", "/api/v8/desktop/accounts/create", { hostId, name: draft.name.trim(), password: draft.password }), tx("账号已创建", "Account created"));
    if (ok) {
      setTest({ name: draft.name.trim(), password: draft.password });
      setDraft(null);
    }
  }

  async function runTest() {
    if (!test) return;
    setTest({ ...test, busy: true, result: undefined });
    try {
      const response = await v8Api.call<{ result: { valid: boolean; message: string } }>("POST", "/api/v8/desktop/accounts/test", { hostId, name: test.name, password: test.password });
      setTest({ ...test, busy: false, result: response.result });
    } catch (value) {
      setTest({ ...test, busy: false, result: { valid: false, message: errorMessage(value, t) } });
    }
  }

  return (
    <div className="space-y-3 rounded-xl border border-border/70 p-4" data-ai-avoid-ai>
      <div className="flex flex-wrap items-center justify-between gap-2">
        <div>
          <p className="flex items-center gap-2 text-sm font-semibold"><UserRound className="h-4 w-4" />{tx("桌面登录账号", "Desktop sign-in accounts")}</p>
          <p className="mt-0.5 text-xs text-muted-foreground">
            {!overview ? tx("读取中…", "Loading…") : windows ? (home ? tx("{e}：没有 RDP 服务，使用 VNC 显示当前桌面；在 Windows 登录界面用下列账号登录。", "{e}: no RDP server, so VNC shows the current desktop; sign in on the Windows login screen with one of these accounts.", { e: overview.edition || "Windows" }) : tx("{e}：使用原生 RDP（3389）连接，用下列账号登录。", "{e}: native RDP (3389); sign in with one of these accounts.", { e: overview.edition || "Windows" })) : protocol === "rdp" ? tx("Linux：通过 xrdp（RDP）连接，使用下列系统账号登录。", "Linux: xrdp (RDP); sign in with one of these system accounts.") : tx("Linux：VNC 使用自己的 VNC 密码；系统账号用于桌面内登录。", "Linux: VNC uses its own VNC password; system accounts sign in inside the desktop.")}
          </p>
        </div>
        <div className="flex gap-1.5">
          <Button size="sm" variant="ghost" onClick={() => void load()}><RefreshCw className="h-3.5 w-3.5" />{t("common.refresh")}</Button>
          <Button size="sm" variant="outline" onClick={() => setDraft({ name: "", password: "", again: "" })} disabled={!overview}><Plus className="h-3.5 w-3.5" />{tx("新建账号", "New account")}</Button>
        </div>
      </div>

      {error && <p className="rounded-lg border border-destructive/30 bg-destructive/5 p-2.5 text-xs text-destructive">{error}</p>}
      {windows && overview?.rdpOff && !home && (
        <div className="flex flex-wrap items-center justify-between gap-2 rounded-lg border border-warning/40 bg-warning/10 p-2.5 text-xs">
          <span>{tx("这台 Windows 的远程桌面（RDP）当前是关闭的。", "Remote Desktop (RDP) is turned off on this Windows host.")}</span>
          <Button size="sm" onClick={() => void run("rdp", () => v8Api.call("POST", "/api/v8/desktop/rdp-enable", { hostId }), tx("已开启远程桌面", "Remote Desktop turned on"))} disabled={Boolean(busy)}>{busy === "rdp" && <Loader2 className="h-3.5 w-3.5 animate-spin" />}{tx("开启 RDP", "Turn on RDP")}</Button>
        </div>
      )}

      {!hideInstall && overview?.desktop && (overview.desktop.installAvailable || installing || overview.desktop.install === "failed") && (
        <div className={cn("space-y-2 rounded-lg border p-2.5 text-xs", installing ? "border-primary/40 bg-primary/5" : "border-warning/40 bg-warning/10")}>
          {installing ? (
            <p className="flex items-center gap-2"><Loader2 className="h-3.5 w-3.5 animate-spin" />{tx("正在安装 Xfce 桌面和 xrdp，通常需要 3–10 分钟…", "Installing the Xfce desktop and xrdp; usually 3–10 minutes…")}<span className="truncate font-mono text-muted-foreground">{overview.desktop.installTail}</span></p>
          ) : (
            <div className="flex flex-wrap items-center justify-between gap-2">
              <span>
                {!overview.desktop.xrdp ? tx("这台主机还没有安装 xrdp，无法用账号密码登录远程桌面。", "xrdp is not installed, so accounts cannot sign in to a remote desktop.") : overview.desktop.session === "xterm" ? tx("这台主机没有图形桌面环境，登录后只有一个终端窗口。", "There is no desktop environment; a session shows only a terminal window.") : tx("这台主机没有图形桌面环境，登录后会是黑屏。", "There is no desktop environment; a session would stay black.")}
                {overview.desktop.install === "failed" && <span className="mt-1 block text-destructive">{tx("上次安装失败：{l}", "The last install failed: {l}", { l: overview.desktop.installTail || "—" })}</span>}
              </span>
              <Button size="sm" disabled={Boolean(busy)} onClick={async () => { if (await confirm(tx("将在主机上安装 Xfce 桌面、中文字体和 xrdp（约 200–500 MB），并让面板创建的账号登录后进入该桌面。继续吗？", "Installs Xfce, CJK fonts and xrdp on the host (about 200–500 MB) and points panel accounts at the new desktop. Continue?"), { title: tx("安装桌面环境", "Install a desktop"), confirmLabel: tx("安装", "Install") })) void run("install", () => v8Api.call("POST", "/api/v8/desktop/desktop-install", { hostId }), tx("已开始安装桌面环境", "Desktop installation started")); }}>{busy === "install" && <Loader2 className="h-3.5 w-3.5 animate-spin" />}{tx("一键安装桌面环境", "Install a desktop")}</Button>
            </div>
          )}
        </div>
      )}

      {draft && (
        <div className="grid gap-2 rounded-lg border bg-muted/20 p-3 sm:grid-cols-[1fr_1fr_1fr_auto] sm:items-end">
          <label className="space-y-1 text-xs"><span className="text-muted-foreground">{tx("用户名", "User name")}</span><Input autoFocus className={`w-auto ${field}`} autoComplete="off" value={draft.name} onChange={(event) => setDraft({ ...draft, name: event.target.value.trim() })} placeholder={windows ? "remote01" : "desktop01"} /></label>
          <label className="space-y-1 text-xs"><span className="text-muted-foreground">{tx("密码", "Password")}</span><Input className={`w-auto ${field}`} type="password" autoComplete="new-password" value={draft.password} onChange={(event) => setDraft({ ...draft, password: event.target.value })} /></label>
          <label className="space-y-1 text-xs"><span className="text-muted-foreground">{tx("确认密码", "Confirm")}</span><Input className={`w-auto ${field}`} type="password" autoComplete="new-password" value={draft.again} onChange={(event) => setDraft({ ...draft, again: event.target.value })} onKeyDown={(event) => { if (event.key === "Enter") void create(); }} /></label>
          <div className="flex gap-1.5"><Button size="sm" onClick={() => void create()} disabled={Boolean(busy) || !draft.name || draft.password.length < 8}>{busy === "create" && <Loader2 className="h-3.5 w-3.5 animate-spin" />}{tx("创建", "Create")}</Button><Button size="sm" variant="ghost" onClick={() => setDraft(null)}>{tx("取消", "Cancel")}</Button></div>
          <p className="text-micro text-muted-foreground sm:col-span-4">{tx("密码要求：{r}。", "Password: {r}.", { r: passwordRule })}{windows ? tx("账号会加入“远程桌面用户”组。", " The account joins Remote Desktop Users.") : tx("面板只把密码的哈希写入主机。", " Only a hash of the password is written to the host.")}</p>
        </div>
      )}

      {overview && (overview.accounts.length ? (
        <ul className="divide-y rounded-lg border">
          {overview.accounts.map((account) => (
            <li key={account.name} className="flex flex-wrap items-center gap-2 px-3 py-2 text-sm">
              <span className="font-medium">{account.name}</span>
              {account.managed ? <Badge variant="default">{tx("面板创建", "Panel")}</Badge> : <Badge variant="secondary">{tx("系统已有", "Existing")}</Badge>}
              {!account.enabled && <Badge variant="warning">{tx("已停用或锁定", "Disabled")}</Badge>}
              {windows && account.remoteGroup && <Badge variant="outline">{tx("远程桌面用户", "RDP users")}</Badge>}
              <span className="ml-auto flex flex-wrap gap-1">
                <Button size="sm" variant="ghost" onClick={() => setTest({ name: account.name, password: "" })}><KeyRound className="h-3.5 w-3.5" />{tx("测试并连接", "Test & connect")}</Button>
                {account.managed && <Button size="sm" variant="ghost" onClick={() => setReset({ name: account.name, password: "" })}>{tx("改密码", "Password")}</Button>}
                {account.managed && <Button size="sm" variant="ghost" className="text-destructive hover:text-destructive" disabled={Boolean(busy)} onClick={async () => { if (await confirm(windows ? tx("删除 Windows 账号 {n}？", "Delete the Windows account {n}?", { n: account.name }) : tx("删除账号 {n}？会结束它的会话并删除家目录。", "Delete {n}? Its sessions end and its home folder is removed.", { n: account.name }), { title: tx("删除账号", "Delete account"), confirmLabel: tx("删除", "Delete"), destructive: true })) void run(account.name, () => v8Api.call("POST", "/api/v8/desktop/accounts/delete", { hostId, name: account.name }), tx("账号已删除", "Account deleted")); }}>{busy === account.name ? <Loader2 className="h-3.5 w-3.5 animate-spin" /> : <Trash2 className="h-3.5 w-3.5" />}</Button>}
              </span>
              {reset?.name === account.name && (
                <div className="flex w-full flex-wrap items-center gap-2 pt-1">
                  <Input autoFocus className={`w-auto ${cn(field, "max-w-xs")}`} type="password" autoComplete="new-password" placeholder={tx("新密码（{r}）", "New password ({r})", { r: passwordRule })} value={reset.password} onChange={(event) => setReset({ ...reset, password: event.target.value })} />
                  <Button size="sm" disabled={reset.password.length < 8 || Boolean(busy)} onClick={async () => { if (await run(account.name, () => v8Api.call("POST", "/api/v8/desktop/accounts/password", { hostId, name: account.name, password: reset.password }), tx("密码已修改", "Password changed"))) { setTest({ name: account.name, password: reset.password }); setReset(null); } }}>{tx("保存", "Save")}</Button>
                  <Button size="sm" variant="ghost" onClick={() => setReset(null)}>{tx("取消", "Cancel")}</Button>
                </div>
              )}
              {test?.name === account.name && (
                <div className="w-full space-y-2 pt-1">
                  <div className="flex flex-wrap items-center gap-2">
                    <Input autoFocus className={`w-auto ${cn(field, "max-w-xs")}`} type="password" autoComplete="current-password" placeholder={tx("输入 {n} 的密码", "Password of {n}", { n: account.name })} value={test.password} onChange={(event) => setTest({ name: test.name, password: event.target.value })} onKeyDown={(event) => { if (event.key === "Enter" && test.password) void runTest(); }} />
                    <Button size="sm" variant="outline" disabled={!test.password || test.busy} onClick={() => void runTest()}>{test.busy && <Loader2 className="h-3.5 w-3.5 animate-spin" />}{tx("测试", "Test")}</Button>
                    {test.result?.valid && <Button size="sm" onClick={() => { onUse(test.name, test.password, windows); setTest(null); }}>{tx("用此账号连接", "Connect with it")}</Button>}
                    <Button size="sm" variant="ghost" onClick={() => setTest(null)}>{tx("取消", "Cancel")}</Button>
                  </div>
                  {test.result && <p className={cn("flex items-center gap-1.5 text-xs", test.result.valid ? "text-success" : "text-destructive")}>{test.result.valid ? <CheckCircle2 className="h-3.5 w-3.5" /> : <XCircle className="h-3.5 w-3.5" />}{test.result.message}</p>}
                </div>
              )}
            </li>
          ))}
        </ul>
      ) : <p className="rounded-lg border border-dashed p-4 text-center text-xs text-muted-foreground">{tx("还没有可登录的账号，先新建一个。", "No sign-in accounts yet; create one first.")}</p>)}
      {confirmDialog}
    </div>
  );
}

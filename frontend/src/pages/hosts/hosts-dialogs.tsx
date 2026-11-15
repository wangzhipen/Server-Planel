// Importing hosts, deleting one, Agent enrollment and pausing management.
import { hostDisplayName } from "@/lib/host-name";
import { HostImportDialog } from "@/components/host-import-dialog";
import { Copy, Loader2 } from "lucide-react";
import { Button } from "@/components/ui/button";
import { Dialog, DialogContent, DialogDescription, DialogHeader, DialogTitle } from "@/components/ui/dialog";
import { localize } from "@/i18n";
import { appPath } from "@/app/routes";
import { LinuxInstallCommand } from "@/pages/hosts/shared";
import type { HostsController } from "@/pages/hosts-page";
import { Input } from "@/components/ui/input";

export function HostsDialogs({ fm }: { fm: HostsController }) {
  const { agentEnrollment, agentEnrollmentError, changeManagementState, copyAgentEnrollmentToken, deleteHost, hostActionBusy, hosts, importOpen, isAdmin, issueAgentEnrollmentToken, pendingAgentEnrollmentHostId, pendingDelete, pendingState, refreshHosts, setAgentEnrollment, setAgentEnrollmentError, setImportOpen, setPendingAgentEnrollmentHostId, setPendingDelete, setPendingState, setShowAgentEnrollmentToken, showAgentEnrollmentToken, stateError, t } = fm;
  return (
    <>
      <HostImportDialog open={importOpen} onOpenChange={setImportOpen} existing={(hosts.data?.hosts || []).map((host) => ({ address: String(host.address || ""), sshPort: host.sshPort || 22 }))} onImported={() => refreshHosts()} />
      <Dialog
        open={Boolean(pendingDelete)}
        onOpenChange={(open) => !open && setPendingDelete(null)}
      >
        <DialogContent>
          <DialogHeader>
            <DialogTitle>{t("core.confirmAction")}</DialogTitle>
            <DialogDescription>{t("core.confirmRemove")}</DialogDescription>
          </DialogHeader>
          <div className="flex justify-end gap-2">
            <Button variant="outline" onClick={() => setPendingDelete(null)}>
              {t("common.cancel")}
            </Button>
            <Button
              variant="destructive"
              disabled={hostActionBusy === "delete"}
              onClick={() => {
                if (!pendingDelete) return;
                void deleteHost(pendingDelete).finally(() => setPendingDelete(null));
              }}
            >
              {hostActionBusy === "delete" && <Loader2 className="h-4 w-4 animate-spin" />}
              {t("core.delete")}
            </Button>
          </div>
        </DialogContent>
      </Dialog>
      <Dialog
        open={Boolean(pendingAgentEnrollmentHostId)}
        onOpenChange={(open) => {
          if (!open && hostActionBusy !== "agent-enrollment") {
            setPendingAgentEnrollmentHostId(null);
            setAgentEnrollment(null);
            setAgentEnrollmentError(null);
            setShowAgentEnrollmentToken(false);
          }
        }}
      >
        <DialogContent>
          <DialogHeader>
            <DialogTitle>
              {agentEnrollment ? t("hosts.agentEnrollmentIssued") : t("hosts.reenrollAgent")}
            </DialogTitle>
            <DialogDescription>
              {agentEnrollment
                ? t("hosts.agentEnrollmentIssuedHint", {
                    minutes: Math.ceil(agentEnrollment.expiresInSeconds / 60),
                  })
                : t("hosts.agentEnrollmentConfirm", {
                    name: hostDisplayName(pendingAgentEnrollmentHostId, hosts.data?.hosts, t),
                  })}
            </DialogDescription>
          </DialogHeader>
          {agentEnrollment ? (
            <div className="space-y-3">
              <p className="rounded-md border border-amber-500/30 bg-amber-500/10 p-3 text-xs text-amber-900 dark:text-amber-200">
                {t("hosts.agentEnrollmentOneTime")}
              </p>
              <div className="space-y-1">
                <label htmlFor="host-agent-enrollment-token" className="text-xs font-medium">
                  {t("hosts.agentEnrollmentToken")}
                </label>
                <div className="flex gap-2">
                  <Input
                    id="host-agent-enrollment-token"
                    type={showAgentEnrollmentToken ? "text" : "password"}
                    autoComplete="off"
                    readOnly
                    value={agentEnrollment.registrationToken}
                    onFocus={(event) => event.currentTarget.select()}
                    className="h-10 min-w-0 flex-1 rounded-md border bg-background px-3 font-mono text-xs"
                  />
                  <Button type="button" variant="outline" onClick={() => setShowAgentEnrollmentToken((value) => !value)}>
                    {showAgentEnrollmentToken ? t("hosts.hideAgentEnrollmentToken") : t("hosts.showAgentEnrollmentToken")}
                  </Button>
                  <Button type="button" variant="outline" onClick={() => void copyAgentEnrollmentToken()}>
                    <Copy className="h-4 w-4" />
                    {t("hosts.copyAgentEnrollmentToken")}
                  </Button>
                </div>
              </div>
              {agentEnrollment.linuxInstallCommand ? <LinuxInstallCommand command={agentEnrollment.linuxInstallCommand} token={agentEnrollment.registrationToken} reveal={showAgentEnrollmentToken} /> : null}
              {agentEnrollment.installCommand ? <LinuxInstallCommand windows command={agentEnrollment.installCommand} token={agentEnrollment.registrationToken} reveal={showAgentEnrollmentToken} /> : null}
              <p className="text-xs text-muted-foreground">
                {localize("不知道怎么操作或安装失败？", "Not sure what to do, or the install failed?")}{" "}
                <a href={appPath("/agent-guide")} target="_blank" rel="noreferrer" className="text-primary underline-offset-2 hover:underline">{localize("在新标签页打开 Agent 接入指南", "Open the Agent setup guide in a new tab")}</a>
              </p>
              <div className="grid gap-2 rounded-md border bg-muted/20 p-3 text-xs sm:grid-cols-2">
                <p><span className="text-muted-foreground">{t("hosts.agentId")}: </span><span className="font-mono break-all">{agentEnrollment.agentId}</span></p>
                <p><span className="text-muted-foreground">Host ID: </span><span className="font-mono break-all">{agentEnrollment.hostId}</span></p>
                <p className="sm:col-span-2"><span className="text-muted-foreground">{t("hosts.agentPanelURL")}: </span><span className="break-all">{agentEnrollment.panelBaseURL}</span></p>
                <p className="sm:col-span-2"><span className="text-muted-foreground">{t("hosts.agentEndpoint")}: </span><span className="break-all">{agentEnrollment.agentEndpoint}</span></p>
              </div>
              <div className="flex justify-end">
                <Button type="button" onClick={() => {
                  setPendingAgentEnrollmentHostId(null);
                  setAgentEnrollment(null);
                  setAgentEnrollmentError(null);
                  setShowAgentEnrollmentToken(false);
                }}>{t("common.close")}</Button>
              </div>
            </div>
          ) : (
            <div className="space-y-3">
              <p className="rounded-md border border-destructive/30 bg-destructive/5 p-3 text-xs text-destructive">
                {t("hosts.agentEnrollmentCredentialImpact")}
              </p>
              {agentEnrollmentError && <p role="alert" className="text-sm text-destructive">{agentEnrollmentError}</p>}
              <div className="flex justify-end gap-2">
                <Button type="button" variant="outline" disabled={hostActionBusy === "agent-enrollment"} onClick={() => setPendingAgentEnrollmentHostId(null)}>
                  {t("common.cancel")}
                </Button>
                <Button type="button" disabled={!isAdmin || hostActionBusy !== null} onClick={() => void issueAgentEnrollmentToken()}>
                  {hostActionBusy === "agent-enrollment" && <Loader2 className="h-4 w-4 animate-spin" />}
                  {t("hosts.issueAgentEnrollmentToken")}
                </Button>
              </div>
            </div>
          )}
        </DialogContent>
      </Dialog>
      <Dialog open={Boolean(pendingState)} onOpenChange={(open) => { if (!open && !hostActionBusy) setPendingState(null); }}><DialogContent><DialogHeader><DialogTitle>{pendingState?.enabled ? localize("重新启用主机", "Re-enable host") : localize("停用主机", "Disable host")}</DialogTitle><DialogDescription>{localize("只改变面板管理与访问。停用拒绝新连接，按5秒周期复核并关闭已撤销的会话，新输入前再次校验权限；不关机、不停止远程 Agent。启用不会证明在线。未保存文件请先保存。", "Only panel management and access change. Disabling refuses new connections, re-checks every 5 seconds and closes revoked sessions, and re-validates before new input; it does not shut down the server or stop the Agent. Enabling does not prove the host is online. Save unsaved files first.")}</DialogDescription></DialogHeader>{stateError && <p role="alert" className="text-sm text-destructive">{stateError}{localize("，请核对当前状态后重试。", "; check the current state and retry.")}</p>}<div className="flex justify-end gap-2"><Button variant="outline" disabled={hostActionBusy !== null} onClick={() => setPendingState(null)}>{localize("取消", "Cancel")}</Button><Button disabled={hostActionBusy !== null} onClick={() => void changeManagementState()}>{hostActionBusy === "state" ? localize("正在保存…", "Saving…") : stateError ? localize("重试", "Retry") : localize("确认", "Confirm")}</Button></div></DialogContent></Dialog>
    </>
  );
}

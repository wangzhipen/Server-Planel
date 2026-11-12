// The host list beside the selected host's details, and the host form.
import { ErrorNotice } from "@/components/error-notice";
import { ExpiryChip, HostProfileCard } from "@/pages/host-profile";
import { openContextMenu } from "@/lib/context-menu";
import { hostMenuItems, startHostDrag } from "@/lib/entity-menus";
import { HostAssetChanges } from "@/pages/host-assets";
import { AgentDiagnosePanel } from "@/pages/agent-diagnose";
import { KeyRound, Loader2, Pencil, PlugZap, Server, FolderTree } from "lucide-react";
import { HostGroupsPanel, HostMetaChips, HostMetaDialog } from "@/components/host-groups";
import { Badge } from "@/components/ui/badge";
import { Checkbox } from "@/components/ui/checkbox";
import { Button } from "@/components/ui/button";
import { HostAvailabilityNotice } from "@/components/host-availability-notice";
import { Card, CardContent, CardDescription, CardHeader, CardTitle } from "@/components/ui/card";
import { Dialog, DialogContent, DialogDescription, DialogHeader, DialogTitle } from "@/components/ui/dialog";
import { Tabs, TabsContent, TabsList, TabsTrigger } from "@/components/ui/tabs";
import { localize } from "@/i18n";
import { statusLabel } from "@/i18n/status";
import { hostAvailabilityMessage } from "@/lib/host-availability";
import { HostMaintenance } from "@/pages/alert-remedy";
import { HostImpact, HostTimeline } from "@/pages/host-story";
import { EmptyState, ServiceTable, SoftwareTable, SystemOverview, statusVariant } from "@/pages/hosts/shared";
import type { HostsController } from "@/pages/hosts-page";
import { Input } from "@/components/ui/input";
import { PlainButton } from "@/components/ui/plain-button";
import { Select } from "@/components/ui/select";
import { Textarea } from "@/components/ui/textarea";

export function HostsWorkspace({ fm }: { fm: HostsController }) {
  const { acceptedCreation, availabilityState, backupConfig, beginEdit, capabilities, createCredential, createHost, credentialDraft, credentials, draft, duplicateAddressHosts, editing, formOpen, groupCounts, groupFilter, hostActionBusy, hostMeta, hostProfiles, hosts, isAdmin, metaHost, onNavigate, saveHost, selectedHost, selectedHostId, setAgentEnrollment, setAgentEnrollmentError, setBackupConfig, setCredentialDraft, setDraft, setEditing, setFormOpen, setGroupFilter, setMetaHost, setPendingAgentEnrollmentHostId, setPendingDelete, setPendingState, setSelectedHostId, setShowCredentialForm, setStateError, setStatusFilter, showCredentialForm, statusFilter, system, t, testHost, testing } = fm;
  return (
    <>
      <div className="grid gap-6 xl:grid-cols-[.8fr_1.2fr]">
        <Card>
          <CardHeader>
            <CardTitle>{t("hosts.listTitle")}</CardTitle>
          </CardHeader>
          <Dialog open={formOpen || editing !== null} onOpenChange={(open) => { if (!open && hostActionBusy === null) { setFormOpen(false); setEditing(null); setDraft({ name: "", address: "", connectionMode: "agent", credentialId: "", enabled: true }); } }}>
          <DialogContent className="max-w-xl">
            <DialogHeader>
              <DialogTitle>{editing ? localize("编辑主机", "Edit host") : localize("添加主机", "Add host")}</DialogTitle>
              <DialogDescription>
                {localize("Agent 模式：添加后在主机上运行一条安装命令即可接入；SSH 直连：需要一个登录凭据。", "Agent: run one install command on the host after adding it. Direct SSH: needs a login credential.")}{" "}
                <PlainButton type="button" className="text-primary underline-offset-2 hover:underline" onClick={() => { setFormOpen(false); onNavigate("/agent-guide"); }}>{localize("查看 Agent 接入指南", "Read the Agent setup guide")}</PlainButton>
              </DialogDescription>
            </DialogHeader>
            <form
              className="grid gap-3 sm:grid-cols-2"
              onSubmit={editing ? saveHost : createHost}
            >
              <Input
                required
                value={draft.name}
                onChange={(event) =>
                  setDraft((value) => ({ ...value, name: event.target.value }))
                }
                placeholder={t("core.host")}
                className="w-auto h-10 rounded-md border bg-background px-3 text-sm"
              />
              {duplicateAddressHosts.length > 0 && (
                <p className="rounded-md border border-amber-500/30 bg-amber-500/10 px-3 py-2 text-xs text-amber-800 dark:text-amber-200 sm:col-span-2" role="status">
                  {t("hosts.duplicateAddressHint", {
                    names: duplicateAddressHosts.map((host) => host.name || host.id).join(", "),
                  })}
                </p>
              )}
              <Input
                required
                value={draft.address}
                onChange={(event) =>
                  setDraft((value) => ({
                    ...value,
                    address: event.target.value,
                  }))
                }
                placeholder={t("core.address")}
                className="w-auto h-10 rounded-md border bg-background px-3 text-sm"
              />
              <Select
                value={draft.connectionMode}
                onChange={(event) => {
                  const connectionMode = event.target.value;
                  setDraft((value) => ({ ...value, connectionMode, credentialId: connectionMode === "direct" ? value.credentialId : "" }));
                  if (connectionMode !== "direct") {
                    setCredentialDraft({ username: "", password: "", privateKey: "" });
                    setShowCredentialForm(false);
                  }
                }}
                className="w-auto h-10 rounded-md border bg-background px-3 text-sm"
              >
                <option value="agent">{t("hosts.agentMode")}</option>
                <option value="direct">{t("hosts.directMode")}</option>
              </Select>
              {draft.connectionMode === "direct" && (
                <Select
                  required={!editing}
                  value={draft.credentialId}
                  onChange={(event) =>
                    setDraft((value) => ({ ...value, credentialId: event.target.value }))
                  }
                  aria-label={t("hosts.credential")}
                  className="w-auto h-10 rounded-md border bg-background px-3 text-sm"
                >
                  <option value="">{t("hosts.credential")}</option>
                  {credentials.data?.credentials.filter((credential) => credential.configured).map((credential) => (
                    <option key={credential.id} value={credential.id}>
                      {credential.displayName || credential.id}
                    </option>
                  ))}
                </Select>
              )}
              {draft.connectionMode === "direct" && (
                <div className="space-y-2 sm:col-span-2">
                  <Button type="button" size="sm" variant="outline" onClick={() => { if (showCredentialForm) setCredentialDraft({ username: "", password: "", privateKey: "" }); setShowCredentialForm(!showCredentialForm); }}>
                    <KeyRound className="h-4 w-4" />
                    {showCredentialForm ? t("hosts.hideCredentialForm") : t("hosts.addCredential")}
                  </Button>
                  {showCredentialForm && (
                    <div className="space-y-3 rounded-lg border border-border/70 bg-muted/20 p-3">
                      <p className="text-xs text-muted-foreground">{t("hosts.credentialFormHint")}</p>
                      <div className="grid gap-2 sm:grid-cols-2">
                        <label className="space-y-1 text-xs">
                          <span>{t("hosts.credentialUsername")}</span>
                          <Input autoComplete="username" value={credentialDraft.username} onChange={(event) => setCredentialDraft((value) => ({ ...value, username: event.target.value }))} className="h-9 w-full rounded-md border bg-background px-3 text-sm" />
                        </label>
                        <label className="space-y-1 text-xs">
                          <span>{t("hosts.credentialPassword")}</span>
                          <Input type="password" autoComplete="new-password" value={credentialDraft.password} onChange={(event) => setCredentialDraft((value) => ({ ...value, password: event.target.value }))} className="h-9 w-full rounded-md border bg-background px-3 text-sm" />
                        </label>
                      </div>
                      <label className="block space-y-1 text-xs">
                        <span>{t("hosts.credentialPrivateKey")}</span>
                        <Textarea autoComplete="off" rows={3} value={credentialDraft.privateKey} onChange={(event) => setCredentialDraft((value) => ({ ...value, privateKey: event.target.value }))} className="w-full rounded-md border bg-background px-3 py-2 font-mono text-xs" />
                      </label>
                      <div className="flex gap-2">
                        <Button type="button" size="sm" disabled={hostActionBusy !== null || !credentialDraft.username.trim() || (!credentialDraft.password && !credentialDraft.privateKey.trim())} onClick={() => void createCredential()}>
                          {hostActionBusy === "credential" && <Loader2 className="h-4 w-4 animate-spin" />}
                          {t("hosts.saveCredential")}
                        </Button>
                        <Button type="button" size="sm" variant="ghost" disabled={hostActionBusy !== null} onClick={() => { setCredentialDraft({ username: "", password: "", privateKey: "" }); setShowCredentialForm(false); }}>
                          {t("common.cancel")}
                        </Button>
                      </div>
                    </div>
                  )}
                </div>
              )}
              <label className="space-y-1 text-sm sm:col-span-2"><span className="flex items-center gap-2"><Checkbox checked={draft.enabled} disabled={hostActionBusy !== null} onChange={(event) => setDraft((value) => ({ ...value, enabled: event.target.checked }))} />{localize("启用面板管理与访问", "Enable panel management and access")}</span><span className="block text-xs text-muted-foreground">{localize("停用拒绝新业务访问，按5秒周期复核并关闭已撤销的会话，新输入前再次校验权限；不关机、不停止远程 Agent，也不改变网络。", "Disabling refuses new access, re-checks every 5 seconds and closes revoked sessions, and re-validates before new input. It does not shut down the server, stop the Agent or change networking.")}</span></label>
              {!editing && <label className="space-y-1 text-sm sm:col-span-2"><span className="flex items-center gap-2"><Checkbox checked={backupConfig} disabled={hostActionBusy !== null} onChange={(event) => setBackupConfig(event.target.checked)} />{localize("每天备份系统配置 /etc（推荐）", "Back up the system configuration (/etc) daily (recommended)")}</span><span className="block text-xs text-muted-foreground">{localize("保留 7 份。Agent 主机上线后自动开启；Windows 主机没有 /etc，不会创建。", "Seven copies kept. An Agent host starts once it is online; Windows hosts have no /etc and get none.")}</span></label>}
              <div className="flex justify-end gap-2 sm:col-span-2">
                <Button type="submit" disabled={hostActionBusy !== null}>
                  {hostActionBusy === "save" && <Loader2 className="h-4 w-4 animate-spin" />}
                  {editing ? t("core.save") : acceptedCreation.current ? localize("核对已创建记录", "Check the created record") : t("core.create")}
                </Button>
                <Button
                  type="button"
                  variant="outline"
                  disabled={hostActionBusy !== null}
                  onClick={() => {
                    setFormOpen(false);
                    setEditing(null);
                    setDraft({ name: "", address: "", connectionMode: "agent", credentialId: "", enabled: true });
                  }}
                >
                  {t("common.cancel")}
                </Button>
              </div>
            </form>
          </DialogContent>
          </Dialog>
          <CardContent className="space-y-2">
            {hosts.loading && (
              <Loader2 className="mx-auto h-5 w-5 animate-spin text-muted-foreground" />
            )}
            {isAdmin && <HostGroupsPanel groups={hostMeta.groups} tags={hostMeta.tags} counts={groupCounts} onChanged={hostMeta.reload} />}
            {metaHost && <HostMetaDialog open hostId={metaHost.id} hostName={metaHost.name} groups={hostMeta.groups} tags={hostMeta.tags} meta={hostMeta.byHost.get(metaHost.id)} onOpenChange={(open) => !open && setMetaHost(null)} onSaved={hostMeta.reload} />}
            {(hostMeta.groups.length > 0 || hostMeta.tags.length > 0) && <label className="flex items-center gap-2 text-sm">{localize("分组/标签", "Group / tag")}<Select aria-label={localize("按分组或标签筛选", "Filter by group or tag")} value={groupFilter} onChange={(event) => setGroupFilter(event.target.value)} className="w-auto h-9 rounded-md border bg-background px-2"><option value="all">{localize("全部", "All")}</option><option value="none">{localize("未分组", "Ungrouped")}</option>{hostMeta.groups.map((group) => <option key={group.id} value={`g:${group.id}`}>{group.name}</option>)}{hostMeta.tags.map((tag) => <option key={tag.id} value={`t:${tag.id}`}>#{tag.name}</option>)}</Select></label>}
            <label className="flex items-center gap-2 text-sm">{localize("管理状态", "Management state")}<Select aria-label={localize("筛选管理状态", "Filter by management state")} value={statusFilter} onChange={(event) => setStatusFilter(event.target.value)} className="w-auto h-9 rounded-md border bg-background px-2"><option value="all">{localize("全部", "All")}</option><option value="enabled">{localize("启用", "Enable")}</option><option value="disabled">{localize("停用", "Disable")}</option></Select></label>
            {hosts.data?.hosts.filter((host) => statusFilter === "all" || host.enabled === (statusFilter === "enabled")).filter((host) => {
              if (groupFilter === "all") return true;
              const meta = hostMeta.byHost.get(host.id);
              if (groupFilter === "none") return !meta?.group;
              if (groupFilter.startsWith("g:")) return meta?.group?.id === groupFilter.slice(2);
              return Boolean(meta?.tags.some((tag) => tag.id === groupFilter.slice(2)));
            }).map((host) => (
              <div
                key={host.id}
                data-host-record={host.id}
                draggable
                onDragStart={(event) => startHostDrag(event, host.id, host.name || host.address)}
                onContextMenu={(event) => openContextMenu(event, hostMenuItems(host.id, host.name, host.address), host.name || host.address)}
                className={
                  "grid w-full gap-2 rounded-lg border p-3 text-left transition-colors " +
                  (host.id === selectedHostId
                    ? "border-primary bg-accent/70"
                    : "hover:bg-muted/60")
                }
              >
                <PlainButton
                  type="button"
                  onClick={() => setSelectedHostId(host.id, { syncUrl: false })}
                  className="flex w-full min-w-0 items-center gap-3 text-left"
                >
                  <div className="grid h-10 w-10 place-items-center rounded-lg bg-muted">
                    <Server className="h-4 w-4" />
                  </div>
                  <div className="min-w-0 flex-1">
                    <p className="truncate text-sm font-medium">
                      {host.name || host.address}
                    </p>
                    <p className="mt-1 truncate text-xs text-muted-foreground">
                      {host.address} · {host.os || t("hosts.systemUnknown")}
                    </p>
                    <HostMetaChips meta={hostMeta.byHost.get(host.id)} />
                    <ExpiryChip profile={hostProfiles.byHost.get(host.id)} />
                  </div>
                  <Badge variant="secondary" title={localize("管理启用状态，不代表在线或会话就绪", "Management state; not an online or session-ready indicator")}>
                    {host.enabled ? t("hosts.enabled") : t("hosts.disabled")}
                  </Badge>
                </PlainButton>
                <div className="flex w-full flex-wrap justify-end gap-1">{isAdmin && <Button size="sm" variant="ghost" onClick={() => setMetaHost({ id: host.id, name: host.name || host.address })}><FolderTree className="h-4 w-4" />{localize("分组", "Group")}</Button>}{isAdmin && <Button size="sm" variant="outline" disabled={hostActionBusy !== null} onClick={() => { setPendingState({ id: host.id, enabled: !host.enabled }); setStateError(null); }}>{host.enabled ? localize("停用", "Disable") : localize("重新启用", "Re-enable")}</Button>}
                  <Button
                    size="sm"
                    variant="outline"
                    disabled={!host.enabled}
                    disabledReason={localize("主机已停用，请在主机管理重新启用", "Host is disabled; re-enable it in Hosts")}
                    onClick={() =>
                      onNavigate(
                        `/hosts/${encodeURIComponent(host.id)}/overview`,
                      )
                    }
                  >
                    {t("core.workspace")}
                  </Button>
                  <Button
                    size="sm"
                    variant="ghost"
                    disabled={testing !== null || !host.enabled}
                    disabledReason={!host.enabled ? localize("主机已停用，请先重新启用后测试连接", "Host is disabled; re-enable it before testing the connection") : undefined}
                    onClick={() => void testHost(host.id)}
                  >
                    <PlugZap className="h-4 w-4" />
                    {testing === host.id ? t("core.loading") : t("hosts.test")}
                  </Button>
                  <Button
                    size="sm"
                    variant="ghost"
                    disabled={!isAdmin || hostActionBusy !== null}
                    disabledReason={!isAdmin ? localize("仅管理员可以修改主机配置", "Only admins can change host settings") : undefined}
                    onClick={() => beginEdit(host)}
                  >
                    <Pencil className="h-4 w-4" />
                    {t("core.edit")}
                  </Button>
                  {isAdmin && host.connectionMode === "agent" && (
                    <Button
                      size="sm"
                      variant="outline"
                      disabled={hostActionBusy !== null || !host.enabled}
                      onClick={() => {
                        setAgentEnrollment(null);
                        setAgentEnrollmentError(null);
                        setPendingAgentEnrollmentHostId(host.id);
                      }}
                    >
                      <KeyRound className="h-4 w-4" />
                      {t("hosts.reenrollAgent")}
                    </Button>
                  )}
                  <Button
                    size="sm"
                    variant="ghost"
                    disabled={!isAdmin || hostActionBusy !== null}
                    disabledReason={!isAdmin ? localize("仅管理员可以删除主机", "Only admins can delete hosts") : undefined}
                    onClick={() => setPendingDelete(host.id)}
                  >
                    {t("core.delete")}
                  </Button>
                </div>
              </div>
            ))}
            {!hosts.loading && !hosts.error && !hosts.data?.hosts.length && (
              <HostAvailabilityNotice
                state={availabilityState}
                message={hostAvailabilityMessage(availabilityState, t, { isAdmin: true })}
              />
            )}
          </CardContent>
        </Card>
        <Card>
          <CardHeader>
            <div className="flex items-start justify-between gap-3">
              <div>
                <CardTitle>
                  {selectedHost?.name || t("hosts.selectTitle")}
                </CardTitle>
                <CardDescription>
                  {selectedHost?.address || t("hosts.selectHint")}
                </CardDescription>
              </div>
              <div className="flex flex-wrap items-center justify-end gap-2">
                {selectedHost?.id && selectedHost.enabled !== false && <HostMaintenance hostId={selectedHost.id} />}
                {capabilities.data && (
                  <Badge variant={statusVariant(capabilities.data.agent.status)}>
                    {statusLabel(capabilities.data.agent.status, t)}
                  </Badge>
                )}
              </div>
            </div>
          </CardHeader>
          <CardContent>
            {selectedHost?.id && selectedHost.enabled !== false && selectedHost.connectionMode === "agent" && !capabilities.loading && (capabilities.error || capabilities.data?.agent.status !== "online") && <AgentDiagnosePanel hostId={selectedHost.id} />}
            {selectedHost?.enabled === false ? (<div role="status" className="rounded-md border p-3 text-sm">{localize("主机已停用：管理员可编辑元数据、重新启用；业务访问继续被拒绝。地址：{address} · 连接方式：{mode} · 未检测连接状态", "The host is disabled: admins can edit its details or re-enable it; access stays refused. Address: {address} · connection: {mode} · connection not checked", { address: selectedHost.address, mode: String(selectedHost.connectionMode) })}</div>) : !selectedHostId ? (
              <EmptyState label={t("common.chooseHost")} />
            ) : capabilities.loading ? (
              <div className="flex justify-center py-12">
                <Loader2 className="h-5 w-5 animate-spin text-muted-foreground" />
              </div>
            ) : capabilities.error ? (
              <ErrorNotice error={capabilities.error} onRetry={capabilities.reload} compact className="my-6" />
            ) : (
              <Tabs defaultValue="system">
                <TabsList>
                  <TabsTrigger value="system">
                    {t("hosts.systemOverview")}
                  </TabsTrigger>
                  <TabsTrigger value="services">
                    {t("hosts.serviceCapabilities")}
                  </TabsTrigger>
                  <TabsTrigger value="software">
                    {t("hosts.softwareDiscovery")}
                  </TabsTrigger>
                  <TabsTrigger value="assets">
                    {localize("资产", "Assets")}
                  </TabsTrigger>
                  <TabsTrigger value="timeline">
                    {localize("时间线", "Timeline")}
                  </TabsTrigger>
                  <TabsTrigger value="impact">
                    {localize("影响面", "Impact")}
                  </TabsTrigger>
                </TabsList>
                <TabsContent value="system">
                  <SystemOverview
                    capabilities={capabilities.data}
                    system={system}
                    hostId={selectedHostId}
                    isAdmin={isAdmin}
                  />
                </TabsContent>
                <TabsContent value="services">
                  <ServiceTable capabilities={capabilities.data} />
                </TabsContent>
                <TabsContent value="software">
                  <SoftwareTable capabilities={capabilities.data} />
                </TabsContent>
                <TabsContent value="assets">
                  <div className="space-y-4">
                    <HostProfileCard hostId={selectedHostId} isAdmin={isAdmin} />
                    <HostAssetChanges hostId={selectedHostId} />
                  </div>
                </TabsContent>
                <TabsContent value="timeline">
                  <HostTimeline hostId={selectedHostId} hostName={selectedHost?.name || selectedHostId} onNavigate={onNavigate} />
                </TabsContent>
                <TabsContent value="impact">
                  <HostImpact hostId={selectedHostId} onNavigate={onNavigate} />
                </TabsContent>
              </Tabs>
            )}
          </CardContent>
        </Card>
      </div>
    </>
  );
}

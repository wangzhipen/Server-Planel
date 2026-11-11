import { ErrorNotice } from "@/components/error-notice";
import { ExpiryChip, HostProfileCard, useHostProfiles } from "@/pages/host-profile";
import { openContextMenu } from "@/lib/context-menu";
import { hostMenuItems, startHostDrag } from "@/lib/entity-menus";
import { HostImportDialog } from "@/components/host-import-dialog";
import { HostAssetChanges } from "@/pages/host-assets";
import { AgentDiagnosePanel } from "@/pages/agent-diagnose";
import { useEffect, useMemo, useRef, useState, type FormEvent } from "react";
import {
  Activity,
  BookOpen,
  Copy,
  Cpu,
  HardDrive,
  KeyRound,
  Loader2,
  MemoryStick,
  Pencil,
  PlugZap,
  RefreshCw,
  Server,
  Sparkles,
  Plus,
} from "lucide-react";
import { FolderTree, Upload } from "lucide-react";
import { HostGroupsPanel, HostMetaChips, HostMetaDialog, useHostMeta } from "@/components/host-groups";
import { v8Api, type V8HostCapabilities } from "@/api/v8";
import { hostConfigPolicy } from "@/pages/backup-defaults";
import { invalidateAsyncCache, useV8Query } from "@/hooks/use-v8-query";
import { reconcileHostSelection, useAppStore } from "@/stores/app-store";
import { Badge } from "@/components/ui/badge";
import { Checkbox } from "@/components/ui/checkbox";
import { Button } from "@/components/ui/button";
import { HostAvailabilityNotice } from "@/components/host-availability-notice";
import {
  Card,
  CardContent,
  CardDescription,
  CardHeader,
  CardTitle,
} from "@/components/ui/card";
import {
  Dialog,
  DialogContent,
  DialogDescription,
  DialogHeader,
  DialogTitle,
} from "@/components/ui/dialog";
import {
  Table,
  TableBody,
  TableCell,
  TableHead,
  TableHeader,
  TableRow,
} from "@/components/ui/table";
import { Tabs, TabsContent, TabsList, TabsTrigger } from "@/components/ui/tabs";
import { useI18n, localize } from "@/i18n";
import { statusLabel } from "@/i18n/status";
import { errorMessage } from "@/errors";
import { useToast } from "@/components/ui/toast";
import { appPath } from "@/app/routes";
import { hostAvailabilityMessage, readHostStatus, resolveHostAvailability } from "@/lib/host-availability";
import { copyText as copyToClipboard } from "@/lib/clipboard";
import { AgentUpgradePanel, AgentVersionDetail, friendlyVersion } from "@/pages/agent-upgrade";
import { HostMaintenance } from "@/pages/alert-remedy";
import { HostImpact, HostTimeline } from "@/pages/host-story";
import { formatTimestamp } from "@/lib/formatters";

function requireSuccess<T extends { success: boolean }>(
  response: T,
  message: string,
) {
  if (response.success !== true) throw new Error(message);
  return response;
}

type AgentEnrollmentDisplay = Pick<
  Awaited<ReturnType<typeof v8Api.issueHostAgentEnrollmentToken>>,
  "agentId" | "hostId" | "registrationToken" | "expiresInSeconds" | "panelBaseURL" | "agentEndpoint" | "linuxInstallCommand" | "installCommand"
>;

function statusVariant(status?: string) {
  if (status === "online" || status === "active" || status === "running")
    return "success" as const;
  if (status === "offline" || status === "failed") return "danger" as const;
  return "warning" as const;
}

export function HostsPage({
  onNavigate,
}: {
  onNavigate: (path: string) => void;
}) {
  const { t } = useI18n();
  const { selectedHostId, setSelectedHostId } = useAppStore();
  const { toast } = useToast();
  const [draft, setDraft] = useState({
    name: "",
    address: "",
    connectionMode: "agent",
    credentialId: "",
    enabled: true,
  });
  const mutationLock = useRef(false);
  const acceptedCreation = useRef<string | null>(null);
  const pendingSelection = useRef<string | null>(null);
  const [statusFilter, setStatusFilter] = useState("all");
  const [pendingState, setPendingState] = useState<{ id: string; enabled: boolean } | null>(null);
  const [stateError, setStateError] = useState<string | null>(null);
  const [importOpen, setImportOpen] = useState(false);
  function refreshHosts() { invalidateAsyncCache((key) => key.includes("hosts-list") || key.includes("workspace:") || key.includes("host-capabilities:")); hosts.reload(); }
  const [editing, setEditing] = useState<string | null>(null);
  const [formOpen, setFormOpen] = useState(false);
  const [pendingDelete, setPendingDelete] = useState<string | null>(null);
  const [testing, setTesting] = useState<string | null>(null);
  const [hostActionBusy, setHostActionBusy] = useState<"save" | "delete" | "credential" | "agent-enrollment" | "state" | null>(null);
  const [showCredentialForm, setShowCredentialForm] = useState(false);
  const [credentialDraft, setCredentialDraft] = useState({ username: "", password: "", privateKey: "" });
  const [pendingAgentEnrollmentHostId, setPendingAgentEnrollmentHostId] = useState<string | null>(null);
  const [backupConfig, setBackupConfig] = useState(true);
  const [agentEnrollment, setAgentEnrollment] = useState<AgentEnrollmentDisplay | null>(null);
  const [agentEnrollmentError, setAgentEnrollmentError] = useState<string | null>(null);
  const [showAgentEnrollmentToken, setShowAgentEnrollmentToken] = useState(false);
  const session = useV8Query(
    (signal) => v8Api.getCurrentSession({ signal }),
    [],
    { passSignal: true, dedupKey: "current-session" },
  );
  const isAdmin = session.data?.user?.role === "admin";
  // The Agent guide's "Add an Agent host" button lands here with ?add=agent.
  useEffect(() => {
    if (!isAdmin || new URLSearchParams(window.location.search).get("add") !== "agent") return;
    setEditing(null);
    setDraft({ name: "", address: "", connectionMode: "agent", credentialId: "", enabled: true });
    setFormOpen(true);
    const url = new URL(window.location.href);
    url.searchParams.delete("add");
    window.history.replaceState(window.history.state, "", url.toString());
  }, [isAdmin]);
  const hostMeta = useHostMeta();
  const hostProfiles = useHostProfiles();
  const [groupFilter, setGroupFilter] = useState("all");
  const [metaHost, setMetaHost] = useState<{ id: string; name: string } | null>(null);
  const groupCounts = useMemo(() => {
    const counts = new Map<string, number>();
    hostMeta.byHost.forEach((meta) => meta.group && counts.set(meta.group.id, (counts.get(meta.group.id) || 0) + 1));
    return counts;
  }, [hostMeta.byHost]);
  const hosts = useV8Query(
    (signal) =>
      v8Api
        .listHosts({ signal })
        .then((response) =>
          requireSuccess(response, t("core.operationFailed")),
        ),
    [],
    { passSignal: true, dedupKey: "hosts-list" },
  );
  const credentials = useV8Query(
    (signal) => v8Api.listCredentials({ signal }),
    [],
    { passSignal: true, dedupKey: "credentials-list" },
  );
  useEffect(() => {
    if (!hosts.data?.hosts) return;
    if (pendingSelection.current) {
      if (!hosts.data.hosts.some((host) => host.id === pendingSelection.current)) return;
      const createdId = pendingSelection.current;
      pendingSelection.current = null;
      setSelectedHostId(createdId, { syncUrl: false });
      return;
    }
    const next = reconcileHostSelection(
      selectedHostId,
      hosts.data.hosts.map((host) => host.id),
    );
    if (next !== selectedHostId) setSelectedHostId(next, { syncUrl: false });
  }, [hosts.data, selectedHostId, setSelectedHostId]);
  const selectedHost = hosts.data?.hosts.find(
    (host) => host.id === selectedHostId,
  );
  const duplicateAddressHosts = !editing && draft.address.trim()
    ? hosts.data?.hosts.filter((host) => host.address.trim().toLowerCase() === draft.address.trim().toLowerCase()) || []
    : [];
  const capabilities = useV8Query(
    (signal) =>
      selectedHostId
        ? v8Api
            .getHostCapabilities(selectedHostId, { signal })
            .then((response) =>
              requireSuccess(response, t("core.operationFailed")),
            )
        : Promise.resolve(undefined),
    [selectedHostId, selectedHost?.enabled, t],
    {
      enabled: Boolean(selectedHostId && hosts.data && selectedHost?.enabled),
      passSignal: true,
      dedupKey: selectedHostId
        ? `host-capabilities:${selectedHostId}`
        : undefined,
      cacheTtlMs: 5000,
    },
  );
  const system = capabilities.data?.system;
  const availabilityState = resolveHostAvailability({
    hostsLoaded: Boolean(hosts.data),
    hostsCount: hosts.data?.hosts.length || 0,
    selectedHostId,
    selectedHostExists: Boolean(selectedHost),
    connectionMode: selectedHost?.connectionMode,
    hostStatus: readHostStatus(selectedHost),
    agentStatus: capabilities.data?.agent.status,
    capabilityReady: Boolean(capabilities.data && !capabilities.error),
    capabilityKnown: Boolean(capabilities.data && !capabilities.error),
  });

  async function createHost(event: FormEvent) {
    event.preventDefault();
    if (!draft.address.trim() || hostActionBusy || mutationLock.current) return;
    mutationLock.current = true;
    setHostActionBusy("save");
    try {
      const response = requireSuccess(
        acceptedCreation.current ? await v8Api.getHost(acceptedCreation.current) : await v8Api.createHost({
          name: draft.name.trim(),
          address: draft.address.trim(),
          connectionMode: draft.connectionMode,
          os: "",
          environment: "",
          monitorType: "",
          sshPort: 22,
          rdpPort: 3389,
          credentialId: draft.credentialId.trim(),
          enabled: draft.enabled,
        }),
        t("core.operationFailed"),
      );
      acceptedCreation.current = response.host.id;
      const persisted = requireSuccess(await v8Api.getHost(response.host.id), t("core.operationFailed"));
      if (persisted.host.enabled !== draft.enabled) throw new Error(localize("已保存状态不一致，请刷新核对", "The saved state does not match; refresh and check"));
      const createdHostId = response.host.id;
      acceptedCreation.current = null;
      const wantsBackup = backupConfig;
      const hostLabel = draft.name.trim() || draft.address.trim();
      pendingSelection.current = createdHostId;
      setSelectedHostId(createdHostId, { syncUrl: false });
      setDraft({ name: "", address: "", connectionMode: "agent", credentialId: "", enabled: true });
      setFormOpen(false);
      refreshHosts();
      if (draft.connectionMode === "direct" && response.host.enabled) {
        try {
          const result = requireSuccess(
            await v8Api.getHostCapabilities(createdHostId),
            t("core.operationFailed"),
          );
          if (result.agent?.status !== "online") {
            throw new Error(result.agent?.status || t("hosts.testUnavailable"));
          }
          toast(t("core.hostAdded"), t("hosts.testPassed"));
          const system = String(result.system?.os || "");
          if (wantsBackup && system && !/windows/i.test(system)) await addConfigBackup(createdHostId, hostLabel, true);
          onNavigate(`/hosts/${encodeURIComponent(createdHostId)}/overview`);
        } catch (error) {
          toast(t("hosts.savedConnectionFailed"), errorMessage(error, t));
        }
      } else if (draft.connectionMode === "agent" && response.host.enabled) {
        // A new Agent host is only useful once the Agent is installed, so go
        // straight to its install command instead of an empty overview.
        setAgentEnrollment(null);
        setAgentEnrollmentError(null);
        setPendingAgentEnrollmentHostId(createdHostId);
        toast(t("core.hostAdded"));
        if (wantsBackup) await addConfigBackup(createdHostId, hostLabel, false);
        try {
          await loadAgentEnrollment(createdHostId);
        } catch (error) {
          setAgentEnrollmentError(errorMessage(error, t));
        }
      } else {
        toast(t("core.hostAdded"));
      }
    } catch (error) {
      toast(t("core.operationFailed"), errorMessage(error, t));
    } finally {
      mutationLock.current = false;
      setHostActionBusy(null);
    }
  }

  async function createCredential() {
    if (hostActionBusy || !credentialDraft.username.trim() || (!credentialDraft.password && !credentialDraft.privateKey.trim())) return;
    setHostActionBusy("credential");
    try {
      const response = requireSuccess(
        await v8Api.createCredential({
          username: credentialDraft.username.trim(),
          password: credentialDraft.password,
          privateKey: credentialDraft.privateKey,
        }),
        t("core.operationFailed"),
      );
      const credentialId = response.credential?.id;
      if (!credentialId) throw new Error(t("core.operationFailed"));
      setDraft((value) => ({ ...value, connectionMode: "direct", credentialId }));
      setCredentialDraft({ username: "", password: "", privateKey: "" });
      setShowCredentialForm(false);
      credentials.reload();
      toast(t("hosts.credentialSaved"), t("hosts.credentialSavedHint"));
    } catch (error) {
      toast(t("hosts.credentialSaveFailed"), errorMessage(error, t));
    } finally {
      mutationLock.current = false;
      setHostActionBusy(null);
    }
  }

  async function deleteHost(hostId: string) {
    if (hostActionBusy) return;
    setHostActionBusy("delete");
    try {
      requireSuccess(
        await v8Api.deleteHost(hostId, { confirm: true }),
        t("core.operationFailed"),
      );
      toast(t("core.hostDeleted"));
      if (selectedHostId === hostId) setSelectedHostId("");
      refreshHosts();
    } catch (error) {
      toast(t("core.operationFailed"), errorMessage(error, t));
    } finally {
      mutationLock.current = false;
      setHostActionBusy(null);
    }
  }

  function beginEdit(host: typeof selectedHost) {
    if (!host) return;
    setEditing(host.id);
    setDraft({
      name: host.name || "",
      address: host.address,
      connectionMode: String(host.connectionMode || "agent"),
      credentialId: "",
      enabled: host.enabled,
    });
  }

  async function saveHost(event: FormEvent) {
    event.preventDefault();
    if (!editing || !draft.address.trim() || hostActionBusy || mutationLock.current) return;
    mutationLock.current = true;
    setHostActionBusy("save");
    try {
      requireSuccess(
        await v8Api.updateHost(editing, {
          name: draft.name.trim(),
          address: draft.address.trim(),
          connectionMode: draft.connectionMode,
          os: "",
          environment: "",
          monitorType: "",
          sshPort: 22,
          rdpPort: 3389,
          credentialId: draft.credentialId.trim(),
          enabled: draft.enabled,
        }),
        t("core.operationFailed"),
      );
      const persisted = requireSuccess(await v8Api.getHost(editing), t("core.operationFailed"));
      if (persisted.host.enabled !== draft.enabled) throw new Error(localize("已保存状态不一致，请刷新核对", "The saved state does not match; refresh and check"));
      toast(t("core.saveSuccess"));
      setEditing(null);
      setDraft({ name: "", address: "", connectionMode: "agent", credentialId: "", enabled: true });
      refreshHosts();
    } catch (error) {
      toast(t("core.operationFailed"), errorMessage(error, t));
    } finally {
      mutationLock.current = false;
      setHostActionBusy(null);
    }
  }

  async function changeManagementState() {
    if (!pendingState || !isAdmin || mutationLock.current) return;
    const host = hosts.data?.hosts.find((item) => item.id === pendingState.id);
    if (!host) return;
    mutationLock.current = true; setHostActionBusy("state"); setStateError(null);
    try {
      requireSuccess(await v8Api.updateHost(host.id, { ...host, credentialId: "", enabled: pendingState.enabled }), t("core.operationFailed"));
      const persisted = requireSuccess(await v8Api.getHost(host.id), t("core.operationFailed"));
      if (persisted.host.enabled !== pendingState.enabled) throw new Error(localize("状态未确认，请刷新后重试", "State not confirmed; refresh and retry"));
      refreshHosts(); setPendingState(null);
      toast(persisted.host.enabled ? localize("主机已启用", "Host enabled") : localize("主机已停用", "Host disabled"), localize("管理状态已保存，不代表连接检测成功或远程服务器启停。", "The management state is saved; it does not mean the connection check passed or the server was started or stopped."));
    } catch (error) { setStateError(errorMessage(error, t)); }
    finally { mutationLock.current = false; setHostActionBusy(null); }
  }

  async function testHost(hostId: string) {
    if (testing) return;
    setTesting(hostId);
    try {
      const result = requireSuccess(
        await v8Api.getHostCapabilities(hostId),
        t("core.operationFailed"),
      );
      toast(
        result.agent?.status === "online"
          ? t("hosts.testPassed")
          : t("hosts.testUnavailable"),
        localize("{status} · 检查的是已保存配置，测试不会保存编辑内容。", "{status} · this checks the saved settings; testing does not save your edits.", { status: String(result.agent?.status || t("common.unknown")) }),
      );
      if (hostId === selectedHostId) capabilities.reload();
      refreshHosts();
    } catch (error) {
      toast(t("hosts.testFailed"), errorMessage(error, t));
    } finally {
      setTesting(null);
    }
  }

  // The host exists either way: a backup that cannot be saved is reported,
  // never a reason to call the host's creation failed.
  async function addConfigBackup(hostId: string, name: string, enabled: boolean) {
    try {
      await v8Api.createBackupPolicy(hostConfigPolicy(hostId, name, enabled, localize));
    } catch (error) {
      toast(localize("主机已添加，但系统配置备份没有保存", "Host added, but the configuration backup was not saved"), errorMessage(error, t));
    }
  }

  // Issues a one-time token and shows the install command for hostId.
  async function loadAgentEnrollment(hostId: string) {
    const response = requireSuccess(
      await v8Api.issueHostAgentEnrollmentToken(hostId),
      t("hosts.agentEnrollmentFailed"),
    );
    if (response.hostId !== hostId || !response.agentId || !response.registrationToken) {
      throw new Error(t("hosts.agentEnrollmentFailed"));
    }
    // Keep only the one-time fields needed by this dialog. The Linux
    // one-liner embeds the same token and is masked until revealed.
    setAgentEnrollment({
      agentId: response.agentId,
      hostId: response.hostId,
      registrationToken: response.registrationToken,
      expiresInSeconds: response.expiresInSeconds,
      panelBaseURL: response.panelBaseURL,
      agentEndpoint: response.agentEndpoint,
      linuxInstallCommand: response.linuxInstallCommand,
      installCommand: response.installCommand,
    });
    setShowAgentEnrollmentToken(false);
  }

  async function issueAgentEnrollmentToken() {
    const hostId = pendingAgentEnrollmentHostId;
    const host = hosts.data?.hosts.find((item) => item.id === hostId);
    if (!hostId || !host || host.connectionMode !== "agent" || !host.enabled || !isAdmin || hostActionBusy) return;
    setHostActionBusy("agent-enrollment");
    setAgentEnrollmentError(null);
    try {
      await loadAgentEnrollment(hostId);
      refreshHosts();
    } catch (error) {
      const message = errorMessage(error, t);
      setAgentEnrollmentError(message);
      toast(t("hosts.agentEnrollmentFailed"), message);
    } finally {
      mutationLock.current = false;
      setHostActionBusy(null);
    }
  }

  async function copyAgentEnrollmentToken() {
    if (!agentEnrollment?.registrationToken) return;
    try {
      await copyToClipboard(agentEnrollment.registrationToken);
      toast(t("hosts.agentEnrollmentCopied"));
    } catch {
      toast(t("hosts.agentEnrollmentCopyFailed"));
    }
  }

  return (
    <div className="space-y-6">
      <div className="flex flex-wrap items-center gap-3">
        <p className="text-sm text-muted-foreground">
          {hosts.loading ? t("core.loading") : localize("共 {count} 台服务器", "{count} servers", { count: hosts.data?.hosts.length || 0 })}
        </p>
        <div className="ml-auto flex gap-2">
          <Button variant="outline" onClick={() => onNavigate("/agent-guide")}>
            <BookOpen className="h-4 w-4" />
            {localize("Agent 接入指南", "Agent setup guide")}
          </Button>
          {isAdmin && (
            <Button onClick={() => { setEditing(null); setDraft({ name: "", address: "", connectionMode: "agent", credentialId: "", enabled: true }); setBackupConfig(true); setFormOpen(true); }}>
              <Plus className="h-4 w-4" />
              {localize("添加主机", "Add host")}
            </Button>
          )}
          {isAdmin && (
            <Button variant="outline" onClick={() => setImportOpen(true)}>
              <Upload className="h-4 w-4" />
              {localize("批量导入", "Import")}
            </Button>
          )}
          <Button variant="outline" onClick={hosts.reload}>
            <RefreshCw className="h-4 w-4" />
            {t("hosts.refresh")}
          </Button>
        </div>
      </div>
      {hosts.error && (
        <ErrorNotice error={hosts.error} onRetry={hosts.reload} compact />
      )}
      {isAdmin && <AgentUpgradePanel />}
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
                <button type="button" className="text-primary underline-offset-2 hover:underline" onClick={() => { setFormOpen(false); onNavigate("/agent-guide"); }}>{localize("查看 Agent 接入指南", "Read the Agent setup guide")}</button>
              </DialogDescription>
            </DialogHeader>
            <form
              className="grid gap-3 sm:grid-cols-2"
              onSubmit={editing ? saveHost : createHost}
            >
              <input
                required
                value={draft.name}
                onChange={(event) =>
                  setDraft((value) => ({ ...value, name: event.target.value }))
                }
                placeholder={t("core.host")}
                className="h-10 rounded-md border bg-background px-3 text-sm"
              />
              {duplicateAddressHosts.length > 0 && (
                <p className="rounded-md border border-amber-500/30 bg-amber-500/10 px-3 py-2 text-xs text-amber-800 dark:text-amber-200 sm:col-span-2" role="status">
                  {t("hosts.duplicateAddressHint", {
                    names: duplicateAddressHosts.map((host) => host.name || host.id).join(", "),
                  })}
                </p>
              )}
              <input
                required
                value={draft.address}
                onChange={(event) =>
                  setDraft((value) => ({
                    ...value,
                    address: event.target.value,
                  }))
                }
                placeholder={t("core.address")}
                className="h-10 rounded-md border bg-background px-3 text-sm"
              />
              <select
                value={draft.connectionMode}
                onChange={(event) => {
                  const connectionMode = event.target.value;
                  setDraft((value) => ({ ...value, connectionMode, credentialId: connectionMode === "direct" ? value.credentialId : "" }));
                  if (connectionMode !== "direct") {
                    setCredentialDraft({ username: "", password: "", privateKey: "" });
                    setShowCredentialForm(false);
                  }
                }}
                className="h-10 rounded-md border bg-background px-3 text-sm"
              >
                <option value="agent">{t("hosts.agentMode")}</option>
                <option value="direct">{t("hosts.directMode")}</option>
              </select>
              {draft.connectionMode === "direct" && (
                <select
                  required={!editing}
                  value={draft.credentialId}
                  onChange={(event) =>
                    setDraft((value) => ({ ...value, credentialId: event.target.value }))
                  }
                  aria-label={t("hosts.credential")}
                  className="h-10 rounded-md border bg-background px-3 text-sm"
                >
                  <option value="">{t("hosts.credential")}</option>
                  {credentials.data?.credentials.filter((credential) => credential.configured).map((credential) => (
                    <option key={credential.id} value={credential.id}>
                      {credential.displayName || credential.id}
                    </option>
                  ))}
                </select>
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
                          <input autoComplete="username" value={credentialDraft.username} onChange={(event) => setCredentialDraft((value) => ({ ...value, username: event.target.value }))} className="h-9 w-full rounded-md border bg-background px-3 text-sm" />
                        </label>
                        <label className="space-y-1 text-xs">
                          <span>{t("hosts.credentialPassword")}</span>
                          <input type="password" autoComplete="new-password" value={credentialDraft.password} onChange={(event) => setCredentialDraft((value) => ({ ...value, password: event.target.value }))} className="h-9 w-full rounded-md border bg-background px-3 text-sm" />
                        </label>
                      </div>
                      <label className="block space-y-1 text-xs">
                        <span>{t("hosts.credentialPrivateKey")}</span>
                        <textarea autoComplete="off" rows={3} value={credentialDraft.privateKey} onChange={(event) => setCredentialDraft((value) => ({ ...value, privateKey: event.target.value }))} className="w-full rounded-md border bg-background px-3 py-2 font-mono text-xs" />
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
              <label className="space-y-1 text-sm sm:col-span-2"><span className="flex items-center gap-2"><input type="checkbox" checked={draft.enabled} disabled={hostActionBusy !== null} onChange={(event) => setDraft((value) => ({ ...value, enabled: event.target.checked }))} />{localize("启用面板管理与访问", "Enable panel management and access")}</span><span className="block text-xs text-muted-foreground">{localize("停用拒绝新业务访问，按5秒周期复核并关闭已撤销的会话，新输入前再次校验权限；不关机、不停止远程 Agent，也不改变网络。", "Disabling refuses new access, re-checks every 5 seconds and closes revoked sessions, and re-validates before new input. It does not shut down the server, stop the Agent or change networking.")}</span></label>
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
            {(hostMeta.groups.length > 0 || hostMeta.tags.length > 0) && <label className="flex items-center gap-2 text-sm">{localize("分组/标签", "Group / tag")}<select aria-label={localize("按分组或标签筛选", "Filter by group or tag")} value={groupFilter} onChange={(event) => setGroupFilter(event.target.value)} className="h-9 rounded-md border bg-background px-2"><option value="all">{localize("全部", "All")}</option><option value="none">{localize("未分组", "Ungrouped")}</option>{hostMeta.groups.map((group) => <option key={group.id} value={`g:${group.id}`}>{group.name}</option>)}{hostMeta.tags.map((tag) => <option key={tag.id} value={`t:${tag.id}`}>#{tag.name}</option>)}</select></label>}
            <label className="flex items-center gap-2 text-sm">{localize("管理状态", "Management state")}<select aria-label={localize("筛选管理状态", "Filter by management state")} value={statusFilter} onChange={(event) => setStatusFilter(event.target.value)} className="h-9 rounded-md border bg-background px-2"><option value="all">{localize("全部", "All")}</option><option value="enabled">{localize("启用", "Enable")}</option><option value="disabled">{localize("停用", "Disable")}</option></select></label>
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
                <button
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
                </button>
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
                    name: hosts.data?.hosts.find((host) => host.id === pendingAgentEnrollmentHostId)?.name || pendingAgentEnrollmentHostId || "",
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
                  <input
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
    </div>
  );
}

function SystemOverview({
  capabilities,
  system,
  hostId,
  isAdmin,
}: {
  capabilities?: V8HostCapabilities;
  system?: V8HostCapabilities["system"];
  hostId: string;
  isAdmin: boolean;
}) {
  const { t } = useI18n();
  return (
    <div className="space-y-5">
      <div className="grid gap-3 sm:grid-cols-3">
        <Info
          icon={Cpu}
          label={t("hosts.cpuModel")}
          value={system?.cpuModel || "—"}
        />
        <Info
          icon={MemoryStick}
          label={t("hosts.memoryInfo")}
          value={system?.memory ? t("common.collected") : "—"}
        />
        <Info
          icon={HardDrive}
          label={t("hosts.diskInfo")}
          value={
            system?.disks?.length
              ? t("common.mountPoints", { count: system.disks.length })
              : "—"
          }
        />
      </div>
      <div className="grid gap-3 sm:grid-cols-2">
        <Detail label={t("hosts.hostname")} value={system?.hostname} />
        <Detail
          label={t("hosts.systemVersion")}
          value={(system?.os || "—") + " " + (system?.osVersion || "")}
        />
        <Detail label={t("hosts.kernel")} value={system?.kernel} />
        <Detail label={t("hosts.architecture")} value={system?.architecture} />
        {capabilities?.agent.version && isAdmin ? (
          <AgentVersionDetail hostId={hostId} version={capabilities.agent.version} isAdmin={isAdmin} />
        ) : (
          <Detail
            label={t("common.agent")}
            value={friendlyVersion(capabilities?.agent.version)}
          />
        )}
        <Detail
          label={t("hosts.lastHeartbeat")}
          value={formatTimestamp(capabilities?.agent.lastHeartbeat)}
        />
      </div>
    </div>
  );
}
function ServiceTable({ capabilities }: { capabilities?: V8HostCapabilities }) {
  const { t } = useI18n();
  return (
    <Table>
      <TableHeader>
        <TableRow>
          <TableHead>{t("hosts.services")}</TableHead>
          <TableHead>{t("common.status")}</TableHead>
          <TableHead>{t("hosts.capability")}</TableHead>
        </TableRow>
      </TableHeader>
      <TableBody>
        {capabilities?.services?.map((service) => (
          <TableRow key={service.name}>
            <TableCell className="font-medium">{service.name}</TableCell>
            <TableCell>
              <Badge variant={statusVariant(service.status)}>
                {statusLabel(service.status, t)}
              </Badge>
            </TableCell>
            <TableCell className="text-xs text-muted-foreground">
              {service.canViewLogs
                ? t("hosts.canViewLogs")
                : t("hosts.noLogPermission")}
              {service.canRestart ? " · " + t("hosts.canRestart") : ""}
            </TableCell>
          </TableRow>
        ))}
      </TableBody>
    </Table>
  );
}
function SoftwareTable({
  capabilities,
}: {
  capabilities?: V8HostCapabilities;
}) {
  const { t } = useI18n();
  return (
    <Table>
      <TableHeader>
        <TableRow>
          <TableHead>{t("hosts.software")}</TableHead>
          <TableHead>{t("hosts.install")}</TableHead>
          <TableHead>{t("common.status")}</TableHead>
        </TableRow>
      </TableHeader>
      <TableBody>
        {capabilities?.software?.map((software) => (
          <TableRow key={software.name}>
            <TableCell className="font-medium">{software.name}</TableCell>
            <TableCell>
              <Badge variant={software.installed ? "success" : "secondary"}>
                {software.installed
                  ? t("common.installed")
                  : t("common.notFound")}
              </Badge>
            </TableCell>
            <TableCell className="text-sm text-muted-foreground">
              {statusLabel(software.status, t)}
            </TableCell>
          </TableRow>
        ))}
      </TableBody>
    </Table>
  );
}
function Info({
  icon: Icon,
  label,
  value,
}: {
  icon: typeof Activity;
  label: string;
  value: string;
}) {
  return (
    <div className="rounded-lg border bg-muted/30 p-4">
      <Icon className="h-4 w-4 text-primary" />
      <p className="mt-3 text-xs text-muted-foreground">{label}</p>
      <p className="mt-1 truncate text-sm font-medium">{value}</p>
    </div>
  );
}
function Detail({ label, value }: { label: string; value?: string }) {
  return (
    <div className="flex items-center justify-between border-b py-3 text-sm last:border-0">
      <span className="text-muted-foreground">{label}</span>
      <span className="max-w-[60%] truncate font-medium">{value || "—"}</span>
    </div>
  );
}
function EmptyState({ label }: { label: string }) {
  return (
    <div className="flex flex-col items-center justify-center py-12 text-sm text-muted-foreground">
      <Activity className="mb-3 h-6 w-6" />
      {label}

    </div>
  );
}

function LinuxInstallCommand({ command, token, reveal, windows }: { command: string; token: string; reveal: boolean; windows?: boolean }) {
  const { tx } = useI18n();
  const { toast } = useToast();
  const shown = reveal ? command : command.split(token).join("••••••••");
  return (
    <div className="space-y-1.5 rounded-md border border-primary/30 bg-primary/5 p-3">
      <div className="flex items-center justify-between gap-2">
        <p className="text-xs font-medium">{windows ? tx("Windows 一键安装（在目标主机上以管理员身份打开 PowerShell 执行）", "Windows one-line install (run in an administrator PowerShell on the target host)") : tx("Linux 一键安装（在目标主机上以 root 执行）", "Linux one-line install (run as root on the target host)")}</p>
        <Button type="button" size="sm" variant="outline" onClick={() => { void copyToClipboard(command).then(() => toast(tx("安装命令已复制", "Install command copied")), () => toast(tx("复制失败", "Copy failed"))); }}>
          <Copy className="h-4 w-4" />
          {tx("复制命令", "Copy command")}
        </Button>
      </div>
      <pre className="overflow-x-auto whitespace-pre-wrap break-all rounded border bg-muted/40 p-2 font-mono text-[11px] leading-5 text-foreground">{shown}</pre>
      <p className="text-[11px] text-muted-foreground">{windows ? tx("脚本会从本面板下载与当前版本一致的 Windows Agent 并校验 SHA-256，安装为 ServerPanelAgent 系统服务。远程桌面：专业版/Server 走原生 RDP（3389），家庭版由 Agent 直接共享屏幕（含登录界面），无需另装 VNC。", "The script downloads the Windows Agent matching this panel, verifies its SHA-256 and installs the ServerPanelAgent service. Remote desktop: Pro/Server use native RDP (3389); on Home the Agent shares the screen itself, sign-in screen included, with no VNC to install.") : tx("脚本会从本面板下载与当前版本一致的 Agent 并校验 SHA-256，安装为受限的系统服务；检测到 Docker 时会一并安装受限 Docker 代理。默认允许的文件目录：/var/www、/tmp、/var/log、/opt/server-panel/apps，可用 ALLOWED_ROOTS=目录1:目录2 覆盖。", "The script downloads the Agent matching this panel, verifies its SHA-256 and installs it as a restricted service; with Docker present it also installs the restricted Docker broker. Default file roots: /var/www, /tmp, /var/log, /opt/server-panel/apps; override with ALLOWED_ROOTS=dir1:dir2.")}</p>
    </div>
  );
}

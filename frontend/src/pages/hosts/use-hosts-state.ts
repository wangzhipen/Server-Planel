// The hosts page's state and actions: the list, the selection, the host form,
// credentials, deleting, testing and Agent enrollment.
import { useHostProfiles } from "@/pages/host-profile";
import { useEffect, useMemo, useRef, useState, type FormEvent } from "react";
import { useHostMeta } from "@/components/host-groups";
import { v8Api } from "@/api/v8";
import { hostConfigPolicy } from "@/pages/backup-defaults";
import { invalidateAsyncCache, useV8Query } from "@/hooks/use-v8-query";
import { reconcileHostSelection, useAppStore } from "@/stores/app-store";
import { useI18n, localize } from "@/i18n";
import { errorMessage } from "@/errors";
import { useToast } from "@/components/ui/toast";
import { readHostStatus, resolveHostAvailability } from "@/lib/host-availability";
import { copyText as copyToClipboard } from "@/lib/clipboard";
import { type AgentEnrollmentDisplay, requireSuccess } from "@/pages/hosts/shared";
import { isHostKeyError } from "@/pages/hosts/ssh-host-key";
import type { HostsPageProps } from "@/pages/hosts-page";

export function useHostsState(props: HostsPageProps) {
  const {
    onNavigate,
  } = props;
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
  const [pendingState, setPendingState] = useState<{ id: string; enabled: boolean } | null>(null);
  const [stateError, setStateError] = useState<string | null>(null);
  const [importOpen, setImportOpen] = useState(false);
  // The host whose SSH key dialog is open (after a refused key).
  const [hostKeyHostId, setHostKeyHostId] = useState<string | null>(null);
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
          if (isAdmin && isHostKeyError(error)) { toast(t("sshHostKey.savedNeedsKey")); setHostKeyHostId(createdHostId); } else toast(t("hosts.savedConnectionFailed"), errorMessage(error, t));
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
  async function deleteHost(hostId: string): Promise<boolean> {
    if (hostActionBusy) return false;
    setHostActionBusy("delete");
    try {
      requireSuccess(
        await v8Api.deleteHost(hostId, { confirm: true }),
        t("core.operationFailed"),
      );
      toast(t("core.hostDeleted"));
      if (selectedHostId === hostId) setSelectedHostId("");
      refreshHosts();
      return true;
    } catch (error) {
      toast(t("core.operationFailed"), errorMessage(error, t));
      return false;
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
      if (isAdmin && isHostKeyError(error)) setHostKeyHostId(hostId);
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
  return { hostKeyHostId, setHostKeyHostId, onNavigate, t, selectedHostId, setSelectedHostId, toast, draft, setDraft, mutationLock, acceptedCreation, pendingSelection, pendingState, setPendingState, stateError, setStateError, importOpen, setImportOpen, refreshHosts, editing, setEditing, formOpen, setFormOpen, pendingDelete, setPendingDelete, testing, setTesting, hostActionBusy, setHostActionBusy, showCredentialForm, setShowCredentialForm, credentialDraft, setCredentialDraft, pendingAgentEnrollmentHostId, setPendingAgentEnrollmentHostId, backupConfig, setBackupConfig, agentEnrollment, setAgentEnrollment, agentEnrollmentError, setAgentEnrollmentError, showAgentEnrollmentToken, setShowAgentEnrollmentToken, session, isAdmin, hostMeta, hostProfiles, metaHost, setMetaHost, groupCounts, hosts, credentials, selectedHost, duplicateAddressHosts, capabilities, system, availabilityState, createHost, createCredential, deleteHost, beginEdit, saveHost, changeManagementState, testHost, addConfigBackup, loadAgentEnrollment, issueAgentEnrollmentToken, copyAgentEnrollmentToken };
}

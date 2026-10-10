import { useEffect, useState, type FormEvent } from "react";
import {
  Activity,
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
} from "lucide-react";
import { v8Api, type V8HostCapabilities } from "@/api/v8";
import { useV8Query } from "@/hooks/use-v8-query";
import { reconcileHostSelection, useAppStore } from "@/stores/app-store";
import { Badge } from "@/components/ui/badge";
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
import { useI18n } from "@/i18n";
import { statusLabel } from "@/i18n/status";
import { errorMessage } from "@/errors";
import { useToast } from "@/components/ui/toast";
import { hostAvailabilityMessage, readHostStatus, resolveHostAvailability } from "@/lib/host-availability";

function requireSuccess<T extends { success: boolean }>(
  response: T,
  message: string,
) {
  if (response.success !== true) throw new Error(message);
  return response;
}

type AgentEnrollmentDisplay = Pick<
  Awaited<ReturnType<typeof v8Api.issueHostAgentEnrollmentToken>>,
  "agentId" | "hostId" | "registrationToken" | "expiresInSeconds" | "panelBaseURL" | "agentEndpoint"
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
  });
  const [editing, setEditing] = useState<string | null>(null);
  const [pendingDelete, setPendingDelete] = useState<string | null>(null);
  const [testing, setTesting] = useState<string | null>(null);
  const [hostActionBusy, setHostActionBusy] = useState<"save" | "delete" | "credential" | "agent-enrollment" | null>(null);
  const [showCredentialForm, setShowCredentialForm] = useState(false);
  const [credentialDraft, setCredentialDraft] = useState({ username: "", password: "", privateKey: "" });
  const [pendingAgentEnrollmentHostId, setPendingAgentEnrollmentHostId] = useState<string | null>(null);
  const [agentEnrollment, setAgentEnrollment] = useState<AgentEnrollmentDisplay | null>(null);
  const [agentEnrollmentError, setAgentEnrollmentError] = useState<string | null>(null);
  const [showAgentEnrollmentToken, setShowAgentEnrollmentToken] = useState(false);
  const session = useV8Query(
    (signal) => v8Api.getCurrentSession({ signal }),
    [],
    { passSignal: true, dedupKey: "session" },
  );
  const isAdmin = session.data?.user?.role === "admin";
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
    const next = reconcileHostSelection(
      selectedHostId,
      hosts.data.hosts.map((host) => host.id),
    );
    if (next !== selectedHostId) setSelectedHostId(next);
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
    [selectedHostId, t],
    {
      enabled: Boolean(selectedHostId && hosts.data && selectedHost),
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
    if (!draft.address.trim() || hostActionBusy) return;
    setHostActionBusy("save");
    try {
      const response = requireSuccess(
        await v8Api.createHost({
          name: draft.name.trim(),
          address: draft.address.trim(),
          connectionMode: draft.connectionMode,
          os: "",
          environment: "",
          monitorType: "",
          sshPort: 22,
          rdpPort: 3389,
          credentialId: draft.credentialId.trim(),
          enabled: true,
        }),
        t("core.operationFailed"),
      );
      const createdHostId = response.host.id;
      setSelectedHostId(createdHostId);
      setDraft({ name: "", address: "", connectionMode: "agent", credentialId: "" });
      hosts.reload();
      if (draft.connectionMode === "direct") {
        try {
          const result = requireSuccess(
            await v8Api.getHostCapabilities(createdHostId),
            t("core.operationFailed"),
          );
          if (result.agent?.status !== "online") {
            throw new Error(result.agent?.status || t("hosts.testUnavailable"));
          }
          toast(t("core.hostAdded"), t("hosts.testPassed"));
          onNavigate(`/hosts/${encodeURIComponent(createdHostId)}/overview`);
        } catch (error) {
          toast(t("hosts.savedConnectionFailed"), errorMessage(error, t));
        }
      } else {
        toast(t("core.hostAdded"));
      }
    } catch (error) {
      toast(t("core.operationFailed"), errorMessage(error, t));
    } finally {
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
      hosts.reload();
    } catch (error) {
      toast(t("core.operationFailed"), errorMessage(error, t));
    } finally {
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
    });
  }

  async function saveHost(event: FormEvent) {
    event.preventDefault();
    if (!editing || !draft.address.trim() || hostActionBusy) return;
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
          enabled: true,
        }),
        t("core.operationFailed"),
      );
      toast(t("core.saveSuccess"));
      setEditing(null);
      setDraft({ name: "", address: "", connectionMode: "agent", credentialId: "" });
      hosts.reload();
    } catch (error) {
      toast(t("core.operationFailed"), errorMessage(error, t));
    } finally {
      setHostActionBusy(null);
    }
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
        `${result.agent?.status || t("common.unknown")} · 检查的是已保存配置，测试不会保存编辑内容。`,
      );
      if (hostId === selectedHostId) capabilities.reload();
      hosts.reload();
    } catch (error) {
      toast(t("hosts.testFailed"), errorMessage(error, t));
    } finally {
      setTesting(null);
    }
  }

  async function issueAgentEnrollmentToken() {
    const hostId = pendingAgentEnrollmentHostId;
    const host = hosts.data?.hosts.find((item) => item.id === hostId);
    if (!hostId || !host || host.connectionMode !== "agent" || !host.enabled || !isAdmin || hostActionBusy) return;
    setHostActionBusy("agent-enrollment");
    setAgentEnrollmentError(null);
    try {
      const response = requireSuccess(
        await v8Api.issueHostAgentEnrollmentToken(hostId),
        t("hosts.agentEnrollmentFailed"),
      );
      if (response.hostId !== hostId || !response.agentId || !response.registrationToken) {
        throw new Error(t("hosts.agentEnrollmentFailed"));
      }
      // Keep only the one-time fields needed by this dialog. In particular,
      // the response's installCommand embeds the token and is never retained.
      setAgentEnrollment({
        agentId: response.agentId,
        hostId: response.hostId,
        registrationToken: response.registrationToken,
        expiresInSeconds: response.expiresInSeconds,
        panelBaseURL: response.panelBaseURL,
        agentEndpoint: response.agentEndpoint,
      });
      setShowAgentEnrollmentToken(false);
      hosts.reload();
    } catch (error) {
      const message = errorMessage(error, t);
      setAgentEnrollmentError(message);
      toast(t("hosts.agentEnrollmentFailed"), message);
    } finally {
      setHostActionBusy(null);
    }
  }

  async function copyAgentEnrollmentToken() {
    if (!agentEnrollment?.registrationToken) return;
    try {
      await navigator.clipboard.writeText(agentEnrollment.registrationToken);
      toast(t("hosts.agentEnrollmentCopied"));
    } catch {
      toast(t("hosts.agentEnrollmentCopyFailed"));
    }
  }

  return (
    <div className="space-y-6">
      <div className="flex flex-col justify-between gap-4 md:flex-row md:items-end">
        <div>
          <p className="text-2xl font-semibold tracking-tight">
            {t("hosts.title")}
          </p>
          <p className="mt-1 text-sm text-muted-foreground">
            {t("hosts.description")}
          </p>
        </div>
        <div className="flex gap-2">
          <Button
            variant="secondary"
            disabled={!selectedHostId}
            onClick={() => onNavigate("/diagnostic")}
          >
            <Sparkles className="h-4 w-4" />
            {t("hosts.diagnose")}
          </Button>
          <Button variant="outline" onClick={hosts.reload}>
            <RefreshCw className="h-4 w-4" />
            {t("hosts.refresh")}
          </Button>
        </div>
      </div>
      {hosts.error && (
        <Card role="alert" className="border-destructive/30 bg-destructive/5">
          <CardContent className="flex flex-wrap items-center justify-between gap-3 pt-5 text-sm">
            <p className="text-destructive">
              {t("hosts.listLoadFailed", { message: errorMessage(hosts.error, t) })}
            </p>
            <Button type="button" size="sm" variant="outline" onClick={hosts.reload}>
              <RefreshCw className="h-4 w-4" />
              {t("common.retry")}
            </Button>
          </CardContent>
        </Card>
      )}
      <div className="grid gap-6 xl:grid-cols-[.8fr_1.2fr]">
        <Card>
          <CardHeader>
            <CardTitle>{t("hosts.listTitle")}</CardTitle>
            <CardDescription>
              {hosts.loading
                ? t("core.loading")
                : hosts.error
                  ? t("common.unavailable")
                  : t("hosts.connectedCount", {
                    count: hosts.data?.hosts.length || 0,
                  })}
            </CardDescription>
          </CardHeader>
          <CardContent className="border-b pb-5">
            <form
              className="grid gap-2 md:grid-cols-[1fr_1fr_auto_auto]"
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
                <p className="rounded-md border border-amber-500/30 bg-amber-500/10 px-3 py-2 text-xs text-amber-800 dark:text-amber-200 md:col-span-4" role="status">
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
                <div className="space-y-2 md:col-span-4">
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
              <div className="flex gap-2">
                <Button type="submit" disabled={hostActionBusy !== null}>
                  {hostActionBusy === "save" && <Loader2 className="h-4 w-4 animate-spin" />}
                  {editing ? t("core.save") : t("core.create")}
                </Button>
                {editing && (
                  <Button
                    type="button"
                    variant="outline"
                    onClick={() => {
                      setEditing(null);
                       setDraft({ name: "", address: "", connectionMode: "agent", credentialId: "" });
                    }}
                  >
                    {t("common.cancel")}
                  </Button>
                )}
              </div>
            </form>
          </CardContent>
          <CardContent className="space-y-2">
            {hosts.loading && (
              <Loader2 className="mx-auto h-5 w-5 animate-spin text-muted-foreground" />
            )}
            {hosts.data?.hosts.map((host) => (
              <div
                key={host.id}
                className={
                  "grid w-full gap-2 rounded-lg border p-3 text-left transition-colors " +
                  (host.id === selectedHostId
                    ? "border-primary bg-accent/70"
                    : "hover:bg-muted/60")
                }
              >
                <button
                  type="button"
                  onClick={() => setSelectedHostId(host.id)}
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
                  </div>
                  <Badge variant="secondary" title="管理启用状态，不代表在线或会话就绪">
                    {host.enabled ? t("hosts.enabled") : t("hosts.disabled")}
                  </Badge>
                </button>
                <div className="flex w-full flex-wrap justify-end gap-1">
                  <Button
                    size="sm"
                    variant="outline"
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
                    disabled={testing !== null}
                    onClick={() => void testHost(host.id)}
                  >
                    <PlugZap className="h-4 w-4" />
                    {testing === host.id ? t("core.loading") : t("hosts.test")}
                  </Button>
                  <Button
                    size="sm"
                    variant="ghost"
                    disabled={!isAdmin || hostActionBusy !== null}
                    disabledReason={!isAdmin ? "仅管理员可以修改主机配置" : undefined}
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
                    disabledReason={!isAdmin ? "仅管理员可以删除主机" : undefined}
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
              {capabilities.data && (
                <Badge variant={statusVariant(capabilities.data.agent.status)}>
                  {statusLabel(capabilities.data.agent.status, t)}
                </Badge>
              )}
            </div>
          </CardHeader>
          <CardContent>
            {!selectedHostId ? (
              <EmptyState label={t("common.chooseHost")} />
            ) : capabilities.loading ? (
              <div className="flex justify-center py-12">
                <Loader2 className="h-5 w-5 animate-spin text-muted-foreground" />
              </div>
            ) : capabilities.error ? (
              <p className="py-10 text-sm text-muted-foreground">
                {t("hosts.capabilitiesUnavailable", {
                  message: errorMessage(capabilities.error, t),
                })}
              </p>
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
                </TabsList>
                <TabsContent value="system">
                  <SystemOverview
                    capabilities={capabilities.data}
                    system={system}
                  />
                </TabsContent>
                <TabsContent value="services">
                  <ServiceTable capabilities={capabilities.data} />
                </TabsContent>
                <TabsContent value="software">
                  <SoftwareTable capabilities={capabilities.data} />
                </TabsContent>
              </Tabs>
            )}
          </CardContent>
        </Card>
      </div>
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
    </div>
  );
}

function SystemOverview({
  capabilities,
  system,
}: {
  capabilities?: V8HostCapabilities;
  system?: V8HostCapabilities["system"];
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
        <Detail
          label={t("common.agent")}
          value={capabilities?.agent.version || "—"}
        />
        <Detail
          label={t("hosts.lastHeartbeat")}
          value={capabilities?.agent.lastHeartbeat || "—"}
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

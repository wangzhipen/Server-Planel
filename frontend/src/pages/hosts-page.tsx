import { useEffect, useState, type FormEvent } from "react";
import {
  Activity,
  Cpu,
  HardDrive,
  KeyRound,
  Loader2,
  MemoryStick,
  Pencil,
  Plus,
  PlugZap,
  RefreshCw,
  Server,
  Sparkles,
} from "lucide-react";
import { v8Api, type V8HostCapabilities } from "@/api/v8";
import { useAsync } from "@/hooks/use-async";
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
  const [credentialDialogOpen, setCredentialDialogOpen] = useState(false);
  const [credentialSaving, setCredentialSaving] = useState(false);
  const [credentialDraft, setCredentialDraft] = useState({
    username: "",
    password: "",
    privateKey: "",
  });
  function resetCredentialDialog() {
    setCredentialDialogOpen(false);
    setCredentialDraft({ username: "", password: "", privateKey: "" });
  }
  const hosts = useAsync(
    (signal) =>
      v8Api
        .listHosts({ signal })
        .then((response) =>
          requireSuccess(response, t("core.operationFailed")),
        ),
    [],
    { passSignal: true, dedupKey: "hosts-list" },
  );
  const credentials = useAsync(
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
  const capabilities = useAsync(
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
        ? "host-capabilities-" + selectedHostId
        : undefined,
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
    if (!draft.address.trim()) return;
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
      setSelectedHostId(response.host.id);
      setDraft({ name: "", address: "", connectionMode: "agent", credentialId: "" });
      toast(t("core.hostAdded"));
      hosts.reload();
    } catch (error) {
      toast(t("core.operationFailed"), errorMessage(error, t));
    }
  }

  async function deleteHost(hostId: string) {
    try {
      requireSuccess(
        await v8Api.deleteHost(hostId),
        t("core.operationFailed"),
      );
      toast(t("core.hostDeleted"));
      if (selectedHostId === hostId) setSelectedHostId("");
      hosts.reload();
    } catch (error) {
      toast(t("core.operationFailed"), errorMessage(error, t));
    }
  }

  async function createCredential(event: FormEvent) {
    event.preventDefault();
    const username = credentialDraft.username.trim();
    const password = credentialDraft.password;
    const privateKey = credentialDraft.privateKey;
    if (!username || (!password && !privateKey)) {
      toast(t("hosts.credentialRequired"));
      return;
    }
    setCredentialSaving(true);
    try {
      const response = requireSuccess(
        await v8Api.createCredential({
          username,
          ...(password ? { password } : {}),
          ...(privateKey ? { privateKey } : {}),
        }),
        t("core.operationFailed"),
      );
      setDraft((value) => ({ ...value, credentialId: response.credential.id }));
      resetCredentialDialog();
      credentials.reload();
      toast(t("hosts.credentialSaved"));
    } catch (error) {
      toast(t("core.operationFailed"), errorMessage(error, t));
    } finally {
      setCredentialSaving(false);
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
    if (!editing || !draft.address.trim()) return;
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
    }
  }

  async function testHost(hostId: string) {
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
        result.agent?.status || t("common.unknown"),
      );
      if (hostId === selectedHostId) capabilities.reload();
      hosts.reload();
    } catch (error) {
      toast(t("hosts.testFailed"), errorMessage(error, t));
    } finally {
      setTesting(null);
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
        <Card className="border-amber-200 bg-amber-50 dark:border-amber-900 dark:bg-amber-950/30">
          <CardContent className="pt-5 text-sm text-amber-800 dark:text-amber-200">
            {t("hosts.capabilitiesUnavailable", {
              message: errorMessage(hosts.error, t),
            })}
          </CardContent>
        </Card>
      )}
      <div className="grid gap-6 xl:grid-cols-[.8fr_1.2fr]">
        <Card>
          <CardHeader>
            <CardTitle>{t("hosts.listTitle")}</CardTitle>
            <CardDescription>
              {t("hosts.connectedCount", {
                count: hosts.data?.hosts.length || 0,
              })}
            </CardDescription>
          </CardHeader>
          <CardContent className="border-b pb-5">
            <form
              className="grid gap-2 md:grid-cols-[1fr_1fr_1fr]"
              onSubmit={editing ? saveHost : createHost}
            >
              <input
                value={draft.name}
                onChange={(event) =>
                  setDraft((value) => ({ ...value, name: event.target.value }))
                }
                placeholder={t("core.host")}
                className="h-10 rounded-md border bg-background px-3 text-sm"
              />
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
                onChange={(event) =>
                  setDraft((value) => ({
                    ...value,
                    connectionMode: event.target.value,
                  }))
                }
                className="h-10 rounded-md border bg-background px-3 text-sm"
              >
                <option value="agent">{t("hosts.agentMode")}</option>
                <option value="direct">{t("hosts.directMode")}</option>
              </select>
              {draft.connectionMode === "direct" && (
                <div className="flex gap-2 md:col-span-2">
                  <select
                    required={!editing}
                    value={draft.credentialId}
                    onChange={(event) =>
                      setDraft((value) => ({ ...value, credentialId: event.target.value }))
                    }
                    aria-label={t("hosts.credential")}
                    className="h-10 min-w-0 flex-1 rounded-md border bg-background px-3 text-sm"
                  >
                    <option value="">
                      {editing ? t("hosts.credentialKeep") : t("hosts.credential")}
                    </option>
                    {credentials.data?.credentials.map((credential) => (
                      <option key={credential.id} value={credential.id}>
                        {credential.displayName || credential.id}
                      </option>
                    ))}
                  </select>
                  <Button
                    type="button"
                    variant="outline"
                    onClick={() => {
                      setCredentialDraft({ username: "", password: "", privateKey: "" });
                      setCredentialDialogOpen(true);
                    }}
                  >
                    <Plus className="h-4 w-4" />
                    <KeyRound className="h-4 w-4" />
                    {t("hosts.createCredential")}
                  </Button>
                </div>
              )}
              <div className="flex gap-2 md:justify-end">
                <Button type="submit">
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
                  "flex w-full items-center gap-3 rounded-lg border p-3 text-left transition-colors " +
                  (host.id === selectedHostId
                    ? "border-primary bg-accent/70"
                    : "hover:bg-muted/60")
                }
              >
                <button
                  type="button"
                  onClick={() => setSelectedHostId(host.id)}
                  className="flex min-w-0 flex-1 items-center gap-3 text-left"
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
                  <Badge variant={host.enabled ? "success" : "warning"}>
                    {host.enabled ? t("hosts.enabled") : t("hosts.disabled")}
                  </Badge>
                </button>
                <div className="flex flex-wrap justify-end gap-1">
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
                    disabled={testing === host.id}
                    onClick={() => void testHost(host.id)}
                  >
                    <PlugZap className="h-4 w-4" />
                    {testing === host.id ? t("core.loading") : t("hosts.test")}
                  </Button>
                  <Button
                    size="sm"
                    variant="ghost"
                    onClick={() => beginEdit(host)}
                  >
                    <Pencil className="h-4 w-4" />
                    {t("core.edit")}
                  </Button>
                  <Button
                    size="sm"
                    variant="ghost"
                    onClick={() => setPendingDelete(host.id)}
                  >
                    {t("core.delete")}
                  </Button>
                </div>
              </div>
            ))}
            {!hosts.loading && !hosts.data?.hosts.length && (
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
              onClick={() => {
                if (pendingDelete) void deleteHost(pendingDelete);
                setPendingDelete(null);
              }}
            >
              {t("core.delete")}
            </Button>
          </div>
        </DialogContent>
      </Dialog>
      <Dialog
        open={credentialDialogOpen}
        onOpenChange={(open) => {
          if (!open && !credentialSaving) resetCredentialDialog();
        }}
      >
        <DialogContent>
          <DialogHeader>
            <DialogTitle>{t("hosts.credentialDialogTitle")}</DialogTitle>
            <DialogDescription>
              {t("hosts.credentialDialogDescription")}
            </DialogDescription>
          </DialogHeader>
          <form className="space-y-4" onSubmit={createCredential}>
            <label className="block space-y-1 text-sm">
              <span>{t("hosts.credentialUsername")}</span>
              <input
                required
                autoComplete="username"
                value={credentialDraft.username}
                onChange={(event) =>
                  setCredentialDraft((value) => ({
                    ...value,
                    username: event.target.value,
                  }))
                }
                className="h-10 w-full rounded-md border bg-background px-3"
              />
            </label>
            <label className="block space-y-1 text-sm">
              <span>{t("hosts.credentialPassword")}</span>
              <input
                type="password"
                autoComplete="new-password"
                value={credentialDraft.password}
                onChange={(event) =>
                  setCredentialDraft((value) => ({
                    ...value,
                    password: event.target.value,
                  }))
                }
                className="h-10 w-full rounded-md border bg-background px-3"
              />
            </label>
            <label className="block space-y-1 text-sm">
              <span>{t("hosts.credentialPrivateKey")}</span>
              <textarea
                value={credentialDraft.privateKey}
                onChange={(event) =>
                  setCredentialDraft((value) => ({
                    ...value,
                    privateKey: event.target.value,
                  }))
                }
                className="min-h-28 w-full rounded-md border bg-background px-3 py-2 font-mono text-xs"
              />
            </label>
            <div className="flex justify-end gap-2">
              <Button
                type="button"
                variant="outline"
                disabled={credentialSaving}
                onClick={resetCredentialDialog}
              >
                {t("common.cancel")}
              </Button>
              <Button type="submit" disabled={credentialSaving}>
                {credentialSaving ? t("core.loading") : t("hosts.credentialSave")}
              </Button>
            </div>
          </form>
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

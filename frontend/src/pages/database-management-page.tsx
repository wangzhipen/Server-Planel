import { useEffect, useState } from "react";
import {
  Database,
  Loader2,
  RefreshCw,
  ShieldCheck,
  Trash2,
} from "lucide-react";
import { v8Api } from "@/api/v8";
import { hasCapability } from "@/api/capabilities";
import { hostAvailabilityMessage, readHostStatus, resolveHostAvailability } from "@/lib/host-availability";
import { useV8Query } from "@/hooks/use-v8-query";
import { useAppStore } from "@/stores/app-store";
import { useI18n } from "@/i18n";
import { errorMessage } from "@/errors";
import { useToast } from "@/components/ui/toast";
import { HostAvailabilityNotice } from "@/components/host-availability-notice";
import { Badge } from "@/components/ui/badge";
import { Button } from "@/components/ui/button";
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
import { validateNumberInput } from "@/lib/formatters";

type Row = Record<string, any>;
type Pending = {
  kind:
    | "database"
    | "user"
    | "createDatabase"
    | "createUser"
    | "password"
    | "grant"
    | "revoke";
  name: string;
};
function rows(value: unknown, key: string): Row[] {
  const data =
    value && typeof value === "object"
      ? (value as Record<string, unknown>)
      : {};
  return Array.isArray(data[key]) ? (data[key] as Row[]) : [];
}
function display(value: unknown) {
  return value === undefined || value === null || value === ""
    ? "—"
    : typeof value === "object"
      ? JSON.stringify(value)
      : String(value);
}
const sensitiveKeys =
  /^(password|passwd|secret|token|credential|api[_-]?key|private[_-]?key|authorization)$/i;
function redact(value: unknown): unknown {
  if (Array.isArray(value)) return value.map(redact);
  if (!value || typeof value !== "object") return value;
  return Object.fromEntries(
    Object.entries(value as Record<string, unknown>).map(([key, item]) => [
      key,
      sensitiveKeys.test(key) ? "[redacted]" : redact(item),
    ]),
  );
}
function json(value: unknown) {
  return JSON.stringify(
    redact(value && typeof value === "object" ? value : { value }),
    null,
    2,
  );
}
function requireSuccess<T extends { success: boolean }>(
  response: T,
  message: string,
) {
  if (response.success !== true) throw new Error(message);
  return response;
}

function databaseErrorMessage(error: unknown, t: ReturnType<typeof useI18n>["t"]) {
  const raw = error instanceof Error ? error.message : String(error || "");
  if (/database engine is not installed|selected database client is unavailable/i.test(raw))
    return t("core.databaseEngineUnavailable");
  return errorMessage(error, t);
}

function databaseStatusAvailable(value: unknown) {
  const root = value && typeof value === "object" ? (value as Record<string, unknown>) : {};
  const result = root.result && typeof root.result === "object" ? (root.result as Record<string, unknown>) : root;
  const output = String(result.output || "");
  // The host operation is a read-only probe. “unknown” is a real no-data
  // result, not a successful database connection.
  return Boolean(output.trim()) && !/\b(?:mysql|mariadb|postgresql)\s+unknown\b/i.test(output);
}

export function DatabaseManagementPage({
  hostId: preferredHostId,
  hostReady: requestedReady,
  hostReadyMessage: requestedMessage,
}: { hostId?: string; hostReady?: boolean; hostReadyMessage?: string } = {}) {
  const { t } = useI18n();
  const { toast } = useToast();
  const { selectedHostId, setSelectedHostId } = useAppStore();
  const hosts = useV8Query(
    (signal) =>
      v8Api
        .listHosts({ signal })
        .then((response) =>
          requireSuccess(response, t("core.operationFailed")),
        ),
    [],
    { passSignal: true, dedupKey: "database-hosts" },
  );
  const hostId = preferredHostId || selectedHostId;
  const host = hosts.data?.hosts.find((item) => item.id === hostId);
  const capabilities = useV8Query(
    (signal) =>
      hostId
        ? v8Api
            .getHostCapabilities(hostId, { signal })
            .then((response) =>
              requireSuccess(response, t("core.operationFailed")),
            )
        : Promise.resolve(undefined),
    [hostId, t],
    {
      enabled: Boolean(hostId && hosts.data && host),
      passSignal: true,
      dedupKey: hostId ? "database-capabilities-" + hostId : undefined,
      cacheTtlMs: 5000,
    },
  );
  const mode = String(host?.connectionMode || "agent").toLowerCase();
  const readyByCapability = Boolean(
    hostId &&
    capabilities.data &&
    !capabilities.error &&
    (mode === "direct" || capabilities.data.agent.status === "online") &&
    (mode === "direct" ||
      hasCapability(capabilities.data.agent.capabilities, "database")),
  );
  const ready = requestedReady ?? readyByCapability;
  const availabilityState = resolveHostAvailability({
    hostsLoaded: Boolean(hosts.data),
    hostsCount: hosts.data?.hosts.length || 0,
    selectedHostId: hostId,
    selectedHostExists: Boolean(host),
    connectionMode: mode,
    hostStatus: readHostStatus(host),
    agentStatus: capabilities.data?.agent.status,
    capabilityReady: readyByCapability,
    capabilityKnown: Boolean(capabilities.data && !capabilities.error),
  });
  const message =
    requestedMessage ||
    (capabilities.loading
      ? t("core.loading")
      : capabilities.error
        ? hostAvailabilityMessage(availabilityState, t, { isAdmin: true, capability: "database", connectionMode: mode }) || databaseErrorMessage(capabilities.error, t)
        : hostAvailabilityMessage(availabilityState, t, { isAdmin: true, capability: "database", connectionMode: mode }));
  const [engine, setEngine] = useState("mysql");
  const [port, setPort] = useState("3306");
  const [credentialId, setCredentialId] = useState("");
  const [database, setDatabase] = useState("");
  const [dbUser, setDbUser] = useState("");
  const [password, setPassword] = useState("");
  const [permission, setPermission] = useState("SELECT");
  const [permissionUser, setPermissionUser] = useState("");
  const [pending, setPending] = useState<Pending | null>(null);
  const [acting, setActing] = useState(false);
  useEffect(() => {
    if (!preferredHostId && !selectedHostId && hosts.data?.hosts[0])
      setSelectedHostId(hosts.data.hosts[0].id, { syncUrl: false });
  }, [hosts.data, preferredHostId, selectedHostId, setSelectedHostId]);
  const portInput = validateNumberInput(port, {
    min: 1,
    max: 65535,
    nullable: true,
  });
  const query = { engine, credentialId, port: portInput.value ?? 3306 };
  const status = useV8Query(
    (signal) =>
      hostId && ready
        ? v8Api
            .runHostOperation(hostId, "database", { area: "database", action: "status" }, { signal })
            .then((response) =>
              requireSuccess(response, t("core.operationFailed")),
            )
        : Promise.resolve(undefined),
    [hostId, ready, t],
    {
      enabled: Boolean(hostId && ready),
      passSignal: true,
      dedupKey: hostId ? "database-status-" + hostId : undefined,
    },
  );
  const credentials = useV8Query(
    (signal) =>
      v8Api
        .listCredentials({ signal })
        .then((response) =>
          requireSuccess(response, t("core.operationFailed")),
        ),
    [t],
    { passSignal: true, dedupKey: "database-credentials" },
  );
  const [runtimeAction, setRuntimeAction] = useState<
    "redis_status" | "postgres_status" | null
  >(null);
  const runtime = useV8Query(
    (signal) =>
      hostId && ready && runtimeAction
        ? v8Api
            .runHostOperation(
              hostId,
              "database",
              { area: "database", action: runtimeAction },
              { signal },
            )
            .then((response) =>
              requireSuccess(response, t("core.operationFailed")),
            )
        : Promise.resolve(undefined),
    [hostId, ready, runtimeAction, t],
    {
      enabled: Boolean(hostId && ready && runtimeAction),
      passSignal: true,
      dedupKey:
        hostId && runtimeAction
          ? `database-runtime:${hostId}:${runtimeAction}`
          : undefined,
    },
  );
  const databases = useV8Query(
    (signal) =>
      hostId && ready && credentialId && portInput.valid
        ? v8Api
            .listDatabaseDatabases(hostId, { query: `?engine=${encodeURIComponent(engine)}&credentialId=${encodeURIComponent(credentialId)}&port=${query.port}`, signal })
            .then((response) =>
              requireSuccess(response, t("core.operationFailed")),
            )
        : Promise.resolve(undefined),
    [hostId, ready, engine, credentialId, port, t],
    {
      enabled: Boolean(hostId && ready && credentialId && portInput.valid),
      passSignal: true,
      dedupKey: hostId ? "databases-" + hostId : undefined,
    },
  );
  const users = useV8Query(
    (signal) =>
      hostId && ready && credentialId && portInput.valid
        ? v8Api
            .listDatabaseUsers(hostId, { query: `?engine=${encodeURIComponent(engine)}&credentialId=${encodeURIComponent(credentialId)}&port=${query.port}`, signal })
            .then((response) =>
              requireSuccess(response, t("core.operationFailed")),
            )
        : Promise.resolve(undefined),
    [hostId, ready, engine, credentialId, port, t],
    {
      enabled: Boolean(hostId && ready && credentialId && portInput.valid),
      passSignal: true,
      dedupKey: hostId ? "database-users-" + hostId : undefined,
    },
  );
  const permissions = useV8Query(
    (signal) =>
      hostId && ready && credentialId && permissionUser && portInput.valid
        ? v8Api
            .listDatabasePermissions(hostId, permissionUser, { query: `?engine=${encodeURIComponent(engine)}&credentialId=${encodeURIComponent(credentialId)}&port=${query.port}`, signal })
            .then((response) =>
              requireSuccess(response, t("core.operationFailed")),
            )
        : Promise.resolve(undefined),
    [hostId, ready, engine, credentialId, port, permissionUser, t],
    {
      enabled: Boolean(
        hostId && ready && credentialId && permissionUser && portInput.valid,
      ),
      passSignal: true,
      dedupKey:
        hostId && permissionUser
          ? "database-permissions-" + hostId + "-" + permissionUser
          : undefined,
    },
  );
  async function confirmPending() {
    if (!pending || !hostId || !ready || !portInput.valid) return;
    setActing(true);
    try {
      const base = {
        engine,
        port: query.port,
        credentialId,
        database,
        confirm: true,
      };
      if (pending.kind === "database")
        requireSuccess(
          await v8Api.deleteDatabase(hostId, pending.name, { confirm: true }, { query: `?engine=${encodeURIComponent(engine)}&credentialId=${encodeURIComponent(credentialId)}&port=${query.port}` }),
          t("core.operationFailed"),
        );
      else if (pending.kind === "user")
        requireSuccess(
          await v8Api.deleteDatabaseUser(hostId, pending.name, { confirm: true }, { query: `?engine=${encodeURIComponent(engine)}&credentialId=${encodeURIComponent(credentialId)}&port=${query.port}` }),
          t("core.operationFailed"),
        );
      else if (pending.kind === "createDatabase")
        requireSuccess(
          await v8Api.createDatabase(hostId, {
            ...base,
            database: pending.name,
          }),
          t("core.operationFailed"),
        );
      else if (pending.kind === "createUser") {
        requireSuccess(
          await v8Api.createDatabaseUser(hostId, {
            ...base,
            user: pending.name,
            password,
          }),
          t("core.operationFailed"),
        );
        setPassword("");
      } else if (pending.kind === "password") {
        requireSuccess(
          await v8Api.updateDatabaseUserPassword(hostId, pending.name, {
            password,
            confirm: true,
            engine,
            port: query.port,
            credentialId,
          }),
          t("core.operationFailed"),
        );
        setPassword("");
      } else {
        requireSuccess(
          await v8Api.updateDatabaseUserPermissions(hostId, pending.name, {
            ...base,
            user: pending.name,
            permission,
            action: pending.kind,
          }),
          t("core.operationFailed"),
        );
        permissions.reload();
      }
      toast(t("core.operationSubmitted"));
      databases.reload();
      users.reload();
    } catch (error) {
      toast(t("core.operationFailed"), errorMessage(error, t));
    } finally {
      setActing(false);
      setPending(null);
    }
  }
  return (
    <div className="space-y-6">
      <div className="flex flex-col justify-between gap-4 md:flex-row md:items-end">
        <div>
          <p className="text-2xl font-semibold tracking-tight">
            {t("nav.database.label")}
          </p>
          <p className="mt-1 text-sm text-muted-foreground">
            {t("core.databaseDescription")}
          </p>
        </div>
        <div className="flex flex-wrap gap-2">
          {!preferredHostId && (
            <select
              aria-label={t("common.selectHost")}
              value={hostId}
              onChange={(event) => setSelectedHostId(event.target.value)}
              className="h-10 rounded-md border bg-background px-3 text-sm"
            >
              <option value="">{t("common.selectHost")}</option>
              {hosts.data?.hosts.map((item) => (
                <option key={item.id} value={item.id}>
                  {item.name || item.address}
                </option>
              ))}
            </select>
          )}
          <Button
            variant="outline"
            onClick={() => {
              status.reload();
              databases.reload();
              users.reload();
              permissions.reload();
            }}
          >
            <RefreshCw className="h-4 w-4" />
            {t("common.refresh")}
          </Button>
        </div>
      </div>
      {!ready && (
        <HostAvailabilityNotice state={availabilityState} message={message} />
      )}
      <Card>
        <CardHeader>
          <CardTitle className="flex items-center gap-2">
            <Database className="h-4 w-4 text-primary" />
            {t("core.connectionSettings")}
          </CardTitle>
          <CardDescription>
            {t("core.databaseCredentialDescription")}
          </CardDescription>
        </CardHeader>
        <CardContent className="grid gap-3 md:grid-cols-4">
          <select
            value={engine}
            onChange={(event) => setEngine(event.target.value)}
            className="h-10 rounded-md border bg-background px-3 text-sm"
          >
            <option value="mysql">MySQL / MariaDB</option>
          </select>
          <input
            value={port}
            onChange={(event) => setPort(event.target.value)}
            inputMode="numeric"
            placeholder={t("core.portPlaceholder")}
            className="h-10 rounded-md border bg-background px-3 text-sm"
          />
          <label className="space-y-1 text-sm">
            <span className="text-muted-foreground">
              {t("core.credentialSelector")}
            </span>
            <select
              value={credentialId}
              onChange={(event) => setCredentialId(event.target.value)}
              className="h-10 w-full rounded-md border bg-background px-3 text-sm"
            >
              <option value="">
                {credentials.loading
                  ? t("core.loadingCredentials")
                  : t("core.selectCredential")}
              </option>
              {credentials.data?.credentials
                .filter((item) => item.configured)
                .map((item) => (
                  <option key={item.id} value={item.id}>
                    {item.displayName || item.id} · {item.id}
                  </option>
                ))}
            </select>
            {credentials.error && (
              <span className="text-xs text-red-600">
                {errorMessage(credentials.error, t)}
              </span>
            )}
          </label>
          <div className="flex items-center gap-2">
            <Badge variant={status.data && databaseStatusAvailable(status.data) ? "success" : "secondary"}>
              {status.loading
                ? t("common.loading")
                : status.data && databaseStatusAvailable(status.data)
                  ? t("core.statusRead")
                  : status.data
                    ? t("core.databaseStatusUnavailable")
                  : t("core.awaitingCredential")}
            </Badge>
            <ShieldCheck className="h-4 w-4 text-primary" />
          </div>
        </CardContent>
      </Card>
      <Card>
        <CardHeader>
          <CardTitle>Redis / PostgreSQL</CardTitle>
          <CardDescription>
            {t("core.runtimeDatabaseDescription")}
          </CardDescription>
        </CardHeader>
        <CardContent className="space-y-3">
          <div className="flex flex-wrap gap-2">
            <Button
              variant="outline"
              onClick={() => setRuntimeAction("redis_status")}
              disabled={!ready || runtime.loading}
            >
              {t("core.redisStatus")}
            </Button>
            <Button
              variant="outline"
              onClick={() => setRuntimeAction("postgres_status")}
              disabled={!ready || runtime.loading}
            >
              {t("core.postgresStatus")}
            </Button>
          </div>
          {runtime.loading ? (
            <Loader2 className="mx-auto my-6 h-5 w-5 animate-spin" />
          ) : runtime.error ? (
            <p className="text-sm text-red-600" role="alert">
                {databaseErrorMessage(runtime.error, t)}
            </p>
          ) : runtime.data ? (
            <pre className="max-h-72 overflow-auto whitespace-pre-wrap rounded-lg bg-muted/40 p-3 text-xs">
              {json(runtime.data.result || runtime.data)}
            </pre>
          ) : (
            <p className="text-sm text-muted-foreground">
              {t("core.selectServiceForStatus")}
            </p>
          )}
        </CardContent>
      </Card>
      <div className="grid gap-4 lg:grid-cols-2">
        <Card>
          <CardHeader>
            <CardTitle>{t("core.databaseDetails")}</CardTitle>
            <CardDescription>
              {t("core.databaseDetailsDescription")}
            </CardDescription>
          </CardHeader>
          <CardContent className="space-y-3">
            <div className="flex gap-2">
              <input
                value={database}
                onChange={(event) => setDatabase(event.target.value)}
                placeholder={t("core.databasePlaceholder")}
                className="h-10 flex-1 rounded-md border bg-background px-3 text-sm"
              />
              <Button
                onClick={() =>
                  setPending({ kind: "createDatabase", name: database })
                }
                disabled={!ready || !credentialId || !database || acting}
              >
                {t("core.create")}
              </Button>
            </div>
            {databases.loading ? (
              <Loader2 className="mx-auto my-8 h-5 w-5 animate-spin" />
            ) : databases.error ? (
              <p className="text-sm text-red-600">
                {databaseErrorMessage(databases.error, t)}
              </p>
            ) : (
              <pre className="max-h-56 overflow-auto whitespace-pre-wrap rounded-lg bg-muted/40 p-3 text-xs">
                {databases.data
                  ? json(databases.data.response || databases.data)
                  : credentialId
                    ? t("core.noDatabaseData")
                    : t("core.enterCredentialToLoad")}
              </pre>
            )}
            {rows(databases.data?.response, "databases").map((item, index) => (
              <div
                key={display(item.name) + index}
                className="flex items-center justify-between rounded border p-2 text-sm"
              >
                <span>{display(item.name)}</span>
                <Button
                  size="sm"
                  variant="destructive"
                  onClick={() =>
                    setPending({ kind: "database", name: display(item.name) })
                  }
                >
                  {t("core.deleteDatabase")}
                </Button>
              </div>
            ))}
          </CardContent>
        </Card>
        <Card>
          <CardHeader>
            <CardTitle>{t("core.databaseUsers")}</CardTitle>
            <CardDescription>
              {t("core.databaseUsersDescription")}
            </CardDescription>
          </CardHeader>
          <CardContent className="space-y-3">
            <div className="grid gap-2 md:grid-cols-3">
              <input
                value={dbUser}
                onChange={(event) => setDbUser(event.target.value)}
                placeholder={t("core.usernamePlaceholder")}
                className="h-10 rounded-md border bg-background px-3 text-sm"
              />
              <input
                type="password"
                autoComplete="new-password"
                value={password}
                onChange={(event) => setPassword(event.target.value)}
                placeholder={t("core.newPasswordPlaceholder")}
                className="h-10 rounded-md border bg-background px-3 text-sm"
              />
              <Button
                onClick={() => setPending({ kind: "createUser", name: dbUser })}
                disabled={
                  !ready || !credentialId || !dbUser || !password || acting
                }
              >
                {t("core.createUser")}
              </Button>
            </div>
            {users.loading ? (
              <Loader2 className="mx-auto my-8 h-5 w-5 animate-spin" />
            ) : users.error ? (
              <p className="text-sm text-red-600">
                {databaseErrorMessage(users.error, t)}
              </p>
            ) : (
              <pre className="max-h-56 overflow-auto whitespace-pre-wrap rounded-lg bg-muted/40 p-3 text-xs">
                {users.data
                  ? json(users.data.response || users.data)
                  : credentialId
                    ? t("core.noUserData")
                    : t("core.enterCredentialToLoad")}
              </pre>
            )}
            {rows(users.data?.response, "users").map((item, index) => {
              const userName = display(item.name || item.user);
              return (
                <div
                  key={userName + index}
                  className="space-y-2 rounded border p-2 text-sm"
                >
                  <div className="flex items-center justify-between">
                    <span>{userName}</span>
                    <div className="flex flex-wrap gap-2">
                      <Button
                        size="sm"
                        variant="outline"
                        onClick={() => {
                          setPermissionUser(userName);
                          permissions.reload();
                        }}
                      >
                        {t("core.permission")}
                      </Button>
                      <Button
                        size="sm"
                        variant="outline"
                        onClick={() =>
                          setPending({ kind: "password", name: userName })
                        }
                      >
                        {t("core.changePassword")}
                      </Button>
                      <Button
                        size="sm"
                        variant="destructive"
                        onClick={() =>
                          setPending({ kind: "user", name: userName })
                        }
                      >
                        <Trash2 className="h-4 w-4" />
                        {t("core.deleteDatabase")}
                      </Button>
                    </div>
                  </div>
                  {permissionUser === userName && (
                    <div className="rounded bg-muted/30 p-2">
                      <div className="flex flex-wrap gap-2">
                        <select
                          value={permission}
                          onChange={(event) =>
                            setPermission(event.target.value)
                          }
                          className="h-9 rounded border bg-background px-2 text-sm"
                        >
                          <option>SELECT</option>
                          <option>INSERT</option>
                          <option>UPDATE</option>
                          <option>DELETE</option>
                          <option>ALL PRIVILEGES</option>
                        </select>
                        <input
                          value={database}
                          onChange={(event) => setDatabase(event.target.value)}
                          placeholder={t("core.targetDatabase")}
                          className="h-9 rounded border bg-background px-2 text-sm"
                        />
                        <Button
                          size="sm"
                          onClick={() =>
                            setPending({ kind: "grant", name: userName })
                          }
                          disabled={!database}
                        >
                          {t("core.grant")}
                        </Button>
                        <Button
                          size="sm"
                          variant="outline"
                          onClick={() =>
                            setPending({ kind: "revoke", name: userName })
                          }
                          disabled={!database}
                        >
                          {t("core.revoke")}
                        </Button>
                      </div>
                      <pre className="mt-2 max-h-32 overflow-auto whitespace-pre-wrap text-xs">
                        {permissions.data
                          ? json(permissions.data.response || permissions.data)
                          : t("core.clickPermissionToLoad")}
                      </pre>
                    </div>
                  )}
                </div>
              );
            })}
          </CardContent>
        </Card>
      </div>
      <Dialog
        open={Boolean(pending)}
        onOpenChange={(open) => !open && setPending(null)}
      >
        <DialogContent>
          <DialogHeader>
            <DialogTitle>{t("core.confirmAction")}</DialogTitle>
            <DialogDescription>
              {t("core.databaseActionConfirm")}
            </DialogDescription>
          </DialogHeader>
          <div className="flex justify-end gap-2">
            <Button variant="outline" onClick={() => setPending(null)}>
              {t("common.cancel")}
            </Button>
            <Button
              variant={
                pending?.kind === "grant" ||
                pending?.kind === "password" ||
                pending?.kind === "createDatabase" ||
                pending?.kind === "createUser"
                  ? "default"
                  : "destructive"
              }
              disabled={acting}
              onClick={() => void confirmPending()}
            >
              {t("common.confirm")}
            </Button>
          </div>
        </DialogContent>
      </Dialog>
    </div>
  );
}

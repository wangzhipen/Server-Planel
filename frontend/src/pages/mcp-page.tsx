import { useEffect, useMemo, useRef, useState } from "react";
import { useV8Query } from "@/hooks/use-v8-query";
import {
  v8Api,
  type V8MCPConnectorList,
  type V8MCPContract,
  type V8MCPToolList,
} from "@/api/v8";
import { useAppStore, useHostContextReset } from "@/stores/app-store";
import { localize, useI18n } from "@/i18n";
import { errorMessage } from "@/errors";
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
  Table,
  TableBody,
  TableCell,
  TableHead,
  TableHeader,
  TableRow,
} from "@/components/ui/table";
import { Loader2, RefreshCw, ShieldCheck, Workflow } from "lucide-react";
import { useToast } from "@/components/ui/toast";
import { MCPAccessTokens, MCPExternalServers } from "@/components/mcp-access";

function value(record: Record<string, unknown>, keys: string[]) {
  for (const key of keys)
    if (record[key] !== undefined && record[key] !== null)
      return String(record[key]);
  return "";
}

function requireSuccess<T extends { success?: boolean }>(
  response: T,
  message: string,
) {
  if (response.success !== true) throw new Error(message);
  return response;
}

function friendlyName(name: string, t: ReturnType<typeof useI18n>["t"]) {
  const names: Record<string, string> = {
    "linux.host.info": t("mcp.systemInfo"),
    "linux.process.list": t("mcp.processList"),
    "linux.disk.usage": t("mcp.diskUsage"),
    "linux.service.list": t("mcp.serviceList"),
    "docker.container.status": t("mcp.dockerStatus"),
  };
  return names[name] || name || t("mcp.genericTool");
}

function inputSchema(tool: Record<string, unknown>) {
  const schema = tool.inputSchema;
  return schema && typeof schema === "object"
    ? (schema as Record<string, unknown>)
    : {};
}

function schemaFields(tool: Record<string, unknown>) {
  const schema = inputSchema(tool);
  const properties = schema.properties;
  if (!properties || typeof properties !== "object")
    return [] as Array<{
      name: string;
      schema: Record<string, unknown>;
      required: boolean;
    }>;
  const required = new Set(
    Array.isArray(schema.required) ? schema.required.map(String) : [],
  );
  return Object.entries(properties as Record<string, unknown>)
    .filter(([, item]) => item && typeof item === "object")
    .map(([name, item]) => ({
      name,
      schema: item as Record<string, unknown>,
      required: required.has(name),
    }));
}

export function MCPPage() {
  const { t } = useI18n();
  const { toast } = useToast();
  const { selectedHostId, setSelectedHostId } = useAppStore();
  const session = useV8Query("current-session", (signal) => v8Api.getCurrentSession({ signal }), [], { passSignal: true });
  const isAdmin = session.data?.user?.role === "admin";
  const hosts = useV8Query(
    (signal) =>
      v8Api
        .listHosts({ signal })
        .then((response) => requireSuccess(response, t("mcp.invokeFailed"))),
    [],
    { passSignal: true, dedupKey: "hosts-list" },
  );
  const tools = useV8Query<V8MCPToolList>(
    (signal) =>
      v8Api
        .listMCPTools({ signal })
        .then((response) => requireSuccess(response, t("mcp.invokeFailed"))),
    [],
    { passSignal: true, dedupKey: "mcp-tools" },
  );
  const connectors = useV8Query<V8MCPConnectorList>(
    (signal) =>
      v8Api
        .listMCPConnectors({ signal })
        .then((response) => requireSuccess(response, t("mcp.invokeFailed"))),
    [],
    { passSignal: true, dedupKey: "mcp-connectors" },
  );
  const contract = useV8Query<V8MCPContract>(
    (signal) =>
      v8Api
        .getMCPContract({ signal })
        .then((response) => requireSuccess(response, t("mcp.invokeFailed"))),
    [],
    { passSignal: true, dedupKey: "mcp-contract" },
  );
  const error = tools.error || connectors.error || contract.error;
  const [selectedTool, setSelectedTool] = useState("");
  const [argumentsText, setArgumentsText] = useState("{}");
  const [schemaValues, setSchemaValues] = useState<Record<string, string>>({});
  const [invoking, setInvoking] = useState(false);
  const [result, setResult] = useState("");
  const [history, setHistory] = useState<
    Array<{
      id: number;
      hostId: string;
      tool: string;
      result: string;
      at: string;
    }>
  >([]);
  const invokeController = useRef<AbortController>();
  const invokeVersion = useRef(0);
  const selectedToolRecord = useMemo(
    () =>
      tools.data?.tools.find(
        (item) =>
          value(item as Record<string, unknown>, ["name", "tool", "id"]) ===
          selectedTool,
      ) as Record<string, unknown> | undefined,
    [selectedTool, tools.data],
  );
  const fields = useMemo(
    () => (selectedToolRecord ? schemaFields(selectedToolRecord) : []),
    [selectedToolRecord],
  );
  const toolViews = useMemo(() => {
    const counts = new Map<string, number>();
    const normalized = (tools.data?.tools || []).map((tool, index) => {
      const item = tool as Record<string, unknown>;
      const id = value(item, ["name", "tool", "id"]) || `tool-${index + 1}`;
      const baseName =
        value(item, ["displayName", "label", "title"]) ||
        friendlyName(id, t);
      counts.set(baseName, (counts.get(baseName) || 0) + 1);
      return {
        item,
        id,
        baseName,
        category:
          value(item, ["category", "categoryName"]) || id.split(".")[0] || "—",
        permission:
          value(item, ["permission", "permissions", "scope"]) || "—",
        readOnly:
          typeof item.readOnly === "boolean" ? item.readOnly : undefined,
        target:
          value(item, ["target", "connector", "connectorId"]) || "—",
        description:
          value(item, ["description", "summary"]) ||
          t("mcp.toolDescriptionFallback"),
        available:
          item.available !== false &&
          item.enabled !== false &&
          String(item.status || "available").toLowerCase() !== "unavailable",
      };
    });
    return normalized.map((tool) => ({
      ...tool,
      displayName:
        (counts.get(tool.baseName) || 0) > 1
          ? `${tool.baseName} (${tool.id})`
          : tool.baseName,
    }));
  }, [t, tools.data?.tools]);
  useEffect(() => {
    if (!selectedHostId && hosts.data?.hosts[0])
      setSelectedHostId(hosts.data.hosts[0].id, { syncUrl: false });
  }, [hosts.data, selectedHostId, setSelectedHostId]);
  useEffect(() => {
    if (!selectedTool && tools.data?.tools[0])
      setSelectedTool(
        value(tools.data.tools[0] as Record<string, unknown>, [
          "name",
          "tool",
          "id",
        ]),
      );
  }, [selectedTool, tools.data]);
  useEffect(() => {
    const initial = Object.fromEntries(
      fields.map(({ name, schema }) => [
        name,
        schema.default === undefined ? "" : String(schema.default),
      ]),
    );
    setSchemaValues(initial);
    setArgumentsText(
      JSON.stringify(
        Object.fromEntries(
          Object.entries(initial).filter(([, item]) => item !== ""),
        ),
        null,
        2,
      ),
    );
  }, [fields]);
  useHostContextReset(() => {
    invokeVersion.current += 1;
    invokeController.current?.abort();
    invokeController.current = undefined;
    setInvoking(false);
    setResult("");
    setHistory([]);
  });
  useEffect(
    () => () => {
      invokeVersion.current += 1;
      invokeController.current?.abort();
    },
    [],
  );
  async function invoke() {
    if (!selectedHostId || !selectedTool) return;
    let args: Record<string, unknown>;
    try {
      args = JSON.parse(argumentsText || "{}");
    } catch {
      toast(t("mcp.invokeFailed"), t("errors.invalidRequest"));
      return;
    }
    setInvoking(true);
    const version = ++invokeVersion.current;
    const requestHostId = selectedHostId;
    const requestTool = selectedTool;
    const controller = new AbortController();
    invokeController.current?.abort();
    invokeController.current = controller;
    try {
      const response = await v8Api.invokeMCP(
        { hostId: requestHostId, tool: requestTool, arguments: args },
        { signal: controller.signal },
      );
      if (response.success !== true) throw new Error(t("mcp.invokeFailed"));
      if (
        invokeVersion.current !== version ||
        selectedHostId !== requestHostId
      )
        return;
      const output = JSON.stringify(response.result || {}, null, 2);
      setResult(output);
      setHistory((items) =>
        [
          {
            id: Date.now(),
            hostId: requestHostId,
            tool: requestTool,
            result: output,
            at: new Date().toISOString(),
          },
          ...items,
        ].slice(0, 20),
      );
      toast(t("mcp.invokeSuccess"));
    } catch (invokeError) {
      if (
        controller.signal.aborted ||
        (typeof DOMException !== "undefined" &&
          invokeError instanceof DOMException &&
          invokeError.name === "AbortError")
      )
        return;
      if (invokeVersion.current !== version) return;
      toast(t("mcp.invokeFailed"), errorMessage(invokeError, t));
    } finally {
      if (invokeController.current === controller) {
        invokeController.current = undefined;
        setInvoking(false);
      }
    }
  }

  return (
    <div className="space-y-6">
      <div className="flex flex-col justify-between gap-4 md:flex-row md:items-end">
        <div>
          <p className="text-2xl font-semibold tracking-tight">
            {t("mcp.title")}
          </p>
          <p className="mt-1 text-sm text-muted-foreground">
            {t("mcp.description")}
          </p>
        </div>
        <Button
          variant="outline"
          onClick={() => {
            tools.reload();
            connectors.reload();
            contract.reload();
          }}
        >
          <RefreshCw className="h-4 w-4" />
          {t("mcp.refresh")}
        </Button>
      </div>
      {isAdmin && (
        <div className="grid gap-6 xl:grid-cols-2">
          <MCPAccessTokens />
          <MCPExternalServers />
        </div>
      )}
      {error && (
        <Card className="border-amber-200 bg-amber-50 dark:border-amber-900 dark:bg-amber-950/30">
          <CardContent className="pt-5 text-sm text-amber-800 dark:text-amber-200">
            {t("mcp.unavailable", { message: errorMessage(error, t) })}
          </CardContent>
        </Card>
      )}
      <details className="rounded-xl border p-4">
        <summary className="cursor-pointer text-sm text-muted-foreground">{localize("开发者信息：内置能力清单与接口契约（一般用不到）", "Developer info: built-in capability list and API contract")}</summary>
      <section className="mt-4 grid gap-6 xl:grid-cols-[1.2fr_.8fr]">
        <Card>
          <CardHeader>
            <CardTitle className="flex items-center gap-2">
              <Workflow className="h-4 w-4 text-primary" />
              {t("mcp.toolsTitle")}
            </CardTitle>
            <CardDescription>{t("mcp.toolsDescription")}</CardDescription>
          </CardHeader>
          <CardContent>
            <div className="overflow-x-auto">
              <Table>
              <TableHeader>
                <TableRow>
                  <TableHead>{t("mcp.toolId")}</TableHead>
                  <TableHead>{t("mcp.displayName")}</TableHead>
                  <TableHead>{t("mcp.category")}</TableHead>
                  <TableHead>{t("mcp.readOnly")}</TableHead>
                  <TableHead>{t("mcp.target")}</TableHead>
                  <TableHead>{t("mcp.descriptionLabel")}</TableHead>
                  <TableHead>{t("common.status")}</TableHead>
                </TableRow>
              </TableHeader>
              <TableBody>
                {tools.loading ? (
                  <TableRow>
                    <TableCell colSpan={7}>{t("common.loading")}</TableCell>
                  </TableRow>
                ) : toolViews.length ? (
                  toolViews.map((tool) => {
                    return (
                      <TableRow key={tool.id}>
                        <TableCell className="font-mono text-xs">
                          {tool.id}
                        </TableCell>
                        <TableCell className="font-medium">
                          {tool.displayName}
                        </TableCell>
                        <TableCell>{tool.category}</TableCell>
                        <TableCell>
                          <Badge
                            variant={
                              tool.readOnly === false ? "warning" : tool.readOnly === true ? "success" : "outline"
                            }
                          >
                            {tool.readOnly === false
                              ? t("mcp.write")
                              : tool.readOnly === true
                                ? t("mcp.readOnly")
                                : t("mcp.unknown")}
                          </Badge>
                        </TableCell>
                        <TableCell>{tool.target}</TableCell>
                        <TableCell className="max-w-xs truncate">
                          {tool.description}
                        </TableCell>
                        <TableCell>
                          <Badge variant={tool.available ? "success" : "warning"}>
                            {tool.available
                              ? t("status.available")
                              : t("status.unavailable")}
                          </Badge>
                        </TableCell>
                      </TableRow>
                    );
                  })
                ) : (
                  <TableRow>
                    <TableCell colSpan={7}>{t("mcp.noTools")}</TableCell>
                  </TableRow>
                )}
              </TableBody>
              </Table>
            </div>
          </CardContent>
        </Card>
        <div className="space-y-6">
          <Card>
            <CardHeader>
              <CardTitle>{t("mcp.contractTitle")}</CardTitle>
              <CardDescription>{t("mcp.contractDescription")}</CardDescription>
            </CardHeader>
            <CardContent className="space-y-4">
              <div className="flex items-center gap-3">
                <ShieldCheck className="h-5 w-5 text-emerald-600" />
                <Badge
                  variant={
                    contract.data && !contract.error ? "success" : "warning"
                  }
                >
                  {contract.data && !contract.error
                    ? t("status.available")
                    : t("status.unavailable")}
                </Badge>
              </div>
              <div className="rounded-lg bg-muted/40 p-3">
                <p className="text-xs text-muted-foreground">
                  {t("mcp.contractHash")}
                </p>
                <p className="mt-1 break-all font-mono text-xs">
                  {contract.data?.contractHash ||
                    tools.data?.contractHash ||
                    "—"}
                </p>
              </div>
            </CardContent>
          </Card>
          <Card>
            <CardHeader>
              <CardTitle>{t("mcp.connectorsTitle")}</CardTitle>
              <CardDescription>
                {t("mcp.connectorsDescription")}
              </CardDescription>
            </CardHeader>
            <CardContent>
              {connectors.loading ? (
                <p className="text-sm text-muted-foreground">
                  {t("common.loading")}
                </p>
              ) : connectors.data?.connectors.length ? (
                <div className="space-y-3">
                  {connectors.data.connectors.map((connector, index) => {
                    const item = connector as Record<string, unknown>;
                    const name =
                      value(item, ["name", "id"]) || t("mcp.genericTool");
                    const enabled = Boolean(item.enabled);
                    return (
                      <div
                        key={name + "-" + index}
                        className="flex items-center justify-between rounded-lg border p-3"
                      >
                        <div>
                          <p className="text-sm font-medium">{name}</p>
                          <p className="mt-1 text-xs text-muted-foreground">
                            {value(item, ["version"]) || "—"}
                          </p>
                        </div>
                        <Badge variant={enabled ? "success" : "secondary"}>
                          {enabled ? t("mcp.enabled") : t("mcp.disabled")}
                        </Badge>
                      </div>
                    );
                  })}
                </div>
              ) : (
                <p className="text-sm text-muted-foreground">
                  {t("mcp.noConnectors")}
                </p>
              )}
            </CardContent>
          </Card>
        </div>
      </section>
      </details>
      <Card>
        <CardHeader>
          <CardTitle>{t("mcp.invokeTitle")}</CardTitle>
          <CardDescription>
            {t("mcp.invokeDescription")}
          </CardDescription>
        </CardHeader>
        <CardContent className="space-y-4">
          <div className="grid gap-4 lg:grid-cols-2">
            <label className="space-y-2 text-sm">
              <span>{t("common.selectHost")}</span>
              <select
                aria-label={t("common.selectHost")}
                value={selectedHostId}
                onChange={(event) => setSelectedHostId(event.target.value)}
                className="h-10 w-full rounded-md border bg-background px-3"
              >
                <option value="">{t("common.selectHost")}</option>
                {hosts.data?.hosts.map((host) => (
                  <option key={host.id} value={host.id}>
                    {host.name || host.address}
                  </option>
                ))}
              </select>
            </label>
            <label className="space-y-2 text-sm">
              <span>{t("mcp.capabilityName")}</span>
              <select
                aria-label={t("mcp.capabilityName")}
                value={selectedTool}
                onChange={(event) => setSelectedTool(event.target.value)}
                className="h-10 w-full rounded-md border bg-background px-3"
              >
                <option value="">{t("mcp.noTools")}</option>
                {toolViews.map((item) => {
                  return (
                    <option key={item.id} value={item.id} disabled={!item.available}>
                      {item.displayName} · {item.id}
                    </option>
                  );
                })}
              </select>
            </label>
          </div>
          {fields.length > 0 && (
            <div className="grid gap-3 md:grid-cols-2">
              {fields.map(({ name, schema, required }) => (
                <label key={name} className="space-y-2 text-sm">
                  <span>
                    {name}
                    {required ? " *" : ""}
                  </span>
                  <input
                    aria-label={name}
                    value={schemaValues[name] || ""}
                    type={
                      schema.format === "password"
                        ? "password"
                        : schema.type === "number" || schema.type === "integer"
                          ? "number"
                          : "text"
                    }
                    onChange={(event) => {
                      const next = {
                        ...schemaValues,
                        [name]: event.target.value,
                      };
                      setSchemaValues(next);
                      setArgumentsText(
                        JSON.stringify(
                          Object.fromEntries(
                            Object.entries(next).filter(
                              ([, item]) => item !== "",
                            ),
                          ),
                          null,
                          2,
                        ),
                      );
                    }}
                    className="h-10 w-full rounded-md border bg-background px-3"
                  />
                </label>
              ))}
            </div>
          )}
          <label className="space-y-2 text-sm">
            <span>{t("mcp.argumentsJson")}</span>
            <textarea
              aria-label={t("mcp.argumentsJson")}
              value={argumentsText}
              onChange={(event) => setArgumentsText(event.target.value)}
              className="min-h-24 w-full rounded-md border bg-background px-3 py-2 font-mono text-xs"
            />
          </label>
          <Button
            onClick={() => void invoke()}
            disabled={!selectedHostId || !selectedTool || invoking}
          >
            {invoking && <Loader2 className="h-4 w-4 animate-spin" />}
            {t("common.execute")}
          </Button>
          {result && (
            <pre className="max-h-72 overflow-auto rounded-lg bg-muted/40 p-4 text-xs">
              {result}
            </pre>
          )}
          <div className="rounded-lg border">
            <p className="border-b px-3 py-2 text-sm font-medium">
              {t("mcp.history")}
            </p>
            {history.length ? (
              history.map((item) => (
                <details key={item.id} className="border-b p-3 last:border-b-0">
                  <summary className="cursor-pointer text-sm">
                    {item.tool} · {item.hostId} · {item.at}
                  </summary>
                  <pre className="mt-2 max-h-40 overflow-auto whitespace-pre-wrap text-xs">
                    {item.result}
                  </pre>
                </details>
              ))
            ) : (
              <p className="p-3 text-sm text-muted-foreground">
                {t("mcp.noHistory")}
              </p>
            )}
          </div>
        </CardContent>
      </Card>
    </div>
  );
}

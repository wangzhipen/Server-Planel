import { PageBarActions } from "@/components/page-bar-actions";
import { useEffect, useMemo, useRef, useState } from "react";
import { useV8Query } from "@/hooks/use-v8-query";
import {
  v8Api,
  type V8MCPConnectorList,
  type V8MCPContract,
  type V8MCPToolList,
} from "@/api/v8";
import { useAppStore, useHostContextReset } from "@/stores/app-store";
import { useI18n } from "@/i18n";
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
import { ChevronRight, History, KeyRound, Loader2, Plug, RefreshCw, Search, ShieldCheck, Workflow } from "lucide-react";
import { useToast } from "@/components/ui/toast";
import { cn } from "@/lib/utils";
import { Tabs, TabsContent, TabsList, TabsTrigger } from "@/components/ui/tabs";
import { MCPAccessTokens, MCPApprovals, MCPCalls, MCPExternalServers } from "@/components/mcp-access";
import { toolLabel } from "@/pages/ai/transcript";
import { Input } from "@/components/ui/input";
import { PlainButton } from "@/components/ui/plain-button";
import { Select } from "@/components/ui/select";
import { Textarea } from "@/components/ui/textarea";
import { useDefaultHost } from "@/lib/use-default-host";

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
  const { t, tx } = useI18n();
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
  // A notification about a waiting change links to ?tab=approvals.
  const [tab, setTab] = useState(() => (typeof window !== "undefined" && new URLSearchParams(window.location.search).get("tab") === "approvals" ? "approvals" : "access"));
  const [callsFor, setCallsFor] = useState<{ id: string; name: string } | null>(null);
  const [toolSearch, setToolSearch] = useState("");
  const approvals = useV8Query("mcp-approvals-count", () => v8Api.call<{ approvals?: Array<{ status?: string }> }>("GET", "/api/v8/mcp/approvals"), [tab], { retry: 0, enabled: isAdmin });
  const pendingApprovals = (approvals.data?.approvals || []).filter((item) => item.status === "pending").length;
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
  const categoryNames: Record<string, [string, string]> = {
    port: ["端口", "Ports"], process: ["进程", "Processes"], software: ["软件", "Software"], task: ["任务", "Tasks"],
    linux: ["系统", "System"], host: ["主机", "Host"], file: ["文件", "Files"], service: ["服务", "Services"], docker: ["容器", "Containers"], cron: ["计划任务", "Cron"], website: ["网站", "Websites"], app: ["应用", "Apps"], market: ["软件", "Software"], portmap: ["端口映射", "Port mappings"], database: ["数据库", "Databases"], metrics: ["指标", "Metrics"], monitor: ["监控", "Monitoring"], security: ["安全", "Security"], k8s: ["Kubernetes", "Kubernetes"],
  };
  const toolGroups = useMemo(() => {
    const needle = toolSearch.trim().toLowerCase();
    const groups = new Map<string, Array<(typeof toolViews)[number] & { label: string }>>();
    for (const tool of toolViews) {
      const label = tool.baseName === tool.id ? toolLabel(tool.id, tx) : tool.baseName;
      if (needle && ![tool.id, label, tool.description].some((text) => text.toLowerCase().includes(needle))) continue;
      const group = tool.id.split(".")[0] || tool.category;
      groups.set(group, [...(groups.get(group) || []), { ...tool, label }]);
    }
    return [...groups.entries()];
    // categoryNames is constant.
  }, [toolViews, toolSearch, tx]);
  const fallbackHost = useDefaultHost(hosts.data?.hosts);
  useEffect(() => {
    if (!selectedHostId && fallbackHost)
      setSelectedHostId(fallbackHost.id, { syncUrl: false });
  }, [fallbackHost, hosts.data, selectedHostId, setSelectedHostId]);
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

  const toolsPanel = (
    <div className="space-y-6">
      <Card>
        <CardHeader>
          <CardTitle className="flex items-center gap-2 text-base"><Workflow className="h-4 w-4 text-primary" />{tx("面板提供的工具", "Tools the panel offers")}</CardTitle>
          <CardDescription>{tx("外部 AI 和面板 AI 助手都用这些工具。点击一项可以在下面试用。", "External AI and the panel's assistant use these tools. Click one to try it below.")}</CardDescription>
        </CardHeader>
        <CardContent className="space-y-3">
          <label className="relative block">
            <Search className="pointer-events-none absolute left-2.5 top-2.5 h-3.5 w-3.5 text-muted-foreground" />
            <Input value={toolSearch} onChange={(event) => setToolSearch(event.target.value)} placeholder={tx("搜索工具", "Search tools")} className="h-9 w-full rounded-lg border bg-background pl-8 pr-2 text-sm" />
          </label>
          {tools.loading && !toolViews.length && <p className="text-sm text-muted-foreground">{t("common.loading")}</p>}
          {!tools.loading && !toolGroups.length && <p className="text-sm text-muted-foreground">{t("mcp.noTools")}</p>}
          <div className="divide-y rounded-lg border">
            {toolGroups.map(([group, rows]) => {
              const name = categoryNames[group];
              return (
                <details key={group} className="group/tools" open={Boolean(toolSearch.trim())}>
                  <summary className="flex cursor-pointer list-none items-center gap-2 px-3 py-2 text-sm font-medium [&::-webkit-details-marker]:hidden">
                    <ChevronRight className="h-3.5 w-3.5 text-muted-foreground transition-transform group-open/tools:rotate-90" />
                    {name ? tx(name[0], name[1]) : group}
                    <span className="text-xs font-normal text-muted-foreground">{rows.length}</span>
                  </summary>
                  <div className="space-y-px px-1.5 pb-2">
                    {rows.map((tool) => (
                      <PlainButton key={tool.id} type="button" disabled={!tool.available} onClick={() => setSelectedTool(tool.id)} className={cn("flex w-full flex-wrap items-center gap-2 rounded-md px-2 py-1.5 text-left text-xs transition-colors disabled:opacity-50", selectedTool === tool.id ? "bg-primary/10" : "hover:bg-muted")}>
                        <span className="font-medium">{tool.label}</span>
                        <code className="font-mono text-micro text-muted-foreground">{tool.id}</code>
                        <span className="min-w-0 flex-1 truncate text-muted-foreground" title={tool.description}>{tool.description}</span>
                        <Badge variant={tool.readOnly === false ? "warning" : tool.readOnly === true ? "success" : "outline"}>{tool.readOnly === false ? t("mcp.write") : tool.readOnly === true ? t("mcp.readOnly") : t("mcp.unknown")}</Badge>
                      </PlainButton>
                    ))}
                  </div>
                </details>
              );
            })}
          </div>
        </CardContent>
      </Card>
      <Card>
        <CardHeader>
          <CardTitle className="text-base">{tx("试用工具", "Try a tool")}</CardTitle>
          <CardDescription>{t("mcp.invokeDescription")}</CardDescription>
        </CardHeader>
        <CardContent className="space-y-4">
          <div className="grid gap-4 lg:grid-cols-2">
            <label className="space-y-2 text-sm">
              <span>{t("common.selectHost")}</span>
              <Select aria-label={t("common.selectHost")} value={selectedHostId} onChange={(event) => setSelectedHostId(event.target.value)} className="h-10 w-full rounded-md border bg-background px-3">
                <option value="">{t("common.selectHost")}</option>
                {hosts.data?.hosts.map((host) => (
                  <option key={host.id} value={host.id}>{host.name || host.address}</option>
                ))}
              </Select>
            </label>
            <label className="space-y-2 text-sm">
              <span>{t("mcp.capabilityName")}</span>
              <Select aria-label={t("mcp.capabilityName")} value={selectedTool} onChange={(event) => setSelectedTool(event.target.value)} className="h-10 w-full rounded-md border bg-background px-3">
                <option value="">{t("mcp.noTools")}</option>
                {toolViews.map((item) => (
                  <option key={item.id} value={item.id} disabled={!item.available}>{(item.baseName === item.id ? toolLabel(item.id, tx) : item.baseName)} · {item.id}</option>
                ))}
              </Select>
            </label>
          </div>
          {fields.length > 0 && (
            <div className="grid gap-3 md:grid-cols-2">
              {fields.map(({ name, schema, required }) => (
                <label key={name} className="space-y-2 text-sm">
                  <span>{name}{required ? " *" : ""}</span>
                  <Input
                    aria-label={name}
                    value={schemaValues[name] || ""}
                    type={schema.format === "password" ? "password" : schema.type === "number" || schema.type === "integer" ? "number" : "text"}
                    onChange={(event) => {
                      const next = { ...schemaValues, [name]: event.target.value };
                      setSchemaValues(next);
                      setArgumentsText(JSON.stringify(Object.fromEntries(Object.entries(next).filter(([, item]) => item !== "")), null, 2));
                    }}
                    className="h-10 w-full rounded-md border bg-background px-3"
                  />
                </label>
              ))}
            </div>
          )}
          <label className="space-y-2 text-sm">
            <span>{t("mcp.argumentsJson")}</span>
            <Textarea aria-label={t("mcp.argumentsJson")} value={argumentsText} onChange={(event) => setArgumentsText(event.target.value)} className="min-h-24 w-full rounded-md border bg-background px-3 py-2 font-mono text-xs" />
          </label>
          <Button onClick={() => void invoke()} disabled={!selectedHostId || !selectedTool || invoking}>
            {invoking && <Loader2 className="h-4 w-4 animate-spin" />}
            {t("common.execute")}
          </Button>
          {result && <pre className="max-h-72 overflow-auto rounded-lg bg-muted/40 p-4 text-xs">{result}</pre>}
          {history.length > 0 && (
            <div className="rounded-lg border">
              <p className="border-b px-3 py-2 text-sm font-medium">{t("mcp.history")}</p>
              {history.map((item) => (
                <details key={item.id} className="border-b p-3 last:border-b-0">
                  <summary className="cursor-pointer text-sm">{item.tool} · {item.hostId} · {item.at}</summary>
                  <pre className="mt-2 max-h-40 overflow-auto whitespace-pre-wrap text-xs">{item.result}</pre>
                </details>
              ))}
            </div>
          )}
        </CardContent>
      </Card>
      <details className="rounded-xl border p-4">
        <summary className="cursor-pointer text-sm text-muted-foreground">{tx("开发者信息：接口契约与内置连接器", "Developer info: API contract and built-in connectors")}</summary>
        <div className="mt-4 grid gap-4 md:grid-cols-2">
          <div className="rounded-lg bg-muted/40 p-3">
            <p className="flex items-center gap-2 text-xs text-muted-foreground"><ShieldCheck className="h-3.5 w-3.5" />{t("mcp.contractHash")}</p>
            <p className="mt-1 break-all font-mono text-xs">{contract.data?.contractHash || tools.data?.contractHash || "—"}</p>
          </div>
          <div className="space-y-2">
            {connectors.data?.connectors.length ? connectors.data.connectors.map((connector, index) => {
              const item = connector as Record<string, unknown>;
              const name = value(item, ["name", "id"]) || t("mcp.genericTool");
              return (
                <div key={name + "-" + index} className="flex items-center justify-between rounded-lg border p-2.5 text-sm">
                  <span>{name}<span className="ml-2 text-xs text-muted-foreground">{value(item, ["version"])}</span></span>
                  <Badge variant={item.enabled ? "success" : "secondary"}>{item.enabled ? t("mcp.enabled") : t("mcp.disabled")}</Badge>
                </div>
              );
            }) : <p className="text-sm text-muted-foreground">{t("mcp.noConnectors")}</p>}
          </div>
        </div>
      </details>
    </div>
  );

  return (
    <div className="space-y-6">
      <div className="flex flex-col justify-between gap-4 md:flex-row md:items-end">
        <div>
          <p className="text-2xl font-semibold tracking-tight">{t("mcp.title")}</p>
          <p className="mt-1 text-sm text-muted-foreground">{t("mcp.description")}</p>
        </div>
        <PageBarActions>
          <Button variant="outline" onClick={() => { tools.reload(); connectors.reload(); contract.reload(); approvals.reload(); }}>
            <RefreshCw className="h-4 w-4" />
            {t("mcp.refresh")}
          </Button>
        </PageBarActions>
      </div>
      {error && (
        <Card className="border-amber-200 bg-amber-50 dark:border-amber-900 dark:bg-amber-950/30">
          <CardContent className="pt-5 text-sm text-amber-800 dark:text-amber-200">{t("mcp.unavailable", { message: errorMessage(error, t) })}</CardContent>
        </Card>
      )}
      {isAdmin ? (
        <Tabs value={tab} onValueChange={setTab}>
          <TabsList className="h-auto flex-wrap justify-start gap-y-1">
            <TabsTrigger value="access"><KeyRound className="h-3.5 w-3.5" />{tx("外部 AI 接入", "External AI access")}</TabsTrigger>
            <TabsTrigger value="servers"><Plug className="h-3.5 w-3.5" />{tx("外部工具", "External tools")}</TabsTrigger>
            <TabsTrigger value="approvals"><ShieldCheck className="h-3.5 w-3.5" />{tx("待批准", "Approvals")}{pendingApprovals > 0 && <Badge variant="warning" className="ml-1">{pendingApprovals}</Badge>}</TabsTrigger>
            <TabsTrigger value="calls"><History className="h-3.5 w-3.5" />{tx("调用记录", "Calls")}</TabsTrigger>
            <TabsTrigger value="tools"><Workflow className="h-3.5 w-3.5" />{tx("工具", "Tools")}</TabsTrigger>
          </TabsList>
          <TabsContent value="access"><MCPAccessTokens onShowCalls={(token) => { setCallsFor(token); setTab("calls"); }} /></TabsContent>
          <TabsContent value="servers"><MCPExternalServers /></TabsContent>
          <TabsContent value="approvals"><Card><CardContent className="pt-5"><MCPApprovals /></CardContent></Card></TabsContent>
          <TabsContent value="calls"><Card><CardContent className="pt-5"><MCPCalls tokenId={callsFor?.id} tokenName={callsFor?.name} onClear={() => setCallsFor(null)} /></CardContent></Card></TabsContent>
          <TabsContent value="tools">{toolsPanel}</TabsContent>
        </Tabs>
      ) : toolsPanel}
    </div>
  );
}

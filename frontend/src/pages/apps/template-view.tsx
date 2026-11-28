// One template: what it installs, its settings, the preflight check and installing it.
import { useRef, useState } from "react";
import { ArrowLeft, CheckCircle2, Loader2, ShieldCheck } from "lucide-react";
import { v8Api } from "@/api/v8";
import { errorMessage, responseError } from "@/errors";
import { useV8Query } from "@/hooks/use-v8-query";
import { useI18n, localize } from "@/i18n";
import { useToast } from "@/components/ui/toast";
import { PageHeader } from "@/components/page-header";
import { Badge } from "@/components/ui/badge";
import { Button } from "@/components/ui/button";
import { Card, CardContent, CardDescription, CardHeader, CardTitle } from "@/components/ui/card";
import { Dialog, DialogContent, DialogDescription, DialogHeader, DialogTitle } from "@/components/ui/dialog";
import { ErrorState, Info, list, LoadingState, record, type RecordValue, text } from "@/pages/apps/shared";
import { Input } from "@/components/ui/input";
import { PlainButton } from "@/components/ui/plain-button";
import { Select } from "@/components/ui/select";

export function TemplateView({
  id,
  onNavigate,
}: {
  id: string;
  onNavigate: (path: string) => void;
}) {
  const { t } = useI18n();
  const { toast } = useToast();
  const [hostId, setHostId] = useState("");
  const [instanceName, setInstanceName] = useState("");
  const operationLock = useRef(false);
  const currentInputs = useRef("");
  const [preflightInputs, setPreflightInputs] = useState("");
  const [operationError, setOperationError] = useState("");
  const [values, setValues] = useState<Record<string, string>>({});
  const [ports, setPorts] = useState<Record<string, string>>({});
  const [volumes, setVolumes] = useState<Record<string, string>>({});
  const [preflight, setPreflight] = useState<RecordValue>();
  const [confirmOpen, setConfirmOpen] = useState(false);
  const [busy, setBusy] = useState(false);
  const [step, setStep] = useState(1);
  const template = useV8Query(
    (signal) => v8Api.getAppTemplate(id, { signal }),
    [id],
    { passSignal: true, dedupKey: `app-template:${id}` },
  );
  const hosts = useV8Query((signal) => v8Api.listHosts({ signal }), [], {
    passSignal: true,
    dedupKey: "hosts-list",
  });
  const selectedHost = hosts.data?.hosts.find((host) => host.id === hostId);
  const directHost = ["direct", "agent"].includes(
    String(selectedHost?.connectionMode || "").toLowerCase(),
  );
  const item = template.data?.template;
  const fields = [...(item?.variables || []), ...(item?.secrets || [])].map(
    record,
  );
  const steps = [
    t("apps.stepApplication"),
    t("apps.stepHostPreflight"),
    t("apps.stepConfirm"),
  ];
  const checks = Array.isArray(preflight?.checks)
    ? preflight.checks.map(record)
    : [];
  const preflightBlocked =
    preflight?.canInstall === false || preflight?.status === "BLOCKED";
  const portPayload = Object.fromEntries(
    (item?.ports || []).map((port) => {
      const value = record(port);
      return [
        text(value.name),
        ports[text(value.name)] || text(value.defaultPort),
      ];
    }),
  );
  const volumePayload = directHost
    ? {}
    : Object.fromEntries(
        (item?.volumes || []).map((volume) => {
          const value = record(volume);
          return [
            text(value.name),
            volumes[text(value.name)] || text(value.defaultPath),
          ];
        }),
      );
  const inputIdentity = JSON.stringify({id, hostId, ports: portPayload, volumes: volumePayload, values});
  currentInputs.current = inputIdentity;
  const preflightReady = Boolean(preflight && preflightInputs === inputIdentity && preflight.canInstall === true && !preflightBlocked);
  async function runPreflight() {
    if (!item || !hostId || operationLock.current) return;
    operationLock.current = true;
    const identity = inputIdentity;
    setBusy(true);
    setOperationError("");
    try {
      const response = await v8Api.preflightApp({
        templateId: item.id,
        hostId,
        ports: portPayload,
      });
      if (response.success !== true) throw responseError(response, t);
      if (currentInputs.current !== identity) return;
      setPreflight(record(response.preflight));
      setPreflightInputs(identity);
    } catch (error) {
      if (currentInputs.current === identity) setOperationError(errorMessage(error, t));
      toast(
        errorMessage(error, t),
        t("apps.preflight"),
      );
    } finally {
      operationLock.current = false;
      setBusy(false);
    }
  }
  async function install() {
    if (!item || !hostId || operationLock.current || !preflightReady || !instanceName.trim() || instanceName.trim().length > 64) return;
    const missing = fields.find((field) => field.required === true && !text(field.default) && !values[text(field.key)]);
    if (missing) {
      setOperationError(localize("请先在第 2 步填写：{name}", "Fill this in on step 2 first: {name}", { name: text(missing.label, text(missing.key)) }));
      return;
    }
    operationLock.current = true;
    setBusy(true);
    setOperationError("");
    try {
      const response = await v8Api.installApp({
        templateId: item.id,
        hostId,
        name: instanceName.trim(),
        values,
        ports: portPayload,
        volumes: volumePayload,
        confirm: true,
      });
      if (response.success !== true) throw responseError(response, t);
      setConfirmOpen(false);
      toast(t("common.actionSubmitted"), t("apps.install"));
      onNavigate(`/apps/instances/${encodeURIComponent(response.instance.id)}`);
    } catch (error) {
      setOperationError(errorMessage(error, t));
      toast(
        errorMessage(error, t),
        t("apps.install"),
      );
    } finally {
      operationLock.current = false;
      setBusy(false);
    }
  }
  if (template.loading) return <LoadingState />;
  if (template.error || !item)
    return (
      <ErrorState
        message={template.error ? errorMessage(template.error, t) : t("common.notFound")}
        onRetry={() => template.reload()}
      />
    );
  return (
    <main className="space-y-5">
      <PageHeader
        item
        title={item.name}
        description={item.description}
        actions={
          <Button variant="ghost" onClick={() => onNavigate("/apps")}>
            <ArrowLeft className="h-4 w-4" />
            {t("apps.catalog")}
          </Button>
        }
      />
      <nav
        aria-label={t("apps.install")}
        className="grid grid-cols-1 gap-2 sm:grid-cols-3"
      >
        {steps.map((label, index) => (
          <PlainButton
            key={label}
            type="button"
            aria-current={step === index + 1 ? "step" : undefined}
            onClick={() => setStep(index + 1)}
            className={`rounded-md border px-3 py-2 text-left text-xs ${step === index + 1 ? "border-primary bg-primary/10 font-semibold" : "text-muted-foreground"}`}
          >
            <span className="mr-1">{index + 1}.</span>
            {label}
          </PlainButton>
        ))}
      </nav>
      {step === 1 && (
        <Card>
          <CardHeader>
            <CardTitle>{t("apps.requirements")}</CardTitle>
          </CardHeader>
          <CardContent className="grid gap-4 sm:grid-cols-2">
            <Info label={t("apps.runtime")} value={item.runtimeType} />
            <Info
              label={t("common.version")}
              value={text(
                item.versions?.[0] && record(item.versions[0]).version,
              )}
            />
            <Info
              label={t("apps.resources")}
              value={`${item.minimumResources.cpu} · ${item.minimumResources.memory} · ${item.minimumResources.disk}`}
            />
            <Info
              label={t("apps.ports")}
              value={
                item.ports.map((port) => text(record(port).name)).join(", ") ||
                t("common.none")
              }
            />
            <Info
              label={t("apps.volumes")}
              value={
                item.volumes
                  .map((volume) => text(record(volume).containerPath))
                  .join(", ") || t("common.none")
              }
            />
          </CardContent>
        </Card>
      )}
      {step === 2 && (
        <Card>
          <CardHeader>
            <CardTitle>{t("apps.stepHostPreflight")}</CardTitle>
            <CardDescription>{t("apps.installDescription")}</CardDescription>
          </CardHeader>
          <CardContent className="space-y-4">
            <label className="block space-y-1.5"><span className="text-sm font-medium">{localize("实例名称", "Instance name")}</span><Input aria-label={localize("实例名称", "Instance name")} value={instanceName} maxLength={64} disabled={busy} onChange={event => setInstanceName(event.target.value)} placeholder={item.slug ? `my-${item.slug}` : ""} className="h-10 w-full rounded-md border bg-background px-3 text-sm" /><span className="text-xs text-muted-foreground">{localize("为本次实例使用独立名称；模板名称不是实例身份。", "Use a distinct name for this instance; the template name is not its identity.")}</span></label>
            <label className="block space-y-1.5">
              <span className="text-sm font-medium">{t("apps.host")}</span>
              <Select
                value={hostId}
                onChange={(event) => {
                  setHostId(event.target.value);
                  setVolumes({});
                  setPreflight(undefined);
                }}
                className="h-10 w-full rounded-md border bg-background px-3 text-sm"
                aria-label={t("apps.chooseHost")}
              >
                <option value="">{t("apps.chooseHost")}</option>
                {hosts.data?.hosts.map((host) => (
                  <option key={host.id} value={host.id}>
                    {host.name} · {host.address}
                  </option>
                ))}
              </Select>
              {!hosts.loading && !hosts.error && !hosts.data?.hosts.length && (
                <span className="mt-2 block text-sm text-muted-foreground">{t("apps.noHosts")}</span>
              )}
            </label>
            <Button
              variant="outline"
              disabled={!hostId || busy}
              onClick={runPreflight}
            >
              {busy ? (
                <Loader2 className="h-4 w-4 animate-spin" />
              ) : (
                <ShieldCheck className="h-4 w-4" />
              )}
              {t("apps.preflight")}
            </Button>
            {preflight && preflightInputs === inputIdentity && <PreflightPanel value={preflight} checks={checks} />}
            {operationError && <p role="alert" className="text-sm text-destructive">{operationError}{localize("；输入已保留，请核对原因后重新预检。", "; your input is kept. Check the reason and run the preflight again.")}</p>}
            <details open={fields.some((field) => field.required === true && !text(field.default))} className="rounded-lg border p-3">
              <summary className="cursor-pointer text-sm font-medium">{t("apps.advancedSettings")}</summary>
              <div className="mt-4 space-y-5">
                <div className="space-y-3">
                  <h3 className="text-sm font-medium">{t("apps.configuration")}</h3>
                  {fields.some((field) => ["password", "secret", "token"].includes(text(field.type))) && <p className="text-xs text-muted-foreground">{t("apps.secretNeverShown")}</p>}
                  {fields.length ? fields.map((field) => (
                    <label key={text(field.key)} className="block space-y-1.5">
                      <span className="text-sm font-medium">
                        {text(field.label, text(field.key))}{field.required ? " *" : ""}
                      </span>
                      {field.type === "enum" ? (
                        <Select
                          value={values[text(field.key)] || ""}
                          onChange={(event) => setValues((current) => ({ ...current, [text(field.key)]: event.target.value }))}
                          className="h-10 w-full rounded-md border bg-background px-3 text-sm"
                        >
                          <option value="">{t("common.choose")}</option>
                          {list(field.options).map((option) => <option key={option}>{option}</option>)}
                        </Select>
                      ) : (
                        <Input
                          type={["password", "secret", "token"].includes(text(field.type)) ? "password" : "text"}
                          value={values[text(field.key)] || ""}
                          onChange={(event) => setValues((current) => ({ ...current, [text(field.key)]: event.target.value }))}
                          placeholder={["password", "secret", "token"].includes(text(field.type)) ? localize("设置一个密码", "Set a password") : text(field.default)}
                          className="h-10 w-full rounded-md border bg-background px-3 text-sm outline-none focus:ring-2 focus:ring-ring"
                        />
                      )}
                    </label>
                  )) : <p className="text-sm text-muted-foreground">{t("common.noData")}</p>}
                </div>
                <div className="space-y-3">
                  <h3 className="text-sm font-medium">{t("apps.resources")}</h3>
                  <p className="text-xs text-muted-foreground">{t("apps.volumeSafety")}</p>
                  <div className="grid gap-4 sm:grid-cols-2">
                    {item.ports.map((port) => {
                      const value = record(port);
                      const key = text(value.name);
                      return <label key={key} className="block space-y-1.5">
                        <span className="text-sm font-medium">{text(value.description, key)}</span>
                        <Input inputMode="numeric" value={ports[key] || ""} placeholder={text(value.defaultPort)} onChange={(event) => { setPorts((current) => ({ ...current, [key]: event.target.value })); setPreflight(undefined); }} className="h-10 w-full rounded-md border bg-background px-3 text-sm" />
                      </label>;
                    })}
                    {directHost ? (
                      <p className="text-sm text-muted-foreground sm:col-span-2">
                        {t("apps.directManagedData")}
                      </p>
                    ) : item.volumes.map((volume) => {
                      const value = record(volume);
                      const key = text(value.name);
                      return <label key={key} className="block space-y-1.5">
                        <span className="text-sm font-medium">{key}</span>
                        <Input value={volumes[key] || ""} placeholder={text(value.defaultPath)} onChange={(event) => { setVolumes((current) => ({ ...current, [key]: event.target.value })); setPreflight(undefined); }} className="h-10 w-full rounded-md border bg-background px-3 text-sm" />
                      </label>;
                    })}
                  </div>
                </div>
              </div>
            </details>
          </CardContent>
        </Card>
      )}
      {step === 3 && (
        <Card>
          <CardHeader>
            <CardTitle>{t("apps.confirmInstall")}</CardTitle>
            <CardDescription>{t("apps.installDescription")}</CardDescription>
          </CardHeader>
          <CardContent className="space-y-3 text-sm">
            <Info
              label={t("apps.host")}
              value={
                hosts.data?.hosts.find((host) => host.id === hostId)?.name ||
                t("apps.chooseHost")
              }
            />
            <Info
              label={t("common.version")}
              value={text(
                item.versions?.[0] && record(item.versions[0]).version,
              )}
            />
            <Info
              label={t("apps.ports")}
              value={
                Object.entries(portPayload)
                  .map(([key, value]) => `${key}: ${value}`)
                  .join(", ") || t("common.none")
              }
            />
            <Info
              label={t("apps.volumes")}
              value={
                Object.entries(volumePayload)
                  .map(([key, value]) => `${key}: ${value}`)
                  .join(", ") || localize("面板管理的独立目录", "A separate directory managed by the panel")
              }
            />
            <p className="text-xs text-muted-foreground">
              {t("apps.secretNeverShown")}
            </p>
            {preflight && preflightInputs === inputIdentity && <PreflightPanel value={preflight} checks={checks} />}
          </CardContent>
        </Card>
      )}
      <div className="flex flex-wrap justify-between gap-2">
        <Button
          variant="outline"
          disabled={step === 1}
          onClick={() => setStep((current) => Math.max(1, current - 1))}
        >
          {t("apps.previous")}
        </Button>
        {step < 3 ? (
          <Button
            disabled={
              step === 2 && (!hostId || busy || Boolean(preflight && preflightBlocked))
            }
            onClick={() => {
              if (step === 2 && !preflight) void runPreflight();
              else setStep((current) => Math.min(3, current + 1));
            }}
          >
            {t("apps.next")}
          </Button>
        ) : (
          <Button
            disabled={!hostId || !preflightReady || !instanceName.trim() || busy}
            onClick={() => setConfirmOpen(true)}
          >
            {t("apps.install")}
          </Button>
        )}
      </div>
      <Dialog open={confirmOpen} onOpenChange={setConfirmOpen}>
        <DialogContent>
          <DialogHeader>
            <DialogTitle>{t("apps.confirmInstall")}</DialogTitle>
            <DialogDescription>
              {t("apps.installDescription")}
            </DialogDescription>
          </DialogHeader>
          <div className="space-y-2 rounded-lg bg-muted p-3 text-sm">
            <Info label={t("apps.instance")} value={instanceName.trim()} />
            <Info
              label={t("apps.host")}
              value={
                hosts.data?.hosts.find((host) => host.id === hostId)?.name ||
                hostId
              }
            />
            <Info
              label={t("apps.ports")}
              value={Object.entries(portPayload)
                .map(([key, value]) => `${key}: ${value}`)
                .join(", ")}
            />
            <Info
              label={t("apps.volumes")}
              value={Object.entries(volumePayload)
                .map(([key, value]) => `${key}: ${value}`)
                .join(", ") || localize("面板管理的独立目录", "A separate directory managed by the panel")}
            />
            <p className="pt-2 text-xs text-muted-foreground">
              {t("apps.secretNeverShown")}
            </p>
          </div>
          {operationError && <p role="alert" className="text-sm text-destructive">{operationError}</p>}
          <div className="flex justify-end gap-2">
            <Button variant="outline" onClick={() => setConfirmOpen(false)}>
              {t("common.cancel")}
            </Button>
            <Button disabled={busy} onClick={install}>
              {busy ? <Loader2 className="h-4 w-4 animate-spin" /> : null}
              {t("common.confirm")}
            </Button>
          </div>
        </DialogContent>
      </Dialog>
    </main>
  );
}

function PreflightPanel({
  value,
  checks,
}: {
  value: RecordValue;
  checks: RecordValue[];
}) {
  const { t } = useI18n();
  const status = text(value.status, "unknown");
  return (
    <div className="space-y-2 rounded-lg border p-3">
      <div className="flex items-center justify-between">
        <span className="text-sm font-medium">{t("apps.preflight")}</span>
        <Badge
          variant={
            status === "BLOCKED"
              ? "danger"
              : status === "WARNING"
                ? "warning"
                : "success"
          }
        >
          {status === "BLOCKED"
            ? t("apps.preflightBlocked")
            : status === "WARNING"
              ? t("apps.preflightWarning")
              : t("apps.preflightPass")}
        </Badge>
      </div>
      {checks.map((check, index) => (
        <div key={`${text(check.key)}-${index}`} className="flex gap-2 text-xs">
          <CheckCircle2
            className={`mt-0.5 h-4 w-4 ${text(check.status) === "BLOCKED" ? "text-red-500" : text(check.status) === "WARNING" ? "text-amber-500" : "text-emerald-500"}`}
          />
          <span>
            {text(check.detail)}
            {check.suggestion ? ` · ${text(check.suggestion)}` : ""}
          </span>
        </div>
      ))}
    </div>
  );
}

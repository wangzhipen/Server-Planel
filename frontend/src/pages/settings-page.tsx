// Settings: the sections and their navigation.
import "@/i18n/pages/about-version";
import { CredentialsCard } from "@/pages/credentials-card";
import { AccountSection } from "@/pages/account-settings";
import { SecuritySection } from "@/pages/security-settings";
import { AppearancePreferences, ThemePicker, GeneralPreferences, LoginPageSettings, NotificationPreferences, SaveBar, SessionPreferences, TerminalPreferences } from "@/pages/settings-preferences";
import { AISection, ChannelsSection, SystemSection } from "@/pages/system-settings";
import { useEffect, useRef, useState } from "react";
import { CheckCircle2, Loader2, RefreshCw } from "lucide-react";
import { v8Api } from "@/api/v8";
import { useV8Query } from "@/hooks/use-v8-query";
import { Badge } from "@/components/ui/badge";
import { Button } from "@/components/ui/button";
import { Card, CardContent, CardDescription, CardHeader, CardTitle } from "@/components/ui/card";
import { useI18n } from "@/i18n";
import { statusLabel } from "@/i18n/status";
import { errorMessage, responseError } from "@/errors";
import { useToast } from "@/components/ui/toast";
import { useTheme, type ThemeMode } from "@/themes/theme-provider";
import { capabilityCategoryLabel, capabilityEntries, capabilityStateLabel } from "@/lib/capability-labels";
import { appPath } from "@/app/routes";
import { PageHeader } from "@/components/page-header";
import { compareRuntimeContract, getRuntimeManifest } from "@/api/runtime";
import { ErrorCard, type JsonRecord, Loading, useV8Hosts } from "@/pages/host-workspace/shared";
import { SettingsField, SettingsFieldsCard, SettingsInfoItem } from "@/pages/settings-fields";
import { Checkbox } from "@/components/ui/checkbox";
import { Input } from "@/components/ui/input";
import { Select } from "@/components/ui/select";
import { Field } from "@/components/ui/field";
import { ModuleSettings } from "@/pages/settings-modules";
import { usePanelModules } from "@/lib/panel-modules";

export type SettingsSection = "account" | "system" | "general" | "appearance" | "terminal" | "members" | "credentials" | "notifications" | "security" | "advanced" | "about" | "runtime" | "agent" | "ai";

export function SettingsPage({ section = "general" }: { section?: SettingsSection } = {}) {
  const { t, tx, language, setLanguage } = useI18n();
  const { toast } = useToast();
  const { mode, setMode } = useTheme();
  const settings = useV8Query(() => v8Api.getSettings(), []);
  const features = useV8Query(() => v8Api.getFeatures(), []);
  const panelModules = usePanelModules().modules;
  const runtime = useV8Query(
    "runtime-contract",
    (signal) => getRuntimeManifest(signal),
    [],
    { cacheTtlMs: 10_000, staleWhileRevalidate: false, retry: 0, timeoutMs: 3_000 },
  );
  const agentContext = useV8Hosts();
  const isAdmin = agentContext.isAdmin;
  const currentSection: SettingsSection = (section === "advanced" || section === "system") && !isAdmin ? "general" : section;
  const [value, setValue] = useState<JsonRecord>({});
  const [savingSettings, setSavingSettings] = useState(false);
  const [modeDraft, setModeDraft] = useState<ThemeMode>(mode);
  const [languageDraft, setLanguageDraft] = useState(language);
  useEffect(() => setModeDraft(mode), [mode]);
  useEffect(() => setLanguageDraft(language), [language]);
  // A new interface language is confirmed once it is in use, so the note is
  // in the language just chosen rather than the one being left.
  const announceSaved = useRef(false);
  useEffect(() => { if (announceSaved.current) { announceSaved.current = false; toast(t("core.saveSuccess")); } }, [language]); // eslint-disable-line react-hooks/exhaustive-deps
  const [webhookEndpoint, setWebhookEndpoint] = useState("");
  const [webhookEnabled, setWebhookEnabled] = useState(false);
  const [webhookBusy, setWebhookBusy] = useState(false);
  const [webhookLoading, setWebhookLoading] = useState(false);
  const [webhookLoaded, setWebhookLoaded] = useState(false);
  const [webhookStatus, setWebhookStatus] = useState("");
  const [webhookError, setWebhookError] = useState("");
  useEffect(() => {
    if (settings.data?.settings) setValue(settings.data.settings);
  }, [settings.data]);
  useEffect(() => {
    if (currentSection !== "notifications" || !isAdmin) return;
    const controller = new AbortController();
    setWebhookLoading(true);
    setWebhookLoaded(false);
    setWebhookError("");
    void v8Api.getNotificationWebhook({ signal: controller.signal }).then((response) => {
      if (controller.signal.aborted) return;
      if (response?.success && response.settings) {
        setWebhookEndpoint(response.settings.endpoint || "");
        setWebhookEnabled(Boolean(response.settings.enabled));
        setWebhookStatus(response.settings.lastDeliveryStatus || "");
        setWebhookError(response.settings.lastDeliveryError || "");
        setWebhookLoaded(true);
      } else {
        throw new Error(t("settings.webhookLoadFailed"));
      }
    }).catch((error) => {
      if (!controller.signal.aborted) {
        setWebhookError(errorMessage(error, t));
        toast(t("settings.webhookLoadFailed"), errorMessage(error, t));
      }
    }).finally(() => {
      if (!controller.signal.aborted) setWebhookLoading(false);
    });
    return () => controller.abort();
  }, [currentSection, isAdmin, t, toast]);
  const settingFields = [
    { key: "defaultDir", label: t("core.settingDefaultDir"), type: "text" },
    {
      key: "terminalFontSize",
      label: t("core.settingTerminalFontSize"),
      type: "number",
      min: 12,
      max: 20,
      step: 1,
    },
    {
      key: "toastDuration",
      label: t("core.settingToastDuration"),
      type: "number",
      min: 1000,
      max: 60000,
      step: 100,
    },
    {
      key: "monitorInterval",
      label: t("core.settingMonitorInterval"),
      type: "number",
      min: 5000,
      max: 120000,
      step: 1000,
    },
    {
      key: "monitorSampleIntervalSeconds",
      label: t("core.settingMonitorSampleInterval"),
      type: "number",
      min: 30,
      max: 3600,
      step: 1,
    },
    {
      key: "monitorRetentionDays",
      label: t("core.settingMonitorRetentionDays"),
      type: "number",
      min: 1,
      max: 90,
      step: 1,
    },
    {
      key: "monitorMaxConcurrency",
      label: t("core.settingMonitorMaxConcurrency"),
      type: "number",
      min: 1,
      max: 20,
      step: 1,
    },
    {
      key: "alertHistoryRetentionDays",
      label: t("core.settingAlertHistoryRetentionDays"),
      type: "number",
      min: 1,
      max: 365,
      step: 1,
    },
    {
      key: "notificationHistoryRetentionDays",
      label: t("core.settingNotificationHistoryRetentionDays"),
      type: "number",
      min: 1,
      max: 365,
      step: 1,
    },
    {
      key: "auditHistoryRetentionDays",
      label: t("core.settingAuditHistoryRetentionDays"),
      type: "number",
      min: 0,
      max: 3650,
      step: 1,
    },
    {
      key: "softwareTaskMaxConcurrency",
      label: t("core.settingSoftwareTaskMaxConcurrency"),
      type: "number",
      min: 1,
      max: 10,
      step: 1,
    },
    {
      key: "softwareTaskTimeoutSeconds",
      label: t("core.settingSoftwareTaskTimeout"),
      type: "number",
      min: 60,
      max: 7200,
      step: 1,
    },
    {
      key: "softwareTaskRetentionDays",
      label: t("core.settingSoftwareTaskRetentionDays"),
      type: "number",
      min: 1,
      max: 365,
      step: 1,
    },
    {
      key: "softwareTaskLogRetentionDays",
      label: t("core.settingSoftwareTaskLogRetentionDays"),
      type: "number",
      min: 1,
      max: 365,
      step: 1,
    },
  ] as const;
  const validSettings = settingFields.every((field) => {
    const raw = value[field.key];
    if (field.type === "text") return typeof raw === "string" && raw.trim();
    const number = typeof raw === "number" ? raw : Number(raw);
    return (
      Number.isInteger(number) && number >= field.min && number <= field.max
    );
  });
  const visibleFields = currentSection === "general"
    ? settingFields.filter((field) => ["defaultDir", "toastDuration"].includes(field.key))
    : currentSection === "agent"
      ? settingFields.filter((field) => ["softwareTaskMaxConcurrency", "softwareTaskTimeoutSeconds", "softwareTaskRetentionDays", "softwareTaskLogRetentionDays"].includes(field.key))
      : currentSection === "runtime"
        ? settingFields.filter((field) => ["monitorInterval", "monitorSampleIntervalSeconds", "monitorRetentionDays", "monitorMaxConcurrency", "alertHistoryRetentionDays", "notificationHistoryRetentionDays", "auditHistoryRetentionDays"].includes(field.key))
        : [];
  const settingsSections: Array<{ key: SettingsSection; label: string }> = [
    { key: "account", label: tx("我的账号", "My account") },
    { key: "general", label: t("settings.sections.general") },
    { key: "appearance", label: t("settings.sections.appearance") },
    { key: "terminal", label: tx("终端", "Terminal") },
    { key: "members", label: t("settings.sections.members") },
    { key: "credentials", label: t("settings.sections.credentials") },
    { key: "notifications", label: t("settings.sections.notifications") },
    { key: "security", label: t("settings.sections.security") },
    ...(isAdmin ? [{ key: "system" as const, label: tx("系统", "System") }, { key: "ai" as const, label: t("settings.sections.ai") }, { key: "advanced" as const, label: t("settings.sections.advanced") }] : []),
    { key: "about", label: t("settings.sections.about") },
  ];
  const runtimeState = runtime.data ? compareRuntimeContract(runtime.data) : undefined;
  const runtimeStatusLabel = runtimeState
    ? ({
        aligned: t("settings.runtimeStatusAligned"),
        mismatch: t("settings.runtimeStatusMismatch"),
        unavailable: t("settings.runtimeStatusUnavailable"),
        development: t("settings.runtimeStatusDevelopment"),
        client: t("aboutVersion.runtimeClient"),
        "client-behind": t("aboutVersion.runtimeClientBehind"),
      } as const)[runtimeState.status]
    : t("common.loading");
  const capabilityGroups = new Map<string, ReturnType<typeof capabilityEntries>>();
  for (const entry of capabilityEntries((features.data?.features || {}) as Record<string, unknown>, t)) {
    const group = capabilityGroups.get(entry.metadata.category) || [];
    group.push(entry);
    capabilityGroups.set(entry.metadata.category, group);
  }
  const savedSettings = (settings.data?.settings || {}) as JsonRecord;
  const settingsDirty = Boolean(settings.data) && settingFields.some((field) => String(value[field.key] ?? "") !== String(savedSettings[field.key] ?? ""));
  async function save() {
    if (!validSettings) {
      toast(t("errors.invalidRequest"));
      return;
    }
    setSavingSettings(true);
    try {
      const payload = Object.fromEntries(
        settingFields.map((field) => [
          field.key,
          field.type === "text"
            ? String(value[field.key] || "")
            : Number(value[field.key]),
        ]),
      );
      const response = await v8Api.saveSettings(payload);
      if (
        response &&
        typeof response === "object" &&
        "success" in response &&
        response.success === false
      )
        throw new Error(t("core.operationFailed"));
      toast(t("core.saveSuccess"));
      settings.reload();
    } catch (error) {
      toast(t("core.operationFailed"), errorMessage(error, t));
    } finally {
      setSavingSettings(false);
    }
  }
  const settingsSaveBar = <SaveBar dirty={settingsDirty} busy={savingSettings} onSave={() => void save()} onReset={() => setValue(savedSettings)} />;
  async function saveWebhook() {
    setWebhookBusy(true);
    try {
      const response = await v8Api.saveNotificationWebhook({ enabled: webhookEnabled, endpoint: webhookEndpoint.trim() });
      if (!response?.success) throw responseError(response, t);
      setWebhookStatus(response.settings?.lastDeliveryStatus || "");
      setWebhookError(response.settings?.lastDeliveryError || "");
      toast(t("settings.webhookSaved"));
    } catch (error) {
      toast(t("core.operationFailed"), errorMessage(error, t));
    } finally {
      setWebhookBusy(false);
    }
  }
  async function testWebhook() {
    setWebhookBusy(true);
    try {
      const response = await v8Api.testNotificationWebhook();
      if (!response?.success) throw responseError(response, t);
      setWebhookStatus(response.settings?.lastDeliveryStatus || "success");
      setWebhookError(response.settings?.lastDeliveryError || "");
      toast(t("settings.webhookTestSuccess"));
    } catch (error) {
      setWebhookStatus("failed");
      setWebhookError(errorMessage(error, t));
      toast(t("settings.webhookTestFailed"), errorMessage(error, t));
    } finally {
      setWebhookBusy(false);
    }
  }
  return (
    <div className="space-y-6">
      <PageHeader
        title={currentSection === "account" ? tx("我的账号", "My account") : currentSection === "system" ? tx("系统", "System") : currentSection === "terminal" ? tx("终端", "Terminal") : t(`settings.sections.${currentSection}`)}
        description={currentSection === "account" ? tx("个人资料、密码、两步验证和登录设备。", "Profile, password, two-factor authentication and signed-in devices.") : currentSection === "terminal" ? tx("Web 终端的字体、配色、光标、滚动缓冲和复制粘贴行为。", "Font, colours, cursor, scrollback and copy/paste of the web terminal.") : currentSection === "system" ? tx("对外地址、Relay、端口映射范围、更新检查和配置导入导出。", "Public address, Relay, port-mapping range, update check and configuration import/export.") : t(`settings.sectionDescriptions.${currentSection}`)}
        actions={
          ["general", "runtime", "agent"].includes(currentSection) && <Button onClick={save} disabled={settings.loading || !settings.data || !settingsDirty || savingSettings}>
            <CheckCircle2 className="h-4 w-4" />
            {t("core.save")}
          </Button>
        }
      />
      <nav aria-label={t("settings.navigation")} className="flex flex-wrap gap-2 rounded-xl border bg-card p-2">
        {settingsSections.map((item) => (
          <a key={item.key} href={appPath(`/settings/${item.key}`)} className={`rounded-lg px-3 py-2 text-sm ${currentSection === item.key ? "bg-accent font-medium text-accent-foreground" : "text-muted-foreground hover:bg-muted"}`}>
            {item.label}
          </a>
        ))}
      </nav>
      {settings.error && currentSection !== "account" && currentSection !== "security" && <ErrorCard error={settings.error} />}
      {currentSection === "account" && <AccountSection />}
      {currentSection === "general" && <Card>
        <CardHeader>
          <CardTitle>{t("settings.generalSettings")}</CardTitle>
          <CardDescription>{t("settings.generalSettingsDescription")}</CardDescription>
        </CardHeader>
        <CardContent className="grid gap-4 md:grid-cols-2">
          {visibleFields.map((field) => (
            <SettingsField key={field.key} field={field} value={value} onChange={setValue} />
          ))}
          <div className="md:col-span-2">{settingsSaveBar}</div>
        </CardContent>
      </Card>}
      {currentSection === "general" && <GeneralPreferences />}
      {currentSection === "terminal" && <TerminalPreferences />}
      {currentSection === "appearance" && <Card>
        <CardHeader>
          <CardTitle>{t("settings.appearanceSettings")}</CardTitle>
          <CardDescription>{t("settings.appearanceSettingsDescription")}</CardDescription>
        </CardHeader>
        <CardContent className="grid gap-4 md:grid-cols-2">
          <Field label={t("core.themeMode")}><Select
              value={modeDraft}
              onChange={(event) => setModeDraft(event.target.value as ThemeMode)}
              className="h-10"
            >
              <option value="system">{t("core.themeSystem")}</option>
              <option value="light">{t("core.themeLight")}</option>
              <option value="dark">{t("core.themeDark")}</option>
            </Select></Field>
          <Field label={t("core.interfaceLanguage")}><Select
              value={languageDraft}
              onChange={(event) =>
                setLanguageDraft(event.target.value as "zh-CN" | "en-US")
              }
              className="h-10"
            >
              <option value="zh-CN">{t("core.languageZh")}</option>
              <option value="en-US">{t("core.languageEn")}</option>
            </Select></Field>
          <div className="md:col-span-2">
            <SaveBar
              dirty={modeDraft !== mode || languageDraft !== language}
              onSave={() => { if (modeDraft !== mode) setMode(modeDraft); if (languageDraft !== language) { announceSaved.current = true; setLanguage(languageDraft); } else toast(t("core.saveSuccess")); }}
              onReset={() => { setModeDraft(mode); setLanguageDraft(language); }}
            />
          </div>
        </CardContent>
      </Card>}
      {currentSection === "appearance" && <AppearancePreferences />}
      {currentSection === "appearance" && <ThemePicker isAdmin={isAdmin} />}
      {currentSection === "members" && <Card>
        <CardHeader>
          <CardTitle>{t("settings.sections.members")}</CardTitle>
          <CardDescription>{t("settings.sectionDescriptions.members")}</CardDescription>
        </CardHeader>
        <CardContent>
          <a className="inline-flex h-10 items-center rounded-md bg-primary px-4 text-sm font-medium text-primary-foreground" href={appPath("/users")}>{t("settings.openMembers")}</a>
        </CardContent>
      </Card>}
      {currentSection === "credentials" && <CredentialsCard />}
      {currentSection === "notifications" && <Card>
        <CardHeader>
          <CardTitle>{t("settings.sections.notifications")}</CardTitle>
          <CardDescription>{t("settings.sectionDescriptions.notifications")}</CardDescription>
        </CardHeader>
        <CardContent className="space-y-5">
          <div className="flex flex-wrap gap-2">
            <a className="inline-flex h-10 items-center rounded-md bg-primary px-4 text-sm font-medium text-primary-foreground" href={appPath("/notifications")}>{t("settings.openNotifications")}</a>
          </div>
          <NotificationPreferences />
          {isAdmin && <div className="space-y-4 rounded-lg border p-4">
            <div>
              <h3 className="font-medium">{t("settings.webhookTitle")}</h3>
              <p className="mt-1 text-sm text-muted-foreground">{t("settings.webhookDescription")}</p>
            </div>
            {webhookLoading && <p role="status" className="text-xs text-muted-foreground">{t("settings.webhookLoading")}</p>}
            {!webhookLoading && !webhookLoaded && webhookError && <p role="alert" className="text-sm text-destructive">{t("settings.webhookLoadFailed")}: {webhookError}</p>}
            <label className="flex items-center gap-2 text-sm">
              <Checkbox checked={webhookEnabled} disabled={!webhookLoaded || webhookLoading || webhookBusy} onChange={(event) => setWebhookEnabled(event.target.checked)} />
              <span>{t("settings.webhookEnabled")}</span>
            </label>
            <Field label={t("settings.webhookEndpoint")}><Input type="url" inputMode="url" autoComplete="off" value={webhookEndpoint} disabled={!webhookLoaded || webhookLoading || webhookBusy} onChange={(event) => setWebhookEndpoint(event.target.value)} placeholder="http://127.0.0.1:9009/events" className="h-10 font-mono" /></Field>
            <div className="flex flex-wrap gap-2">
              <Button onClick={() => void saveWebhook()} disabled={!webhookLoaded || webhookLoading || webhookBusy || (webhookEnabled && !webhookEndpoint.trim())}>{webhookBusy ? <Loader2 className="h-4 w-4 animate-spin" /> : <CheckCircle2 className="h-4 w-4" />}{t("core.save")}</Button>
              <Button variant="outline" onClick={() => void testWebhook()} disabled={!webhookLoaded || webhookLoading || webhookBusy || !webhookEnabled}>{webhookBusy ? <Loader2 className="h-4 w-4 animate-spin" /> : <RefreshCw className="h-4 w-4" />}{t("settings.webhookSendTest")}</Button>
            </div>
            {(webhookStatus || webhookError) && <p role="status" className={`text-sm ${webhookStatus === "failed" ? "text-destructive" : "text-muted-foreground"}`}>
              {webhookStatus === "failed" ? t("settings.webhookDeliveryFailed") : <>{t("settings.webhookLastStatus")} <code>{webhookStatus}</code></>}
              {webhookError && <span className="ml-2">{webhookError}</span>}
            </p>}
          </div>}
          {isAdmin && <ChannelsSection />}
        </CardContent>
      </Card>}
      {currentSection === "security" && isAdmin && <LoginPageSettings />}
      {currentSection === "security" && <SessionPreferences />}
      {currentSection === "security" && (isAdmin ? <SecuritySection /> : <Card>
        <CardHeader>
          <CardTitle>{t("settings.sections.security")}</CardTitle>
          <CardDescription>{tx("面板的密码策略和登录保护由管理员设置。你可以在「我的账号」中修改密码、开启两步验证和管理登录设备。", "Administrators set the password and sign-in policy. Change your password, enable two-factor authentication and manage devices under My account.")}</CardDescription>
        </CardHeader>
        <CardContent><a className="inline-flex h-10 items-center rounded-md bg-primary px-4 text-sm font-medium text-primary-foreground" href={appPath("/settings/account")}>{tx("前往我的账号", "Open My account")}</a></CardContent>
      </Card>)}
      {currentSection === "advanced" && isAdmin && <Card>
        <CardHeader>
          <CardTitle>{t("settings.sections.advanced")}</CardTitle>
          <CardDescription>{t("settings.sectionDescriptions.advanced")}</CardDescription>
        </CardHeader>
        <CardContent className="flex flex-wrap gap-2">
          {panelModules.mcp && <a className="inline-flex h-10 items-center rounded-md border px-4 text-sm font-medium hover:bg-muted" href={appPath("/mcp")}>{t("settings.openMcp")}</a>}
          <a className="inline-flex h-10 items-center rounded-md border px-4 text-sm font-medium hover:bg-muted" href={appPath("/settings/runtime")}>{t("settings.openRuntime")}</a>
          <a className="inline-flex h-10 items-center rounded-md border px-4 text-sm font-medium hover:bg-muted" href={appPath("/settings/agent")}>{t("settings.openConnectionDetails")}</a>
        </CardContent>
      </Card>}
      {currentSection === "advanced" && isAdmin && <ModuleSettings />}
      {currentSection === "about" && <Card>
        <CardHeader>
          <CardTitle>{t("settings.sections.about")}</CardTitle>
          <CardDescription>{t("settings.sectionDescriptions.about")}</CardDescription>
        </CardHeader>
        <CardContent className="grid gap-3 sm:grid-cols-2">
          <SettingsInfoItem label={t("settings.productName")} value="Server Panel" />
          <SettingsInfoItem label={t("settings.version")} value={runtime.data?.productVersion || runtime.data?.version || "—"} />
          <SettingsInfoItem label={t("aboutVersion.build")} value={runtime.data?.version || "—"} mono />
          <SettingsInfoItem label={t("settings.commit")} value={(runtime.data?.commit || "—").slice(0, 12)} mono />
          <SettingsInfoItem label={t("settings.runtimeStatus")} value={runtimeStatusLabel} />
          <SettingsInfoItem label={tx("当前用户", "Signed in as")} value={`${agentContext.session?.username || "—"}`} />
          <SettingsInfoItem label={tx("界面语言", "Language")} value={language === "en-US" ? "English" : tx("中文", "Chinese")} />
          <p className="text-sm text-muted-foreground sm:col-span-2">{t("aboutVersion.hint")}</p>
        </CardContent>
      </Card>}
      {currentSection === "runtime" && <>
      <Card>
        <CardHeader>
          <CardTitle>{t("settings.runtimeTitle")}</CardTitle>
          <CardDescription>{t("settings.runtimeDescription")}</CardDescription>
        </CardHeader>
        <CardContent className="grid gap-3 sm:grid-cols-2 lg:grid-cols-3">
          <SettingsInfoItem label={t("settings.version")} value={runtime.data?.version || "—"} />
          <SettingsInfoItem label={t("settings.commit")} value={runtime.data?.commit || "—"} mono />
          <SettingsInfoItem label={t("settings.frontendHash")} value={runtime.data?.builtFrontendHash || runtime.data?.frontendHash || "—"} mono />
          <SettingsInfoItem label={t("settings.contractHash")} value={runtimeState?.backendHash || runtime.data?.apiContractHash || "—"} mono />
          <SettingsInfoItem label={t("settings.runtimeStatus")} value={runtimeStatusLabel} />
        </CardContent>
      </Card>
      <Card>
        <CardHeader>
          <CardTitle>{t("settings.capabilityGroups")}</CardTitle>
          <CardDescription>{t("core.runtimeCapabilitiesDescription")}</CardDescription>
        </CardHeader>
        <CardContent>
          {features.loading ? (
            <Loading />
          ) : features.error ? (
            <ErrorCard error={features.error} />
          ) : (
            <div className="space-y-6">
              {[...capabilityGroups.entries()].map(([category, entries]) => (
                <section key={category}>
                  <h2 className="mb-3 text-sm font-semibold">{capabilityCategoryLabel(category as Parameters<typeof capabilityCategoryLabel>[0], t)}</h2>
                  <div className="grid gap-3 sm:grid-cols-2 lg:grid-cols-3">
                    {entries.map(({ key, name, metadata, state }) => (
                      <div key={key} className="rounded-lg border bg-muted/20 p-3">
                        <p className="text-sm font-medium">{name}</p>
                        <p className="mt-1 text-xs text-muted-foreground">{t(metadata.description)}</p>
                        <Badge className="mt-2" variant={state === "enabled" ? "success" : state === "unavailable" ? "secondary" : "warning"}>
                          {capabilityStateLabel(state, t)}
                        </Badge>
                      </div>
                    ))}
                  </div>
                </section>
              ))}
            </div>
          )}
        </CardContent>
      </Card>
      <SettingsFieldsCard fields={visibleFields} value={value} onChange={setValue} footer={settingsSaveBar} />
      </>}
      {currentSection === "agent" && <>
      <Card>
        <CardHeader>
          <CardTitle>{t("settings.agentTitle")}</CardTitle>
          <CardDescription>{t("settings.agentDescription")}</CardDescription>
        </CardHeader>
        <CardContent className="grid gap-3 sm:grid-cols-2 lg:grid-cols-3">
          <SettingsInfoItem label={t("settings.currentHost")} value={agentContext.host?.name || agentContext.host?.address || t("settings.noAgentHost")} />
          <SettingsInfoItem label={t("settings.agentStatus")} value={statusLabel(agentContext.capabilities.data?.agent?.status, t)} />
          <SettingsInfoItem label={t("settings.agentVersion")} value={agentContext.capabilities.data?.agent?.version || "—"} />
          <SettingsInfoItem label={t("settings.protocol")} value="V8" />
          <SettingsInfoItem label={t("settings.connectionInfo")} value={agentContext.host ? `${agentContext.host.address}:${agentContext.host.sshPort || 22} · ${String(agentContext.host.connectionMode || "agent")}` : t("settings.noAgentData")} mono />
          <SettingsInfoItem label={t("settings.capabilitySummary")} value={agentContext.capabilities.data?.agent?.capabilities?.length ? String(agentContext.capabilities.data.agent.capabilities.length) : "—"} />
        </CardContent>
      </Card>
      <SettingsFieldsCard fields={visibleFields} value={value} onChange={setValue} footer={settingsSaveBar} />
      </>}
      {currentSection === "ai" && <AISection isAdmin={isAdmin} />}
      {currentSection === "system" && isAdmin && <SystemSection />}
    </div>
  );
}

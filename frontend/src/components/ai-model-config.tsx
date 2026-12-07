import { useEffect, useMemo, useState } from "react";
import { CheckCircle2, Eye, EyeOff, Loader2, Plug, Plus, Trash2, XCircle } from "lucide-react";
import { providerID, providerIsEnabled, providerModel, v8Api, type V8AIProviderInput, type V8AIProviderRecord } from "@/api/v8";
import { Button } from "@/components/ui/button";
import { Dialog, DialogContent, DialogDescription, DialogHeader, DialogTitle } from "@/components/ui/dialog";
import { useToast } from "@/components/ui/toast";
import { useConfirm } from "@/components/confirm-dialog";
import { useI18n } from "@/i18n";
import "@/i18n/pages/ai-context";
import { errorMessage } from "@/errors";
import { cn } from "@/lib/utils";
import { Checkbox } from "@/components/ui/checkbox";
import { Input } from "@/components/ui/input";
import { PlainButton } from "@/components/ui/plain-button";
import "@/i18n/pages/ai-model-config";

interface Draft {
  name: string;
  baseUrl: string;
  apiKey: string;
  model: string;
}

const EMPTY: Draft = { name: "", baseUrl: "", apiKey: "", model: "" };

/** Common OpenAI-compatible endpoints; picking one fills the address. */
const PRESETS: Array<{ name: [string, string]; url: string; model: string }> = [
  { name: ["OpenAI", "OpenAI"], url: "https://api.openai.com/v1", model: "gpt-4o-mini" },
  { name: ["DeepSeek", "DeepSeek"], url: "https://api.deepseek.com/v1", model: "deepseek-chat" },
  { name: ["通义千问", "Qwen (DashScope)"], url: "https://dashscope.aliyuncs.com/compatible-mode/v1", model: "qwen-plus" },
  { name: ["智谱 GLM", "Zhipu GLM"], url: "https://open.bigmodel.cn/api/paas/v4", model: "glm-4.5" },
  { name: ["Kimi", "Kimi"], url: "https://api.moonshot.cn/v1", model: "kimi-k2-0905-preview" },
  { name: ["硅基流动", "SiliconFlow"], url: "https://api.siliconflow.cn/v1", model: "Qwen/Qwen3-8B" },
  { name: ["火山方舟", "Volcengine Ark"], url: "https://ark.cn-beijing.volces.com/api/v3", model: "doubao-seed-1-6-250615" },
  { name: ["Claude（原生接口）", "Claude (native API)"], url: "https://api.anthropic.com/v1/messages", model: "claude-sonnet-5-5" },
  { name: ["Gemini", "Gemini"], url: "https://generativelanguage.googleapis.com/v1beta/openai", model: "gemini-2.5-flash" },
];

function hostLabel(url: string) {
  try {
    return new URL(url).host;
  } catch {
    return "";
  }
}

function draftFrom(provider: V8AIProviderRecord | undefined): Draft {
  if (!provider) return EMPTY;
  return { name: String(provider.name || provider.Name || ""), baseUrl: String(provider.baseUrl || provider.BaseURL || ""), apiKey: "", model: providerModel(provider) };
}

type TestState = { kind: "idle" } | { kind: "running" } | { kind: "ok"; ms: number } | { kind: "failed"; message: string };

/** Add or edit an AI model endpoint right from the assistant. Saving makes it
 * the global default for everyone (Settings → AI used to hold this). */
/** The backup model answers when the main one fails before saying anything. */
function FallbackSection({ providers }: { providers: V8AIProviderRecord[] }) {
  const { t } = useI18n();
  const { toast } = useToast();
  const [value, setValue] = useState<{ providerId: string; model: string } | null>(null);
  const [saved, setSaved] = useState({ providerId: "", model: "" });
  const [busy, setBusy] = useState(false);
  useEffect(() => {
    v8Api.call<{ fallback?: { providerId?: string; model?: string } }>("GET", "/api/v8/ai/fallback")
      .then((response) => {
        const next = { providerId: response.fallback?.providerId || "", model: response.fallback?.model || "" };
        setValue(next);
        setSaved(next);
      })
      .catch(() => setValue({ providerId: "", model: "" }));
  }, []);
  if (!value) return null;
  const dirty = value.providerId !== saved.providerId || value.model !== saved.model;
  async function save() {
    if (!value) return;
    setBusy(true);
    try {
      const response = await v8Api.call<{ fallback?: { providerId?: string; model?: string } }>("PUT", "/api/v8/ai/fallback", { providerId: value.providerId, model: value.providerId ? value.model : "" });
      const next = { providerId: response.fallback?.providerId || "", model: response.fallback?.model || "" };
      setValue(next);
      setSaved(next);
      toast(t("aiModelConfig.backupModelSaved"));
    } catch (error) {
      toast(t("aiModelConfig.saveFailed"), errorMessage(error, t));
    } finally {
      setBusy(false);
    }
  }
  const chip = (active: boolean) => cn("inline-flex h-7 items-center rounded-md border px-2 text-xs transition-colors", active ? "border-primary/40 bg-primary/10 text-foreground" : "border-border/70 text-muted-foreground hover:text-foreground");
  return (
    <div className="space-y-2 rounded-xl border border-border/70 bg-muted/20 p-3">
      <div>
        <p className="text-sm font-medium">{t("aiModelConfig.backupModel")}</p>
        <p className="text-xs text-muted-foreground">{t("aiModelConfig.whenTheMainModel")}</p>
      </div>
      <div className="flex flex-wrap gap-1.5">
        <PlainButton type="button" className={chip(!value.providerId)} onClick={() => setValue({ providerId: "", model: "" })}>{t("aiModelConfig.none")}</PlainButton>
        {providers.map((item) => {
          const id = providerID(item);
          return <PlainButton key={id} type="button" className={chip(value.providerId === id)} onClick={() => setValue({ providerId: id, model: value.providerId === id ? value.model : "" })}>{String(item.name || id)}</PlainButton>;
        })}
      </div>
      <div className="flex gap-2">
        {value.providerId && <Input value={value.model} onChange={(event) => setValue({ ...value, model: event.target.value })} placeholder={t("aiModelConfig.modelEmptyUsesThe")} className="h-8 min-w-0 flex-1 rounded-lg border border-border/80 bg-background px-2.5 font-mono text-xs" />}
        <Button size="sm" variant="outline" className="ml-auto h-8" disabled={busy || !dirty} onClick={() => void save()}>{busy && <Loader2 className="h-3.5 w-3.5 animate-spin" />}{t("aiModelConfig.saveBackup")}</Button>
      </div>
    </div>
  );
}

export type RosterModel = { providerId: string; model: string; label?: string; enabled: boolean; testedAt?: string; testOk: boolean; testMessage?: string; latencyMs?: number; contextWindow?: number };

/** The models of one provider that chats can pick: add several (a gateway
 * serves many with one key), test each, and tick the ones to offer. */
function ModelRosterSection({ providerId, providerName, onChanged }: { providerId: string; providerName: string; onChanged: () => void }) {
  const { t } = useI18n();
  const { toast } = useToast();
  const [roster, setRoster] = useState<RosterModel[] | null>(null);
  const [available, setAvailable] = useState<string[]>([]);
  const [input, setInput] = useState("");
  const [testing, setTesting] = useState<Record<string, boolean>>({});
  useEffect(() => {
    let live = true;
    v8Api.call<{ models?: RosterModel[] }>("GET", "/api/v8/ai/models").then((response) => live && setRoster(response.models || [])).catch(() => live && setRoster([]));
    v8Api.listAIProviderModels(providerId).then((response) => live && setAvailable(((response as { models?: string[] }).models || []).filter(Boolean))).catch(() => undefined);
    return () => {
      live = false;
    };
  }, [providerId]);
  if (!roster) return null;
  const mine = roster.filter((item) => item.providerId === providerId);
  async function store(next: RosterModel[]) {
    try {
      const response = await v8Api.call<{ models?: RosterModel[] }>("PUT", "/api/v8/ai/models", { models: next });
      setRoster(response.models || next);
      onChanged();
      return response.models || next;
    } catch (error) {
      toast(t("aiModelConfig.modelListNotSaved"), errorMessage(error, t));
      return null;
    }
  }
  async function add() {
    const names = input.split(/[\s,，;；]+/).map((value) => value.trim()).filter(Boolean);
    const fresh = names.filter((name) => !mine.some((item) => item.model === name));
    if (!fresh.length) return;
    const saved = await store([...(roster || []), ...fresh.map((model) => ({ providerId, model, enabled: true, testOk: false }))]);
    setInput("");
    // New models are tested right away so the list shows whether they answer.
    let base = saved;
    if (base) for (const model of fresh) base = (await test(model, base)) || base;
  }
  async function test(model: string, base?: RosterModel[]): Promise<RosterModel[] | null> {
    setTesting((value) => ({ ...value, [model]: true }));
    const started = performance.now();
    let ok = false;
    let message = "";
    try {
      const response = await v8Api.testAIProvider(providerId, { model });
      ok = response.success === true;
      if (!ok) message = t("aiModelConfig.connectionFailed");
    } catch (error) {
      message = errorMessage(error, t);
    }
    const latency = Math.round(performance.now() - started);
    setTesting((value) => ({ ...value, [model]: false }));
    const current = base || roster || [];
    return store(current.map((item) => (item.providerId === providerId && item.model === model ? { ...item, testOk: ok, testMessage: message, latencyMs: ok ? latency : undefined, testedAt: new Date().toISOString() } : item)));
  }
  async function testAll() {
    // Each result is stored on top of the previous one.
    let base: RosterModel[] = roster || [];
    for (const item of mine) base = (await test(item.model, base)) || base;
  }
  const remove = (model: string) => void store((roster || []).filter((item) => !(item.providerId === providerId && item.model === model)));
  const toggle = (model: string) => void store((roster || []).map((item) => (item.providerId === providerId && item.model === model ? { ...item, enabled: !item.enabled } : item)));
  const setWindow = (model: string, value: string) => {
    const thousands = Number(value.trim());
    const next = value.trim() && Number.isFinite(thousands) && thousands >= 2 && thousands <= 10_000 ? Math.round(thousands * 1000) : undefined;
    const current = (roster || []).find((item) => item.providerId === providerId && item.model === model);
    if (!current || current.contextWindow === next) return;
    void store((roster || []).map((item) => (item === current ? { ...item, contextWindow: next } : item)));
  };
  const suggestions = available.filter((name) => !mine.some((item) => item.model === name));
  return (
    <div className="space-y-2 rounded-xl border border-border/70 p-3">
      <div className="flex items-start gap-2">
        <div className="min-w-0 flex-1">
          <p className="text-sm font-medium">{t("aiModelConfig.modelsOf", { name: providerName })}</p>
          <p className="text-xs text-muted-foreground">{t("aiModelConfig.addSeveralModelsTo")}</p>
        </div>
        {mine.length > 1 && <Button size="sm" variant="outline" className="h-7 shrink-0 text-xs" disabled={Object.values(testing).some(Boolean)} onClick={() => void testAll()}><Plug className="h-3.5 w-3.5" />{t("aiModelConfig.testAll")}</Button>}
      </div>
      {mine.length > 0 && (
        <ul className="divide-y divide-border/60 rounded-lg border border-border/60">
          {mine.map((item) => (
            <li key={item.model} className="flex items-center gap-2 px-2.5 py-1.5 text-xs">
              <Checkbox checked={item.enabled} onChange={() => toggle(item.model)} className="h-3.5 w-3.5 accent-[hsl(var(--primary))]" title={t("aiModelConfig.offerInChats")} aria-label={t("aiModelConfig.offerInChats")} />
              <span className="min-w-0 flex-1 truncate font-mono">{item.model}</span>
              <Input key={`${item.model}-${item.contextWindow || 0}`} type="number" min={2} max={10000} defaultValue={item.contextWindow ? String(item.contextWindow / 1000) : ""} placeholder={t("aiContext.windowAuto")} title={t("aiContext.windowTitle")} aria-label={t("aiContext.windowLabel")} onBlur={(event) => setWindow(item.model, event.target.value)} className="h-6 w-16 shrink-0 rounded border border-border/70 bg-background px-1.5 text-right font-mono text-micro tabular-nums" />
              {testing[item.model] ? (
                <span className="flex items-center gap-1 text-muted-foreground"><Loader2 className="h-3 w-3 animate-spin" />{t("aiModelConfig.testing")}</span>
              ) : item.testedAt ? (
                item.testOk ? <span className="flex items-center gap-1 text-success" title={item.testedAt}><CheckCircle2 className="h-3 w-3" />{item.latencyMs ? `${(item.latencyMs / 1000).toFixed(1)}s` : t("aiModelConfig.ok")}</span> : <span className="flex max-w-[12rem] items-center gap-1 truncate text-destructive" title={item.testMessage}><XCircle className="h-3 w-3 shrink-0" />{item.testMessage || t("aiModelConfig.failed")}</span>
              ) : <span className="text-muted-foreground">{t("aiModelConfig.untested")}</span>}
              <PlainButton type="button" className="rounded px-1.5 py-0.5 text-muted-foreground hover:bg-muted hover:text-foreground disabled:opacity-50" disabled={testing[item.model]} onClick={() => void test(item.model)}>{t("aiModelConfig.test")}</PlainButton>
              <PlainButton type="button" className="rounded p-1 text-destructive/70 hover:bg-destructive/10 hover:text-destructive" onClick={() => remove(item.model)} aria-label={t("aiModelConfig.remove")}><Trash2 className="h-3 w-3" /></PlainButton>
            </li>
          ))}
        </ul>
      )}
      <div className="flex gap-2">
        <Input list={`roster-models-${providerId}`} value={input} onChange={(event) => setInput(event.target.value)} onKeyDown={(event) => { if (event.key === "Enter") { event.preventDefault(); void add(); } }} placeholder={t("aiModelConfig.modelNamesSeparatedBy")} className="h-8 min-w-0 flex-1 rounded-lg border border-border/80 bg-background px-2.5 font-mono text-xs" />
        <datalist id={`roster-models-${providerId}`}>{suggestions.slice(0, 200).map((name) => <option key={name} value={name} />)}</datalist>
        <Button size="sm" className="h-8" disabled={!input.trim()} onClick={() => void add()}><Plus className="h-3.5 w-3.5" />{t("aiModelConfig.addAndTest")}</Button>
      </div>
      {suggestions.length > 0 && !mine.length && (
        <div className="flex flex-wrap gap-1">
          <span className="text-micro text-muted-foreground">{t("aiModelConfig.offeredHere")}</span>
          {suggestions.slice(0, 12).map((name) => <PlainButton key={name} type="button" onClick={() => setInput((value) => (value ? `${value} ${name}` : name))} className="rounded-full bg-muted px-2 py-0.5 font-mono text-micro text-muted-foreground hover:bg-primary/10 hover:text-foreground">{name}</PlainButton>)}
        </div>
      )}
    </div>
  );
}

export function AIModelConfigDialog({
  open,
  onOpenChange,
  providers,
  editableIds,
  activeProviderId,
  onSaved,
  onRosterChanged,
}: {
  open: boolean;
  onOpenChange: (open: boolean) => void;
  providers: V8AIProviderRecord[];
  /** Providers stored in the panel; environment-managed ones are read-only. */
  editableIds: Set<string>;
  activeProviderId: string;
  onSaved: (providerId: string, model: string) => void;
  /** The model list changed; the chat's picker reloads it. */
  onRosterChanged?: () => void;
}) {
  const { t, tx } = useI18n();
  const { toast } = useToast();
  const [confirm, confirmDialog] = useConfirm();
  const [selected, setSelected] = useState<string>("");
  const [draft, setDraft] = useState<Draft>(EMPTY);
  const [showKey, setShowKey] = useState(false);
  const [makeDefault, setMakeDefault] = useState(true);
  const [busy, setBusy] = useState<"" | "save" | "test" | "delete">("");
  const [test, setTest] = useState<TestState>({ kind: "idle" });
  const current = providers.find((item) => providerID(item) === selected);
  const editable = !selected || editableIds.has(selected);

  // Open on the provider the chat is using (or a blank form when none exists).
  useEffect(() => {
    if (!open) return;
    const start = providers.find((item) => providerID(item) === activeProviderId) || providers[0];
    setSelected(start ? providerID(start) : "");
    setDraft(draftFrom(start));
    setTest({ kind: "idle" });
    setShowKey(false);
    setMakeDefault(true);
    // Only when the dialog opens.
    // eslint-disable-next-line react-hooks/exhaustive-deps
  }, [open]);

  function pick(id: string) {
    setSelected(id);
    setDraft(draftFrom(providers.find((item) => providerID(item) === id)));
    setTest({ kind: "idle" });
  }

  const problem = useMemo(() => {
    if (!/^https?:\/\/[^\s/]+/i.test(draft.baseUrl.trim())) return t("aiModelConfig.enterAnAddressStarting");
    if (!selected && !draft.apiKey.trim()) return t("aiModelConfig.enterTheApiKey");
    if (!draft.model.trim()) return t("aiModelConfig.enterTheModelName");
    return "";
  }, [draft, selected, tx]);

  /** Creates or updates the provider and returns its id. */
  async function persist(): Promise<string> {
    const payload: V8AIProviderInput = {
      name: draft.name.trim() || hostLabel(draft.baseUrl.trim()) || t("aiModelConfig.aiProvider"),
      // Anthropic addresses use the native Messages API adapter.
      kind: /anthropic\.com|\/messages\/?$/i.test(draft.baseUrl.trim()) ? "anthropic" : String(current?.kind || current?.Kind || "openai") === "anthropic" ? "openai" : String(current?.kind || current?.Kind || "openai"),
      baseUrl: draft.baseUrl.trim(),
      apiKey: draft.apiKey.trim(),
      model: draft.model.trim(),
      reasoning: current?.reasoning === true,
      enabled: current ? providerIsEnabled(current) : true,
    };
    const response = selected ? await v8Api.updateAIProvider(selected, payload) : await v8Api.createAIProvider(payload);
    if (response.success !== true) throw new Error(t("aiModelConfig.saveFailed"));
    const id = providerID(response.provider) || selected;
    if (!id) throw new Error(t("aiModelConfig.saveFailed"));
    // From now on further saves update this provider instead of adding another.
    setSelected(id);
    setDraft((value) => ({ ...value, apiKey: "" }));
    return id;
  }

  async function runTest() {
    if (editable && problem) return;
    setBusy("test");
    setTest({ kind: "running" });
    const started = performance.now();
    try {
      // Testing checks what will be used, so the form is saved first.
      const id = editable ? await persist() : selected;
      const response = await v8Api.testAIProvider(id, { model: draft.model.trim() || providerModel(current) });
      if (response.success !== true) throw new Error(t("aiModelConfig.connectionFailed"));
      setTest({ kind: "ok", ms: performance.now() - started });
      onSaved(id, draft.model.trim());
    } catch (error) {
      setTest({ kind: "failed", message: errorMessage(error, t) });
    } finally {
      setBusy("");
    }
  }

  async function save() {
    if (problem) return;
    setBusy("save");
    try {
      const id = await persist();
      if (makeDefault) {
        // Keep the other AI settings (such as tool rounds) as they are.
        const existing = await v8Api.call<{ ai?: Record<string, unknown> }>("GET", "/api/v8/settings/ai").catch(() => ({ ai: {} as Record<string, unknown> }));
        await v8Api.call("PUT", "/api/v8/settings/ai", { ai: { ...(existing.ai || {}), defaultProviderId: id, defaultModel: draft.model.trim() } });
      }
      onSaved(id, draft.model.trim());
      toast(t("aiModelConfig.modelSettingsSaved"), makeDefault ? t("aiModelConfig.nowTheGlobalDefault") : undefined);
      onOpenChange(false);
    } catch (error) {
      toast(t("aiModelConfig.saveFailed"), errorMessage(error, t));
    } finally {
      setBusy("");
    }
  }

  async function remove() {
    if (!selected || !editable) return;
    if (!(await confirm(t("aiModelConfig.deleteThisProviderChats"), { title: t("aiModelConfig.deleteProvider"), confirmLabel: t("aiModelConfig.delete"), destructive: true }))) return;
    setBusy("delete");
    try {
      await v8Api.deleteAIProvider(selected);
      const next = providers.find((item) => providerID(item) !== selected);
      onSaved(next ? providerID(next) : "", next ? providerModel(next) : "");
      toast(t("aiModelConfig.deleted"));
      pick("");
    } catch (error) {
      toast(t("aiModelConfig.deleteFailed"), errorMessage(error, t));
    } finally {
      setBusy("");
    }
  }

  const field = "h-10 w-full rounded-lg border border-border/80 bg-background px-3 text-sm outline-none transition focus:border-primary/50 focus:ring-4 focus:ring-primary/10 disabled:opacity-60";
  return (
    <Dialog open={open} onOpenChange={(value) => !busy && onOpenChange(value)}>
      <DialogContent className="max-w-xl overflow-y-auto">
        {confirmDialog}
        <DialogHeader>
          <DialogTitle className="flex items-center gap-2"><Plug className="h-4 w-4 text-primary" />{t("aiModelConfig.modelSettings")}</DialogTitle>
          <DialogDescription>{t("aiModelConfig.anyOpenaiCompatibleService")}</DialogDescription>
        </DialogHeader>

        <div className="flex flex-wrap gap-1.5">
          {providers.map((item) => {
            const id = providerID(item);
            return (
              <PlainButton key={id} type="button" onClick={() => pick(id)} disabled={Boolean(busy)} className={cn("inline-flex h-8 items-center gap-1.5 rounded-lg border px-2.5 text-xs transition-colors", id === selected ? "border-primary/40 bg-primary/10 font-medium text-foreground" : "border-border/70 text-muted-foreground hover:text-foreground")}>
                <span className={cn("h-1.5 w-1.5 rounded-full", providerIsEnabled(item) ? "bg-success" : "bg-muted-foreground/40")} />
                {String(item.name || id)}
              </PlainButton>
            );
          })}
          <PlainButton type="button" onClick={() => pick("")} disabled={Boolean(busy)} className={cn("inline-flex h-8 items-center gap-1 rounded-lg border border-dashed px-2.5 text-xs transition-colors", !selected ? "border-primary/50 bg-primary/5 text-foreground" : "border-border text-muted-foreground hover:text-foreground")}>
            <Plus className="h-3.5 w-3.5" />{t("aiModelConfig.addProvider")}
          </PlainButton>
        </div>

        {!editable && <p className="rounded-lg bg-muted/60 px-3 py-2 text-xs text-muted-foreground">{t("aiModelConfig.thisProviderComesFrom")}</p>}

        {!selected && (
          <div className="flex flex-wrap gap-1.5">
            {PRESETS.map((preset) => (
              <PlainButton key={preset.url} type="button" onClick={() => setDraft((value) => ({ ...value, baseUrl: preset.url, model: value.model || preset.model, name: value.name || tx(preset.name[0], preset.name[1]) }))} className="rounded-full bg-muted px-2.5 py-1 text-micro text-muted-foreground transition-colors hover:bg-primary/10 hover:text-foreground">
                {tx(preset.name[0], preset.name[1])}
              </PlainButton>
            ))}
          </div>
        )}

        <div className="grid gap-3">
          <label className="grid gap-1.5 text-sm">
            <span className="text-muted-foreground">{t("aiModelConfig.baseUrl")}</span>
            <Input value={draft.baseUrl} disabled={!editable} onChange={(event) => setDraft({ ...draft, baseUrl: event.target.value })} placeholder="https://api.openai.com/v1" className={`w-auto ${cn(field, "font-mono")}`} />
          </label>
          <label className="grid gap-1.5 text-sm">
            <span className="text-muted-foreground">API Key</span>
            <span className="relative">
              <Input type={showKey ? "text" : "password"} autoComplete="off" value={draft.apiKey} disabled={!editable} onChange={(event) => setDraft({ ...draft, apiKey: event.target.value })} placeholder={selected ? t("aiModelConfig.savedLeaveEmptyTo") : "sk-…"} className={`w-auto ${cn(field, "pr-10 font-mono")}`} />
              <PlainButton type="button" onClick={() => setShowKey((value) => !value)} aria-label={showKey ? t("aiModelConfig.hide") : t("aiModelConfig.show")} className="absolute right-1.5 top-1.5 grid h-7 w-7 place-items-center rounded-md text-muted-foreground hover:bg-muted hover:text-foreground">{showKey ? <EyeOff className="h-3.5 w-3.5" /> : <Eye className="h-3.5 w-3.5" />}</PlainButton>
            </span>
          </label>
          <div className="grid gap-3 sm:grid-cols-2">
            <label className="grid gap-1.5 text-sm">
              <span className="text-muted-foreground">{t("aiModelConfig.model")}</span>
              <Input value={draft.model} disabled={!editable} onChange={(event) => setDraft({ ...draft, model: event.target.value })} placeholder="gpt-4o-mini" className={`w-auto ${cn(field, "font-mono")}`} />
            </label>
            <label className="grid gap-1.5 text-sm">
              <span className="text-muted-foreground">{t("aiModelConfig.displayNameOptional")}</span>
              <Input value={draft.name} disabled={!editable} onChange={(event) => setDraft({ ...draft, name: event.target.value })} placeholder={hostLabel(draft.baseUrl) || t("aiModelConfig.eGDeepseek")} className={`w-auto ${field}`} />
            </label>
          </div>
        </div>

        {test.kind !== "idle" && (
          <div role="status" className={cn("flex items-start gap-2 rounded-lg px-3 py-2 text-sm", test.kind === "ok" ? "bg-success/10 text-success" : test.kind === "failed" ? "bg-destructive/10 text-destructive" : "bg-muted/60 text-muted-foreground")}>
            {test.kind === "running" ? <Loader2 className="mt-0.5 h-4 w-4 shrink-0 animate-spin" /> : test.kind === "ok" ? <CheckCircle2 className="mt-0.5 h-4 w-4 shrink-0" /> : <XCircle className="mt-0.5 h-4 w-4 shrink-0" />}
            <span className="min-w-0 break-words">
              {test.kind === "running" ? t("aiModelConfig.contactingTheModel") : test.kind === "ok" ? t("aiModelConfig.connectedInS", { time: (test.ms / 1000).toFixed(1) }) : t("aiModelConfig.connectionFailed2", { message: test.message })}
            </span>
          </div>
        )}

        <label className="flex items-center gap-2 text-sm">
          <Checkbox checked={makeDefault} onChange={(event) => setMakeDefault(event.target.checked)} className="h-4 w-4 accent-[hsl(var(--primary))]" />
          {t("aiModelConfig.makeThisTheGlobal")}
        </label>
        {problem && editable && (draft.baseUrl || draft.apiKey || draft.model) ? <p className="text-xs text-muted-foreground">{problem}</p> : null}

        {selected && <ModelRosterSection key={selected} providerId={selected} providerName={String(current?.name || selected)} onChanged={() => onRosterChanged?.()} />}

        {providers.length > 0 && <FallbackSection providers={providers} />}

        <div className="flex flex-wrap items-center gap-2 border-t border-border/70 pt-3">
          {selected && editable && <Button variant="ghost" className="text-destructive hover:text-destructive" onClick={() => void remove()} disabled={Boolean(busy)}>{busy === "delete" ? <Loader2 className="h-4 w-4 animate-spin" /> : <Trash2 className="h-4 w-4" />}{t("aiModelConfig.delete")}</Button>}
          <div className="ml-auto flex gap-2">
            <Button variant="outline" title={editable ? t("aiModelConfig.savesTheFormFirst") : undefined} onClick={() => void runTest()} disabled={Boolean(busy) || (editable && Boolean(problem))}>{busy === "test" ? <Loader2 className="h-4 w-4 animate-spin" /> : <Plug className="h-4 w-4" />}{t("aiModelConfig.testConnection")}</Button>
            <Button onClick={() => void save()} disabled={Boolean(busy) || Boolean(problem) || !editable}>{busy === "save" && <Loader2 className="h-4 w-4 animate-spin" />}{t("aiModelConfig.save")}</Button>
          </div>
        </div>
      </DialogContent>
    </Dialog>
  );
}

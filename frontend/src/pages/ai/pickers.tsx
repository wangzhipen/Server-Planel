// The composer's pickers: mode, model and the hosts in scope.
import { useRef, useState, type ReactNode } from "react";
import { Brain, Check, ChevronDown, Globe2, Loader2, RefreshCw, Search, Server, SlidersHorizontal, Sparkles, Zap } from "lucide-react";
import { providerID, providerIsEnabled } from "@/api/v8";
import { MenuItem, MenuLabel, MenuSeparator, Popover } from "@/components/ui/popover";
import type { RosterModel } from "@/components/ai-model-config";
import { traitsFor, type ChatMode, type ModelTraits } from "@/lib/ai-chat";
import { cn } from "@/lib/utils";
import { useSlidingIndicator } from "@/lib/use-sliding-indicator";
import { Input } from "@/components/ui/input";
import { PlainButton } from "@/components/ui/plain-button";
import { type Tx } from "@/pages/ai/transcript";

/* ---------- controls ---------- */

const modeOptions: Array<{ mode: ChatMode; icon: ReactNode; zh: string; en: string; hint: [string, string] }> = [
  { mode: "fast", icon: <Zap className="h-3.5 w-3.5" />, zh: "快速", en: "Fast", hint: ["优先响应速度，支持时降低思考强度", "Prioritizes speed; lowers reasoning effort where supported"] },
  { mode: "standard", icon: <Sparkles className="h-3.5 w-3.5" />, zh: "标准", en: "Standard", hint: ["平衡速度与质量", "Balanced speed and quality"] },
  { mode: "deep", icon: <Brain className="h-3.5 w-3.5" />, zh: "深度思考", en: "Deep thinking", hint: ["先推理再回答，适合排查复杂问题", "Reasons before answering; for hard problems"] },
];

function thinkingNote(traits: ModelTraits, tx: Tx) {
  switch (traits.thinking) {
    case "always":
      return tx("此模型总是先思考，不支持快速模式", "This model always reasons; Fast mode is unavailable");
    case "toggle":
      return tx("此模型支持开关思考，深度思考时会显示思考过程", "This model can switch reasoning on; Deep thinking shows its thoughts");
    case "effort":
      return tx("此模型按推理强度工作：快速=低、标准=中、深度=高", "This model uses reasoning effort: fast=low, standard=medium, deep=high");
    default:
      return tx("此模型没有原生思考能力，深度思考通过更严格的分析提示实现", "No native reasoning; Deep thinking uses a stricter analysis prompt");
  }
}

export function ModeSwitch({ mode, traits, onChange, tx, compact }: { mode: ChatMode; traits: ModelTraits; onChange: (mode: ChatMode) => void; tx: Tx; compact?: boolean }) {
  const group = useRef<HTMLDivElement | null>(null);
  // The selected mode is one highlight that slides between the options.
  const slider = useSlidingIndicator(group, '[aria-checked="true"]', `${mode}:${compact}`);
  return (
    <div ref={group} role="radiogroup" aria-label={tx("回答模式", "Answer mode")} className="relative flex items-center rounded-lg border border-border/60 bg-muted/70 p-0.5">
      <span aria-hidden="true" className="tabs-slider rounded-md" style={slider} />
      {modeOptions.map((option) => {
        const available = traits.modes.includes(option.mode);
        const active = mode === option.mode;
        return (
          <PlainButton
            key={option.mode}
            type="button"
            role="radio"
            aria-checked={active}
            disabled={!available}
            onClick={() => onChange(option.mode)}
            title={available ? tx(option.hint[0], option.hint[1]) : thinkingNote(traits, tx)}
            className={cn("relative z-[1] inline-flex h-7 items-center gap-1 rounded-md px-2 text-xs transition-colors duration-200 disabled:cursor-not-allowed disabled:opacity-35", active ? "font-medium text-foreground" : "text-muted-foreground hover:text-foreground")}
          >
            {option.icon}
            {(!compact || active) && <span>{tx(option.zh, option.en)}</span>}
          </PlainButton>
        );
      })}
    </div>
  );
}

/** Reasoning effort refines Deep thinking, so the composer shows it with that
 * mode, and also whenever a level is set, so a chosen level is never hidden. */
export function showsReasoningEffort(mode: ChatMode, effort: string) {
  return mode === "deep" || effort !== "";
}

function traitLabel(traits: ModelTraits, tx: Tx) {
  return traits.thinking === "always" ? tx("推理", "Reasoning") : traits.thinking === "toggle" ? tx("可思考", "Thinking") : traits.thinking === "effort" ? tx("推理强度", "Effort") : "";
}

export function ModelPicker({ providers, providerId, model, models, roster = [], traits, loading, onPick, onRefresh, onConfigure, tx, disabled }: {
  providers: Array<Record<string, unknown>>;
  providerId: string;
  model: string;
  models: string[];
  /** Models an administrator added and ticked in Model settings. */
  roster?: RosterModel[];
  traits: Record<string, unknown> | undefined;
  loading: boolean;
  onPick: (providerId: string, model: string) => void;
  onRefresh: () => void;
  onConfigure?: () => void;
  tx: Tx;
  disabled?: boolean;
}) {
  const [open, setOpen] = useState(false);
  const [query, setQuery] = useState("");
  const needle = query.trim().toLowerCase();
  const visible = models.filter((value) => !needle || value.toLowerCase().includes(needle));
  const configured = roster.filter((item) => item.enabled && providers.some((entry) => providerID(entry) === item.providerId && providerIsEnabled(entry)) && (!needle || `${item.model} ${item.label || ""}`.toLowerCase().includes(needle)));
  const current = providers.find((item) => providerID(item) === providerId);
  return (
    <Popover
      open={open}
      onOpenChange={setOpen}
      side="top"
      align="start"
      className="w-80"
      trigger={
        <PlainButton type="button" disabled={disabled} onClick={() => setOpen((value) => !value)} aria-expanded={open} className="inline-flex h-8 max-w-[14rem] items-center gap-1.5 rounded-lg px-2 text-xs font-medium text-foreground transition-colors hover:bg-muted disabled:opacity-50">
          <Sparkles className="h-3.5 w-3.5 shrink-0 text-primary" />
          <span className="truncate">{model || tx("选择模型", "Choose a model")}</span>
          <ChevronDown className="h-3.5 w-3.5 shrink-0 text-muted-foreground" />
        </PlainButton>
      }
    >
      {providers.length > 1 && (
        <>
          <MenuLabel>{tx("AI 接入", "Provider")}</MenuLabel>
          <div className="flex flex-wrap gap-1 px-1.5 pb-1.5">
            {providers.map((item) => {
              const id = providerID(item);
              return (
                <PlainButton key={id} type="button" disabled={!providerIsEnabled(item)} onClick={() => onPick(id, "")} className={cn("rounded-md border px-2 py-1 text-xs disabled:opacity-40", id === providerId ? "border-primary/40 bg-primary/10 text-foreground" : "border-border/70 text-muted-foreground hover:text-foreground")}>
                  {String(item.name || id)}
                </PlainButton>
              );
            })}
          </div>
          <MenuSeparator />
        </>
      )}
      <div className="flex items-center gap-1 px-1.5 pb-1.5 pt-1">
        <label className="relative min-w-0 flex-1">
          <Search className="pointer-events-none absolute left-2 top-2 h-3.5 w-3.5 text-muted-foreground" />
          <Input autoFocus value={query} onChange={(event) => setQuery(event.target.value)} placeholder={tx("搜索 {name} 的模型", "Search {name} models", { name: String(current?.name || "") })} className="h-8 w-full rounded-md border bg-background pl-7 pr-2 text-xs" />
        </label>
        <PlainButton type="button" onClick={onRefresh} title={tx("刷新模型列表", "Refresh models")} aria-label={tx("刷新模型列表", "Refresh models")} className="grid h-8 w-8 place-items-center rounded-md text-muted-foreground hover:bg-muted hover:text-foreground">
          {loading ? <Loader2 className="h-3.5 w-3.5 animate-spin" /> : <RefreshCw className="h-3.5 w-3.5" />}
        </PlainButton>
      </div>
      <div className="max-h-80 overflow-y-auto">
        {configured.length > 0 && (
          <>
            <MenuLabel>{tx("已配置的模型", "Configured models")}</MenuLabel>
            {configured.map((item) => {
              const active = item.providerId === providerId && item.model === model;
              const owner = providers.find((entry) => providerID(entry) === item.providerId);
              return (
                <PlainButton key={item.providerId + item.model} type="button" role="menuitem" onClick={() => { onPick(item.providerId, item.model); setOpen(false); }} className={cn("flex min-h-9 w-full items-center gap-2 rounded-lg px-2.5 text-left text-sm transition-colors", active ? "bg-primary/10" : "hover:bg-muted")}>
                  <span className={cn("h-1.5 w-1.5 shrink-0 rounded-full", item.testedAt ? (item.testOk ? "bg-success" : "bg-destructive") : "bg-muted-foreground/40")} title={item.testedAt ? (item.testOk ? tx("测试通过", "Tested OK") : item.testMessage || tx("测试失败", "Test failed")) : tx("未测试", "Untested")} />
                  <span className="min-w-0 flex-1">
                    <span className="block truncate font-mono text-body-sm">{item.label || item.model}</span>
                    {providers.length > 1 && <span className="block truncate text-micro text-muted-foreground">{String(owner?.name || item.providerId)}</span>}
                  </span>
                  {active && <Check className="h-3.5 w-3.5 shrink-0 text-primary" />}
                </PlainButton>
              );
            })}
            <MenuSeparator />
            <MenuLabel>{tx("{name} 的全部模型", "All models of {name}", { name: String(current?.name || "") })}</MenuLabel>
          </>
        )}
        {!visible.length && <p className="px-2.5 py-3 text-xs text-muted-foreground">{loading ? tx("正在读取模型列表…", "Loading models…") : tx("没有匹配的模型", "No matching models")}</p>}
        {visible.map((value) => {
          const label = traitLabel(traitsFor(value, traits), tx);
          return (
            <PlainButton key={value} type="button" role="menuitem" onClick={() => { onPick(providerId, value); setOpen(false); }} className={cn("flex min-h-9 w-full items-center gap-2 rounded-lg px-2.5 text-left text-sm transition-colors", value === model ? "bg-primary/10" : "hover:bg-muted")}>
              <span className="min-w-0 flex-1 truncate font-mono text-body-sm">{value}</span>
              {label && <span className="shrink-0 rounded-full bg-muted px-1.5 py-0.5 text-micro text-muted-foreground">{label}</span>}
              {value === model && <Check className="h-3.5 w-3.5 shrink-0 text-primary" />}
            </PlainButton>
          );
        })}
      </div>
      {onConfigure && (
        <>
          <MenuSeparator />
          <MenuItem icon={<SlidersHorizontal />} onSelect={() => { setOpen(false); onConfigure(); }}>{tx("模型配置…", "Model settings…")}</MenuItem>
        </>
      )}
    </Popover>
  );
}

/** Chooses which host the conversation is about. A themed menu rather than a
 * native select, whose option list ignores the dark theme on Windows. */
export function ScopePicker({ hosts, value, onChange, disabled, compact, tx }: {
  hosts: Array<{ id: string; name?: string; address?: string }>;
  value: string;
  onChange: (hostId: string) => void;
  disabled?: boolean;
  compact?: boolean;
  tx: Tx;
}) {
  const [open, setOpen] = useState(false);
  const current = hosts.find((host) => host.id === value);
  const label = current ? current.name || current.address || current.id : tx("全部主机", "All hosts");
  const pick = (hostId: string) => {
    setOpen(false);
    onChange(hostId);
  };
  return (
    <Popover
      open={open}
      onOpenChange={setOpen}
      side="top"
      align="start"
      className="w-64"
      trigger={
        <PlainButton type="button" disabled={disabled} onClick={() => setOpen((next) => !next)} aria-expanded={open} aria-haspopup="menu" title={tx("对话范围", "Scope")} className="inline-flex h-8 min-w-0 items-center gap-1 rounded-lg px-2 text-xs text-muted-foreground transition-colors hover:bg-muted hover:text-foreground disabled:opacity-50">
          {value ? <Server className="h-3.5 w-3.5 shrink-0 text-primary" /> : <Globe2 className="h-3.5 w-3.5 shrink-0" />}
          <span className={cn("truncate", compact ? "max-w-[5rem]" : "max-w-[9rem]", value && "text-foreground")}>{label}</span>
          <ChevronDown className="h-3.5 w-3.5 shrink-0" />
        </PlainButton>
      }
    >
      <MenuLabel>{tx("对话范围", "Scope")}</MenuLabel>
      <div className="max-h-72 overflow-y-auto">
        <PlainButton type="button" role="menuitem" onClick={() => pick("")} className={cn("flex min-h-9 w-full items-center gap-2.5 rounded-lg px-2.5 text-left text-sm transition-colors", !value ? "bg-primary/10" : "hover:bg-muted")}>
          <Globe2 className="h-4 w-4 shrink-0 text-muted-foreground" />
          <span className="min-w-0 flex-1">
            <span className="block">{tx("全部主机", "All hosts")}</span>
            <span className="block text-micro text-muted-foreground">{tx("跨主机提问，AI 按需选择主机", "Ask across hosts; the AI picks hosts as needed")}</span>
          </span>
          {!value && <Check className="h-3.5 w-3.5 shrink-0 text-primary" />}
        </PlainButton>
        {hosts.map((host) => (
          <PlainButton key={host.id} type="button" role="menuitem" onClick={() => pick(host.id)} className={cn("flex min-h-9 w-full items-center gap-2.5 rounded-lg px-2.5 text-left text-sm transition-colors", host.id === value ? "bg-primary/10" : "hover:bg-muted")}>
            <Server className="h-4 w-4 shrink-0 text-muted-foreground" />
            <span className="min-w-0 flex-1">
              <span className="block truncate">{host.name || host.address || host.id}</span>
              {host.address && host.name && <span className="block truncate font-mono text-micro text-muted-foreground">{host.address}</span>}
            </span>
            {host.id === value && <Check className="h-3.5 w-3.5 shrink-0 text-primary" />}
          </PlainButton>
        ))}
      </div>
    </Popover>
  );
}

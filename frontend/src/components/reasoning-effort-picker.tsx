import { useEffect, useRef, useState } from "react";
import { Brain, Check, ChevronDown, Loader2, RefreshCw } from "lucide-react";
import { Popover } from "@/components/ui/popover";
import { v8Api } from "@/api/v8";
import { cn } from "@/lib/utils";
import { PlainButton } from "@/components/ui/plain-button";
import { useI18n } from "@/i18n";
import "@/i18n/pages/reasoning-picker";

export type ReasoningEffort = "low" | "medium" | "high" | "xhigh";
export interface ReasoningCapability { providerId: string; model: string; known: boolean; validated: boolean; supported: string[]; rejected: string[]; unknown: string[]; updatedAt?: string }
type Tx = (zh: string, en: string, values?: Record<string, string | number>) => string;
const choices: Array<[ReasoningEffort, [string, string]]> = [["low", ["低", "Low"]], ["medium", ["中", "Medium"]], ["high", ["高", "High"]], ["xhigh", ["极高", "Extra high"]]];
export function supportedReasoningEffort(value: string | undefined, report: ReasoningCapability | undefined): ReasoningEffort | "" {
  return report?.known && report.validated && choices.some(([key]) => key === value) && report.supported.includes(value || "") ? value as ReasoningEffort : "";
}
export function ReasoningEffortPicker({ providerId, model, value, capability, admin, disabled, tx, onChange, onTested }: { providerId: string; model: string; value: ReasoningEffort | ""; capability?: ReasoningCapability; admin: boolean; disabled?: boolean; tx: Tx; onChange: (value: ReasoningEffort | "") => void; onTested: () => void }) {
 const [open, setOpen] = useState(false), [testing, setTesting] = useState(false), [error, setError] = useState("");
 const { t } = useI18n();
 const controller = useRef<AbortController | null>(null);
 useEffect(() => () => { controller.current?.abort(); controller.current = null; }, []);
 const label = choices.find(([key]) => key === value);
 async function test() {
  if (testing || disabled) return;
  const abort = new AbortController(); controller.current = abort; setTesting(true); setError("");
  const timer = window.setTimeout(() => abort.abort(), 115_000);
  try { await v8Api.call("POST", `/api/v8/ai/providers/${encodeURIComponent(providerId)}/reasoning/test`, { model }, { signal: abort.signal }); if (!abort.signal.aborted) onTested(); }
  catch { if (!abort.signal.aborted) setError(tx("检测失败，请稍后重试", "Probe failed; try again later")); else if (controller.current === abort) setError(tx("检测已中断，请重试", "Probe interrupted; retry")); }
  finally { window.clearTimeout(timer); if (controller.current === abort) { controller.current = null; setTesting(false); } }
 }
 return <Popover open={open} onOpenChange={setOpen} side="top" align="start" trigger={<PlainButton type="button" aria-label={tx("推理程度", "Reasoning effort")} aria-haspopup="menu" aria-expanded={open} disabled={disabled} onClick={() => setOpen(!open)} className="inline-flex h-7 items-center gap-1 rounded-lg px-2 text-xs text-muted-foreground hover:bg-muted hover:text-foreground disabled:opacity-40"><Brain className="h-3.5 w-3.5" /><span>{tx("推理：{level}", "Effort: {level}", { level: label ? tx(label[1][0], label[1][1]) : tx("默认", "Default") })}</span><ChevronDown className="h-3 w-3" /></PlainButton>}>
  <PlainButton type="button" role="menuitemradio" aria-checked={!value} disabled={disabled || testing} onClick={() => { onChange(""); setOpen(false); }} className="flex min-h-9 w-full items-center justify-between rounded-lg px-2.5 text-left text-sm hover:bg-muted">{tx("默认（跟随模式）", "Default (follow mode)")}{!value && <Check className="h-3.5 w-3.5" />}</PlainButton>
  {admin && !capability?.validated && <p className="px-2.5 py-1.5 text-xs leading-5 text-muted-foreground">{t("reasoningPicker.untested")}</p>}
  {choices.map(([key, [zh, en]]) => { const available = capability?.validated && capability.supported.includes(key); return <PlainButton key={key} type="button" role="menuitemradio" aria-checked={value === key} disabled={!available || disabled || testing} title={!available ? tx("当前模型尚未通过此档位检测", "This level has not been verified for this model") : undefined} onClick={() => { onChange(key); setOpen(false); }} className={cn("flex min-h-9 w-full items-center justify-between rounded-lg px-2.5 text-left text-sm hover:bg-muted disabled:cursor-not-allowed disabled:opacity-35", value === key && "bg-primary/10")}><span>{tx(zh, en)}</span>{value === key && <Check className="h-3.5 w-3.5" />}</PlainButton>; })}
  {admin ? <div className="mt-1 border-t px-2.5 pt-2"><PlainButton type="button" disabled={testing || disabled} onClick={() => void test()} className="flex h-8 items-center gap-1.5 text-xs text-primary disabled:opacity-40">{testing ? <Loader2 className="h-3.5 w-3.5 animate-spin" /> : <RefreshCw className="h-3.5 w-3.5" />}{testing ? tx("检测中…", "Testing…") : tx("检测推理能力", "Test reasoning support")}</PlainButton><p className="pb-1 text-micro leading-5 text-muted-foreground">{tx("最多 5 次短请求，会产生模型用量。检测接口是否校验参数，无法验证网关内部推理。", "Up to 5 short model calls. Checks parameter validation, not the gateway's internal reasoning.")}</p></div> : !capability?.validated ? <p className="px-2.5 py-2 text-xs text-muted-foreground">{tx("请管理员检测此模型的推理能力", "Ask an administrator to test this model")}</p> : null}
  {capability?.known && !capability.validated && <p className="px-2.5 py-1 text-xs text-muted-foreground">{tx("尚未确认支持可调推理程度", "Adjustable reasoning has not been verified")}</p>}
  {error && <p role="alert" className="px-2.5 py-1 text-xs text-destructive">{error}</p>}
 </Popover>;
}

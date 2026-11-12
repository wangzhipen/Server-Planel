import { useState } from "react";
import { v8Api } from "@/api/v8";
import { Button } from "@/components/ui/button";
import { Dialog, DialogContent, DialogDescription, DialogHeader, DialogTitle } from "@/components/ui/dialog";
import { useToast } from "@/components/ui/toast";
import { useI18n } from "@/i18n";
import type { HostItem, HostPlan } from "./dashboard-host-card";
import { Input } from "@/components/ui/input";
import { Select } from "@/components/ui/select";

const GIB = 1024 ** 3;
const CYCLES = ["month", "quarter", "halfyear", "year", "2year", "3year", "5year", "once", "free"];
const CURRENCIES = ["¥", "$", "€", "£", "HK$", "JP¥"];
const inputClass = "h-9 w-full min-w-0 rounded-lg border border-input bg-background px-2.5 text-sm text-foreground outline-none focus:border-primary";

/** Whole gigabytes where they are whole, without float noise otherwise. */
export const bytesToGiB = (bytes: number | undefined) => (bytes ? String(Math.round((bytes / GIB) * 100) / 100) : "");

/** What the user typed as a size; undefined when it is not one. */
export function gibToBytes(text: string) {
  const value = text.trim();
  if (!value) return 0;
  const number = Number(value);
  return Number.isFinite(number) && number >= 0 ? Math.round(number * GIB) : undefined;
}

/** What the operator knows about a server and the panel cannot measure. */
export function HostPlanDialog({ host, onClose, onSaved }: { host: HostItem; onClose: () => void; onSaved: () => void }) {
  const { tx } = useI18n();
  const { toast } = useToast();
  const plan: HostPlan = host.plan || {};
  const [price, setPrice] = useState(plan.price ? String(plan.price) : "");
  const [currency, setCurrency] = useState(plan.currency || "¥");
  const [cycle, setCycle] = useState(plan.cycle || "month");
  const [expiresAt, setExpiresAt] = useState(plan.expiresAt || "");
  const [limit, setLimit] = useState(bytesToGiB(plan.trafficLimitBytes));
  const [resetDay, setResetDay] = useState(String(plan.trafficResetDay || 1));
  const [mode, setMode] = useState(plan.trafficMode || "both");
  const [used, setUsed] = useState("");
  const [busy, setBusy] = useState(false);
  const [problem, setProblem] = useState("");
  const cycleLabel: Record<string, string> = { month: tx("每月", "Monthly"), quarter: tx("每季", "Quarterly"), halfyear: tx("每半年", "Half-yearly"), year: tx("每年", "Yearly"), "2year": tx("每两年", "Every 2 years"), "3year": tx("每三年", "Every 3 years"), "5year": tx("每五年", "Every 5 years"), once: tx("一次性", "One-off"), free: tx("免费", "Free") };

  const save = async () => {
    const priceValue = price.trim() ? Number(price) : 0;
    const limitBytes = gibToBytes(limit);
    const usedBytes = gibToBytes(used);
    if (!Number.isFinite(priceValue) || priceValue < 0) return setProblem(tx("价格要填数字", "The price must be a number"));
    if (limitBytes === undefined) return setProblem(tx("流量限额要填数字，单位 GB", "The traffic limit must be a number of GB"));
    if (usedBytes === undefined) return setProblem(tx("已用流量要填数字，单位 GB", "Traffic used must be a number of GB"));
    setBusy(true);
    setProblem("");
    try {
      await v8Api.saveHostPlan(host.hostId, {
        price: cycle === "free" ? 0 : priceValue,
        currency,
        cycle,
        expiresAt,
        trafficLimitBytes: limitBytes,
        trafficResetDay: Math.min(31, Math.max(1, Number(resetDay) || 1)),
        trafficMode: mode,
        ...(used.trim() ? { trafficUsedBytes: usedBytes } : {}),
      });
      toast(tx("已保存", "Saved"));
      onSaved();
      onClose();
    } catch (error) {
      setProblem(error instanceof Error ? error.message : tx("保存失败", "Save failed"));
    } finally {
      setBusy(false);
    }
  };

  return (
    <Dialog open onOpenChange={(open) => !open && !busy && onClose()}>
      <DialogContent className="max-h-[90vh] max-w-md grid-cols-[minmax(0,1fr)] overflow-y-auto">
        <DialogHeader>
          <DialogTitle>{tx("到期、价格和流量", "Expiry, price and traffic")}</DialogTitle>
          <DialogDescription>{host.name || host.address}</DialogDescription>
        </DialogHeader>
        <div className="space-y-4">
          <div className="grid grid-cols-[5.5rem_minmax(0,1fr)_minmax(0,1fr)] gap-2">
            <label className="space-y-1 text-xs text-muted-foreground">{tx("币种", "Currency")}
              <Select className={inputClass} value={currency} onChange={(event) => setCurrency(event.target.value)}>
                {[...new Set([...CURRENCIES, currency])].map((item) => <option key={item} value={item}>{item}</option>)}
              </Select>
            </label>
            <label className="space-y-1 text-xs text-muted-foreground">{tx("价格", "Price")}
              <Input className={inputClass} inputMode="decimal" value={cycle === "free" ? "" : price} disabled={cycle === "free"} onChange={(event) => setPrice(event.target.value)} />
            </label>
            <label className="space-y-1 text-xs text-muted-foreground">{tx("付费周期", "Billing")}
              <Select className={inputClass} value={cycle} onChange={(event) => setCycle(event.target.value)}>
                {CYCLES.map((item) => <option key={item} value={item}>{cycleLabel[item]}</option>)}
              </Select>
            </label>
          </div>
          <label className="block space-y-1 text-xs text-muted-foreground">{tx("到期日", "Expires on")}
            <div className="flex gap-2">
              <Input type="date" className={inputClass} value={expiresAt} onChange={(event) => setExpiresAt(event.target.value)} />
              <Button type="button" variant="outline" size="sm" className="h-9 shrink-0" disabled={!expiresAt} onClick={() => setExpiresAt("")}>{tx("长期", "No expiry")}</Button>
            </div>
          </label>
          <div className="grid grid-cols-2 gap-2">
            <label className="space-y-1 text-xs text-muted-foreground">{tx("每期流量限额（GB）", "Traffic per period (GB)")}
              <Input className={inputClass} inputMode="decimal" value={limit} placeholder={tx("不填表示不限", "Empty for unlimited")} onChange={(event) => setLimit(event.target.value)} />
            </label>
            <label className="space-y-1 text-xs text-muted-foreground">{tx("每月重置日", "Resets on day")}
              <Select className={inputClass} value={resetDay} onChange={(event) => setResetDay(event.target.value)}>
                {Array.from({ length: 31 }, (_, index) => <option key={index + 1} value={index + 1}>{index + 1}</option>)}
              </Select>
            </label>
            <label className="space-y-1 text-xs text-muted-foreground">{tx("计费方式", "Counted as")}
              <Select className={inputClass} value={mode} onChange={(event) => setMode(event.target.value)}>
                <option value="both">{tx("上下行合计", "Both directions")}</option>
                <option value="out">{tx("仅上行", "Outbound only")}</option>
                <option value="max">{tx("上下行取大", "The larger direction")}</option>
              </Select>
            </label>
            <label className="space-y-1 text-xs text-muted-foreground">{tx("校正本期已用（GB）", "Correct used (GB)")}
              <Input className={inputClass} inputMode="decimal" value={used} placeholder={host.traffic ? bytesToGiB(host.traffic.usedBytes) || "0" : tx("服务商显示的数", "Provider's figure")} onChange={(event) => setUsed(event.target.value)} />
            </label>
          </div>
          <p className="text-xs text-muted-foreground">{tx("流量从面板收到这台主机的数据开始累计，重启不会清零。和服务商的数字有差距时，填一次已用量校正。", "Traffic adds up from the panel's first sample of this host and survives reboots. If it differs from your provider's figure, enter the used amount once to correct it.")}</p>
          {problem && <p role="alert" className="text-sm text-destructive">{problem}</p>}
          <div className="flex justify-end gap-2">
            <Button variant="outline" disabled={busy} onClick={onClose}>{tx("取消", "Cancel")}</Button>
            <Button disabled={busy} onClick={save}>{busy ? tx("保存中…", "Saving…") : tx("保存", "Save")}</Button>
          </div>
        </div>
      </DialogContent>
    </Dialog>
  );
}

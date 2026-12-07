import { useState } from "react";
import { v8Api } from "@/api/v8";
import { Button } from "@/components/ui/button";
import { Dialog, DialogContent, DialogDescription, DialogHeader, DialogTitle } from "@/components/ui/dialog";
import { useToast } from "@/components/ui/toast";
import { useI18n } from "@/i18n";
import type { HostItem, HostPlan } from "./dashboard-host-card";
import { Input } from "@/components/ui/input";
import { Select } from "@/components/ui/select";
import "@/i18n/pages/dashboard-host-plan";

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
  const { t } = useI18n();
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
  const cycleLabel: Record<string, string> = { month: t("dashboardHostPlan.monthly"), quarter: t("dashboardHostPlan.quarterly"), halfyear: t("dashboardHostPlan.halfYearly"), year: t("dashboardHostPlan.yearly"), "2year": t("dashboardHostPlan.every2Years"), "3year": t("dashboardHostPlan.every3Years"), "5year": t("dashboardHostPlan.every5Years"), once: t("dashboardHostPlan.oneOff"), free: t("dashboardHostPlan.free") };

  const save = async () => {
    const priceValue = price.trim() ? Number(price) : 0;
    const limitBytes = gibToBytes(limit);
    const usedBytes = gibToBytes(used);
    if (!Number.isFinite(priceValue) || priceValue < 0) return setProblem(t("dashboardHostPlan.thePriceMustBe"));
    if (limitBytes === undefined) return setProblem(t("dashboardHostPlan.theTrafficLimitMust"));
    if (usedBytes === undefined) return setProblem(t("dashboardHostPlan.trafficUsedMustBe"));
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
      toast(t("dashboardHostPlan.saved"));
      onSaved();
      onClose();
    } catch (error) {
      setProblem(error instanceof Error ? error.message : t("dashboardHostPlan.saveFailed"));
    } finally {
      setBusy(false);
    }
  };

  return (
    <Dialog open onOpenChange={(open) => !open && !busy && onClose()}>
      <DialogContent className="max-w-md grid-cols-[minmax(0,1fr)] overflow-y-auto">
        <DialogHeader>
          <DialogTitle>{t("dashboardHostPlan.expiryPriceAndTraffic")}</DialogTitle>
          <DialogDescription>{host.name || host.address}</DialogDescription>
        </DialogHeader>
        <div className="space-y-4">
          <div className="grid grid-cols-[5.5rem_minmax(0,1fr)_minmax(0,1fr)] gap-2">
            <label className="space-y-1 text-xs text-muted-foreground">{t("dashboardHostPlan.currency")}
              <Select className={inputClass} value={currency} onChange={(event) => setCurrency(event.target.value)}>
                {[...new Set([...CURRENCIES, currency])].map((item) => <option key={item} value={item}>{item}</option>)}
              </Select>
            </label>
            <label className="space-y-1 text-xs text-muted-foreground">{t("dashboardHostPlan.price")}
              <Input className={inputClass} inputMode="decimal" value={cycle === "free" ? "" : price} disabled={cycle === "free"} onChange={(event) => setPrice(event.target.value)} />
            </label>
            <label className="space-y-1 text-xs text-muted-foreground">{t("dashboardHostPlan.billing")}
              <Select className={inputClass} value={cycle} onChange={(event) => setCycle(event.target.value)}>
                {CYCLES.map((item) => <option key={item} value={item}>{cycleLabel[item]}</option>)}
              </Select>
            </label>
          </div>
          <label className="block space-y-1 text-xs text-muted-foreground">{t("dashboardHostPlan.expiresOn")}
            <div className="flex gap-2">
              <Input type="date" className={inputClass} value={expiresAt} onChange={(event) => setExpiresAt(event.target.value)} />
              <Button type="button" variant="outline" size="sm" className="h-9 shrink-0" disabled={!expiresAt} onClick={() => setExpiresAt("")}>{t("dashboardHostPlan.noExpiry")}</Button>
            </div>
          </label>
          <div className="grid grid-cols-2 gap-2">
            <label className="space-y-1 text-xs text-muted-foreground">{t("dashboardHostPlan.trafficPerPeriodGb")}
              <Input className={inputClass} inputMode="decimal" value={limit} placeholder={t("dashboardHostPlan.emptyForUnlimited")} onChange={(event) => setLimit(event.target.value)} />
            </label>
            <label className="space-y-1 text-xs text-muted-foreground">{t("dashboardHostPlan.resetsOnDay")}
              <Select className={inputClass} value={resetDay} onChange={(event) => setResetDay(event.target.value)}>
                {Array.from({ length: 31 }, (_, index) => <option key={index + 1} value={index + 1}>{index + 1}</option>)}
              </Select>
            </label>
            <label className="space-y-1 text-xs text-muted-foreground">{t("dashboardHostPlan.countedAs")}
              <Select className={inputClass} value={mode} onChange={(event) => setMode(event.target.value)}>
                <option value="both">{t("dashboardHostPlan.bothDirections")}</option>
                <option value="out">{t("dashboardHostPlan.outboundOnly")}</option>
                <option value="max">{t("dashboardHostPlan.theLargerDirection")}</option>
              </Select>
            </label>
            <label className="space-y-1 text-xs text-muted-foreground">{t("dashboardHostPlan.correctUsedGb")}
              <Input className={inputClass} inputMode="decimal" value={used} placeholder={host.traffic ? bytesToGiB(host.traffic.usedBytes) || "0" : t("dashboardHostPlan.providerSFigure")} onChange={(event) => setUsed(event.target.value)} />
            </label>
          </div>
          <p className="text-xs text-muted-foreground">{t("dashboardHostPlan.trafficAddsUpFrom")}</p>
          {problem && <p role="alert" className="text-sm text-destructive">{problem}</p>}
          <div className="flex justify-end gap-2">
            <Button variant="outline" disabled={busy} onClick={onClose}>{t("dashboardHostPlan.cancel")}</Button>
            <Button disabled={busy} onClick={save}>{busy ? t("dashboardHostPlan.saving") : t("dashboardHostPlan.save")}</Button>
          </div>
        </div>
      </DialogContent>
    </Dialog>
  );
}

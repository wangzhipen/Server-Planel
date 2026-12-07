import { useState } from "react";

import { localize } from "@/i18n";
import { cn } from "@/lib/utils";
import { Input } from "@/components/ui/input";
import { Select } from "@/components/ui/select";
import "@/i18n/pages/k8s-quantity";
import { translate } from "@/i18n";

const field = "h-9 w-full rounded-md border bg-background px-2.5 text-sm outline-none focus:ring-2 focus:ring-ring";

const units = {
  cpu: [{ id: "", zh: "核", en: "cores" }, { id: "m", zh: "m（千分之一核）", en: "m (millicores)" }],
  memory: [{ id: "Mi", zh: "MB", en: "MB" }, { id: "Gi", zh: "GB", en: "GB" }],
};

const QUANTITY = /^(\d+(?:\.\d+)?)([A-Za-z]*)$/;

/**
 * One number with a unit picker, so nobody has to know Kubernetes'
 * quantity suffixes: CPU in cores or m, memory and sizes in MB or GB (Mi and
 * Gi underneath). A value in another unit (from YAML) is kept and edited as
 * text.
 */
export function QuantityInput({ kind, value, onChange }: { kind: "cpu" | "memory"; value: string; onChange: (value: string) => void }) {
  const options = units[kind];
  const match = value.match(QUANTITY);
  const known = !value || (match && options.some((unit) => unit.id === match[2]));
  const [unit, setUnit] = useState(match && known ? match[2] : options[0].id);
  if (!known) {
    return <Input className={`w-auto ${field}`} value={value} onChange={(event) => onChange(event.target.value.trim())} />;
  }
  const number = match?.[1] ?? "";
  const current = match ? match[2] : unit;
  return (
    <div className="flex gap-1">
      <Input type="number" min={0} step="any" inputMode="decimal" className={`w-auto ${field}`} value={number}
        onChange={(event) => onChange(event.target.value ? `${event.target.value}${current}` : "")} />
      <Select className={`w-auto ${cn(field, "w-auto shrink-0 px-1.5")}`} aria-label={translate("k8sQuantity.unit")} value={current}
        onChange={(event) => { setUnit(event.target.value); onChange(number ? `${number}${event.target.value}` : ""); }}>
        {options.map((option) => <option key={option.id} value={option.id}>{localize(option.zh, option.en)}</option>)}
      </Select>
    </div>
  );
}

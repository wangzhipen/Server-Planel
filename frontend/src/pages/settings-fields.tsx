// The field and card pieces the settings sections are built from.
import type { Dispatch, ReactNode, SetStateAction } from "react";
import { Card, CardContent } from "@/components/ui/card";
import { type JsonRecord } from "@/pages/host-workspace/shared";
import { Input } from "@/components/ui/input";

type SettingsFieldDefinition = {
  key: string;
  label: string;
  type: "text" | "number";
  min?: number;
  max?: number;
  step?: number;
};

export function SettingsField({
  field,
  value,
  onChange,
}: {
  field: SettingsFieldDefinition;
  value: JsonRecord;
  onChange: Dispatch<SetStateAction<JsonRecord>>;
}) {
  return (
    <label className="space-y-1 text-sm">
      <span className="text-muted-foreground">{field.label}</span>
      <Input
        type={field.type}
        min={field.min}
        max={field.max}
        step={field.step}
        value={String(value[field.key] ?? "")}
        onChange={(event) =>
          onChange((current) => ({ ...current, [field.key]: event.target.value }))
        }
        className="h-10"
      />
    </label>
  );
}

export function SettingsFieldsCard({
  fields,
  value,
  onChange,
  footer,
}: {
  fields: readonly SettingsFieldDefinition[];
  value: JsonRecord;
  onChange: Dispatch<SetStateAction<JsonRecord>>;
  footer?: ReactNode;
}) {
  if (!fields.length) return null;
  return (
    <Card>
      <CardContent className="grid gap-4 pt-5 md:grid-cols-2">
        {fields.map((field) => (
          <SettingsField key={field.key} field={field} value={value} onChange={onChange} />
        ))}
        {footer && <div className="md:col-span-2">{footer}</div>}
      </CardContent>
    </Card>
  );
}

export function SettingsInfoItem({
  label,
  value,
  mono = false,
}: {
  label: string;
  value: string;
  mono?: boolean;
}) {
  return (
    <div className="min-w-0 rounded-lg border bg-muted/20 p-3">
      <p className="text-xs text-muted-foreground">{label}</p>
      <p className={`mt-1 break-all text-sm font-medium ${mono ? "font-mono" : ""}`}>{value}</p>
    </div>
  );
}

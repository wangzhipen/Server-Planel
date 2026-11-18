// "Add to investigation" (log audit LA4): put a timeline event, rule hit or
// log line into an investigation, a new one or one already open.
import "@/i18n/pages/audit-detect";
import { useState } from "react";
import { FolderPlus } from "lucide-react";
import { v8Api } from "@/api/v8";
import { useV8Query } from "@/hooks/use-v8-query";
import { useI18n } from "@/i18n";
import { errorMessage } from "@/errors";
import { Button } from "@/components/ui/button";
import { Dialog, DialogContent, DialogDescription, DialogHeader, DialogTitle } from "@/components/ui/dialog";
import { Field } from "@/components/ui/field";
import { Input } from "@/components/ui/input";
import { Select } from "@/components/ui/select";
import { useToast } from "@/components/ui/toast";

export type CaseItemInput = { layer: "panel" | "host" | "finding" | "log"; refId: string; hostId?: string; at: string; summary: string };
export type Investigation = { id: string; name: string; note: string; hostIds: string[]; from: string; to: string; createdBy: string; createdAt: string; updatedAt: string; closedAt?: string; itemCount: number; items?: Array<CaseItemInput & { id: string; note?: string; addedBy: string; addedAt: string }> };

/** caseRange is the hour around an event, the default range of a new investigation. */
export function caseRange(at: string) {
  const time = new Date(at).getTime();
  const base = Number.isFinite(time) ? time : Date.now();
  return { from: new Date(base - 3600e3).toISOString(), to: new Date(base + 3600e3).toISOString() };
}

export function AddToCaseButton({ item, size = "sm" }: { item: CaseItemInput; size?: "sm" | "default" }) {
  const { t } = useI18n();
  const [open, setOpen] = useState(false);
  return (
    <>
      <Button size={size} variant="outline" onClick={() => setOpen(true)}><FolderPlus className="h-3.5 w-3.5" />{t("auditDetect.addToCase")}</Button>
      {open && <AddToCaseDialog item={item} onClose={() => setOpen(false)} />}
    </>
  );
}

function AddToCaseDialog({ item, onClose }: { item: CaseItemInput; onClose: () => void }) {
  const { t } = useI18n();
  const { toast } = useToast();
  const list = useV8Query(() => v8Api.call<{ investigations: Investigation[] }>("GET", "/api/v8/audit/investigations"), []);
  const open = (list.data?.investigations || []).filter((entry) => !entry.closedAt);
  const [choice, setChoice] = useState("");
  const [name, setName] = useState("");
  const [busy, setBusy] = useState(false);
  const target = choice || (open.length ? open[0].id : "new");
  const save = async () => {
    setBusy(true);
    try {
      let id = target;
      let label = open.find((entry) => entry.id === target)?.name || "";
      if (target === "new") {
        const range = caseRange(item.at);
        const created = await v8Api.call<{ investigation: Investigation }>("POST", "/api/v8/audit/investigations", { name: name.trim(), note: "", hostIds: item.hostId ? [item.hostId] : [], ...range });
        id = created.investigation.id;
        label = created.investigation.name;
      }
      await v8Api.call("POST", `/api/v8/audit/investigations/${encodeURIComponent(id)}/items`, { items: [item] });
      toast(t("auditDetect.addedToCase", { name: label }));
      onClose();
    } catch (error) {
      toast(t("auditDetect.addToCase"), errorMessage(error, t));
    } finally {
      setBusy(false);
    }
  };
  return (
    <Dialog open onOpenChange={(value) => !value && onClose()}>
      <DialogContent className="max-w-md">
        <DialogHeader>
          <DialogTitle>{t("auditDetect.addToCase")}</DialogTitle>
          <DialogDescription className="break-words">{item.summary}</DialogDescription>
        </DialogHeader>
        <div className="space-y-3">
          <Field label={t("auditDetect.pickCase")}>
            <Select value={target} onChange={(event) => setChoice(event.target.value)}>
              {open.map((entry) => <option key={entry.id} value={entry.id}>{entry.name}</option>)}
              <option value="new">{t("auditDetect.newCase")}</option>
            </Select>
          </Field>
          {target === "new" && (
            <Field label={t("auditDetect.caseName")} required>
              <Input value={name} maxLength={120} onChange={(event) => setName(event.target.value)} />
            </Field>
          )}
        </div>
        <div className="flex justify-end gap-2">
          <Button variant="outline" onClick={onClose}>{t("common.cancel")}</Button>
          <Button loading={busy} disabled={list.loading || (target === "new" && !name.trim())} onClick={() => void save()}>{t("auditDetect.addToCase")}</Button>
        </div>
      </DialogContent>
    </Dialog>
  );
}

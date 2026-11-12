// The storage page's forms: mount, unmount, format, swap and swappiness.
import { useState, type FormEvent, type ReactNode } from "react";
import { v8Api } from "@/api/v8";
import { useI18n } from "@/i18n";
import { errorMessage } from "@/errors";
import { formatBytes } from "@/lib/formatters";
import { Alert } from "@/components/ui/alert";
import { Button } from "@/components/ui/button";
import { Dialog, DialogBody, DialogContent, DialogDescription, DialogFooter, DialogHeader, DialogTitle } from "@/components/ui/dialog";
import { Field } from "@/components/ui/field";
import { Input } from "@/components/ui/input";
import { RadioGroup } from "@/components/ui/radio-group";
import { Switch } from "@/components/ui/switch";
import type { ConfirmOptions } from "@/components/confirm-dialog";
import { storageBase, type StorageDevice, type StorageFilesystem, type StorageResult, type SwapEntry } from "@/pages/storage/types";

type Done = (message: string) => void;

/** A dialog with one form: the submit button spins and an error stays in view. */
function FormDialog({ title, description, submit, destructive, busy, error, onClose, onSubmit, children }: {
  title: string;
  description?: string;
  submit: string;
  destructive?: boolean;
  busy: boolean;
  error: string;
  onClose: () => void;
  onSubmit: () => void;
  children: ReactNode;
}) {
  const { t } = useI18n();
  const handle = (event: FormEvent) => { event.preventDefault(); onSubmit(); };
  return (
    <Dialog open onOpenChange={(open) => { if (!open && !busy) onClose(); }}>
      <DialogContent className="max-w-lg">
        <form onSubmit={handle} className="flex min-h-0 flex-col gap-4">
          <DialogHeader>
            <DialogTitle>{title}</DialogTitle>
            {description && <DialogDescription>{description}</DialogDescription>}
          </DialogHeader>
          <DialogBody className="space-y-4">
            {children}
            {error && <Alert tone="destructive">{error}</Alert>}
          </DialogBody>
          <DialogFooter>
            <Button type="button" variant="outline" onClick={onClose} disabled={busy}>{t("storage.cancel")}</Button>
            <Button type="submit" variant={destructive ? "destructive" : "default"} loading={busy}>{submit}</Button>
          </DialogFooter>
        </form>
      </DialogContent>
    </Dialog>
  );
}

/** Runs one storage change and keeps its error for the dialog. */
function useChange() {
  const { t } = useI18n();
  const [busy, setBusy] = useState(false);
  const [error, setError] = useState("");
  const run = async (method: string, path: string, body: unknown): Promise<StorageResult | null> => {
    setBusy(true);
    setError("");
    try {
      return (await v8Api.call<{ result: StorageResult }>(method, path, body)).result;
    } catch (failure) {
      setError(errorMessage(failure, t));
      return null;
    } finally {
      setBusy(false);
    }
  };
  return { busy, error, setError, run };
}

export function MountDialog({ hostId, device, onClose, onDone }: { hostId: string; device: StorageDevice; onClose: () => void; onDone: Done }) {
  const { t } = useI18n();
  const { busy, error, run } = useChange();
  const [mountpoint, setMountpoint] = useState(device.label ? `/mnt/${device.label}` : "/data");
  const [options, setOptions] = useState("defaults,nofail");
  const [persist, setPersist] = useState(true);
  const submit = async () => {
    const result = await run("POST", `${storageBase(hostId)}/mount`, { device: device.path, mountpoint: mountpoint.trim(), options: options.trim(), persist });
    if (result) { onDone(t("storage.mount.done", { device: device.path, mountpoint: mountpoint.trim() })); onClose(); }
  };
  return (
    <FormDialog title={t("storage.mount.title", { device: device.path })} description={t("storage.mount.description")} submit={t("storage.mount.submit")} busy={busy} error={error} onClose={onClose} onSubmit={() => void submit()}>
      <Field label={t("storage.mount.mountpoint")} hint={t("storage.mount.mountpointHint")} required>
        <Input value={mountpoint} onChange={(event) => setMountpoint(event.target.value)} className="font-mono" autoFocus />
      </Field>
      <Field label={t("storage.mount.options")} hint={t("storage.mount.optionsHint")}>
        <Input value={options} onChange={(event) => setOptions(event.target.value)} className="font-mono" />
      </Field>
      <SwitchRow label={t("storage.mount.persist")} hint={t("storage.mount.persistHint")} checked={persist} onChange={setPersist} />
    </FormDialog>
  );
}

export function UnmountDialog({ hostId, filesystem, onClose, onDone }: { hostId: string; filesystem: StorageFilesystem; onClose: () => void; onDone: Done }) {
  const { t } = useI18n();
  const { busy, error, run } = useChange();
  const [removeFstab, setRemoveFstab] = useState(filesystem.inFstab);
  const submit = async () => {
    const result = await run("POST", `${storageBase(hostId)}/unmount`, { mountpoint: filesystem.mountpoint, removeFstab });
    if (result) { onDone(t("storage.unmount.done", { mountpoint: filesystem.mountpoint })); onClose(); }
  };
  return (
    <FormDialog title={t("storage.unmount.title", { mountpoint: filesystem.mountpoint })} description={t("storage.unmount.description")} submit={t("storage.unmount.submit")} destructive busy={busy} error={error} onClose={onClose} onSubmit={() => void submit()}>
      {filesystem.inFstab && <SwitchRow label={t("storage.unmount.removeFstab")} hint={t("storage.unmount.removeFstabHint")} checked={removeFstab} onChange={setRemoveFstab} />}
    </FormDialog>
  );
}

export function FormatDialog({ hostId, device, tools, confirm, onClose, onDone }: {
  hostId: string;
  device: StorageDevice;
  tools: Record<string, boolean>;
  confirm: (message: string, options?: ConfirmOptions) => Promise<boolean>;
  onClose: () => void;
  onDone: Done;
}) {
  const { t } = useI18n();
  const { busy, error, setError, run } = useChange();
  const [fstype, setFstype] = useState<"ext4" | "xfs">(tools["mkfs.ext4"] || !tools["mkfs.xfs"] ? "ext4" : "xfs");
  const [label, setLabel] = useState("");
  const [mountpoint, setMountpoint] = useState("");
  const [persist, setPersist] = useState(true);
  const submit = async () => {
    if (!/^[A-Za-z0-9_-]{0,12}$/.test(label)) { setError(t("storage.format.labelHint")); return; }
    const target = mountpoint.trim();
    const consequences = [t("storage.format.consequences.erase", { device: device.path, size: formatBytes(device.size) }), t("storage.format.consequences.fstype", { fstype })];
    if (target) consequences.push(t("storage.format.consequences.mount", { mountpoint: target }));
    if (!(await confirm(t("storage.format.confirm", { device: device.path }), { requireText: device.name, consequences }))) return;
    const result = await run("POST", `${storageBase(hostId)}/format`, { device: device.path, fstype, label, confirm: device.name, mountpoint: target || undefined, persist: target ? persist : undefined });
    if (result) {
      onDone(target ? `${t("storage.format.done", { device: device.path, fstype })} · ${t("storage.mount.done", { device: device.path, mountpoint: target })}` : t("storage.format.done", { device: device.path, fstype }));
      onClose();
    }
  };
  const option = (value: "ext4" | "xfs") => ({
    value,
    label: t(`storage.format.${value}`),
    disabled: !tools[`mkfs.${value}`],
    description: tools[`mkfs.${value}`] ? undefined : t("storage.format.missingTool", { tool: `mkfs.${value}` }),
  });
  return (
    <FormDialog title={t("storage.format.title", { device: device.path })} description={t("storage.format.description")} submit={t("storage.format.submit")} destructive busy={busy} error={error} onClose={onClose} onSubmit={() => void submit()}>
      <Field label={t("storage.format.fstype")}>
        <RadioGroup label={t("storage.format.fstype")} value={fstype} onValueChange={setFstype} orientation="horizontal" options={[option("ext4"), option("xfs")]} />
      </Field>
      <Field label={t("storage.format.label")} hint={t("storage.format.labelHint")}>
        <Input value={label} onChange={(event) => setLabel(event.target.value)} maxLength={12} />
      </Field>
      <Field label={t("storage.format.mountAfter")} hint={t("storage.format.mountAfterHint")}>
        <Input value={mountpoint} onChange={(event) => setMountpoint(event.target.value)} placeholder="/data" className="font-mono" />
      </Field>
      {mountpoint.trim() && <SwitchRow label={t("storage.format.persist")} hint={t("storage.mount.persistHint")} checked={persist} onChange={setPersist} />}
    </FormDialog>
  );
}

export type SwapDialogState = { mode: "create" } | { mode: "resize"; entry: SwapEntry } | { mode: "remove"; entry: SwapEntry };

export function SwapDialog({ hostId, state, memTotal, onClose, onDone }: { hostId: string; state: SwapDialogState; memTotal: number; onClose: () => void; onDone: Done }) {
  const { t } = useI18n();
  const { busy, error, setError, run } = useChange();
  // Up to 2 GiB of memory: as much swap as memory; more: 2 GiB.
  const suggested = memTotal > 0 && memTotal <= 2 * 1024 ** 3 ? Math.max(512, Math.round(memTotal / 1024 ** 2 / 512) * 512) : 2048;
  const [path, setPath] = useState("/swapfile");
  const [size, setSize] = useState(String(state.mode === "resize" ? Math.round(state.entry.size / 1024 ** 2) : suggested));
  const [deleteFile, setDeleteFile] = useState(state.mode === "remove" && state.entry.kind === "file");
  const base = `${storageBase(hostId)}/swap`;
  const sizeValue = Number(size);
  const sizeValid = Number.isInteger(sizeValue) && sizeValue >= 64 && sizeValue <= 65536;
  const submit = async () => {
    if (state.mode !== "remove" && !sizeValid) { setError(t("storage.swapForm.sizeInvalid")); return; }
    if (state.mode === "create") {
      if (await run("POST", base, { path: path.trim(), sizeMB: sizeValue })) { onDone(t("storage.swapForm.created", { path: path.trim(), size: sizeValue })); onClose(); }
    } else if (state.mode === "resize") {
      if (await run("PUT", base, { path: state.entry.path, sizeMB: sizeValue })) { onDone(t("storage.swapForm.resized", { path: state.entry.path, size: sizeValue })); onClose(); }
    } else if (await run("POST", `${base}/remove`, { path: state.entry.path, deleteFile })) {
      onDone(t("storage.swapForm.removed", { path: state.entry.path }));
      onClose();
    }
  };
  const sizeField = (
    <Field label={t("storage.swapForm.size")} hint={t("storage.swapForm.sizeHint")} error={size && !sizeValid ? t("storage.swapForm.sizeInvalid") : undefined} required>
      <Input type="number" inputMode="numeric" min={64} max={65536} step={64} value={size} onChange={(event) => setSize(event.target.value)} autoFocus />
    </Field>
  );
  if (state.mode === "remove") {
    return (
      <FormDialog title={t("storage.swapForm.removeTitle", { path: state.entry.path })} description={t("storage.swapForm.removeDescription")} submit={t("storage.swapForm.submitRemove")} destructive busy={busy} error={error} onClose={onClose} onSubmit={() => void submit()}>
        {state.entry.kind === "file" && <SwitchRow label={t("storage.swapForm.deleteFile")} checked={deleteFile} onChange={setDeleteFile} />}
      </FormDialog>
    );
  }
  if (state.mode === "resize") {
    return (
      <FormDialog title={t("storage.swapForm.resizeTitle", { path: state.entry.path })} submit={t("storage.swapForm.submitResize")} busy={busy} error={error} onClose={onClose} onSubmit={() => void submit()}>
        {sizeField}
      </FormDialog>
    );
  }
  return (
    <FormDialog title={t("storage.swapForm.createTitle")} description={t("storage.swap.description")} submit={t("storage.swapForm.submitCreate")} busy={busy} error={error} onClose={onClose} onSubmit={() => void submit()}>
      <Field label={t("storage.swapForm.path")} hint={t("storage.swapForm.pathHint")}>
        <Input value={path} onChange={(event) => setPath(event.target.value)} className="font-mono" />
      </Field>
      {sizeField}
    </FormDialog>
  );
}

export function SwappinessForm({ hostId, current, onDone }: { hostId: string; current: number; onDone: Done }) {
  const { t } = useI18n();
  const { busy, error, setError, run } = useChange();
  const [value, setValue] = useState(String(current));
  const number = Number(value);
  const valid = value.trim() !== "" && Number.isInteger(number) && number >= 0 && number <= 100;
  const save = async (event: FormEvent) => {
    event.preventDefault();
    if (!valid) { setError(t("storage.swap.swappinessHint", { value: current })); return; }
    if (await run("PUT", `${storageBase(hostId)}/swappiness`, { value: number })) onDone(t("storage.swappinessSaved", { value: number }));
  };
  return (
    <form onSubmit={(event) => void save(event)} className="flex flex-wrap items-end gap-2">
      <Field label={t("storage.swap.swappiness")} hint={t("storage.swap.swappinessHint", { value: current })} error={error || undefined} className="w-full max-w-sm">
        <Input type="number" inputMode="numeric" min={0} max={100} value={value} onChange={(event) => setValue(event.target.value)} />
      </Field>
      <Button type="submit" variant="outline" loading={busy} disabled={!valid || number === current}>{t("storage.swap.save")}</Button>
    </form>
  );
}

function SwitchRow({ label, hint, checked, onChange }: { label: string; hint?: string; checked: boolean; onChange: (value: boolean) => void }) {
  return (
    <label className="flex items-start justify-between gap-4 rounded-lg border p-3">
      <span className="min-w-0">
        <span className="block text-sm font-medium">{label}</span>
        {hint && <span className="mt-0.5 block text-xs text-muted-foreground">{hint}</span>}
      </span>
      <Switch checked={checked} onCheckedChange={onChange} aria-label={label} />
    </label>
  );
}

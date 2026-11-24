// Creating a machine on the KVM host, step by step.
import { useState } from "react";
import { Check, Loader2, Plus, X } from "lucide-react";
import { v8Api } from "@/api/v8";
import type { V8CredentialPublic, V8VMLabCapacity, V8VMLabCreateRequest, V8VMLabImage, V8VMLabNetwork } from "@/api/generated/v8";
import { Button } from "@/components/ui/button";
import { Dialog, DialogContent, DialogDescription, DialogHeader, DialogTitle } from "@/components/ui/dialog";
import { useToast } from "@/components/ui/toast";
import { errorMessage } from "@/errors";
import { useI18n } from "@/i18n";
import { createRequestId } from "@/lib/request-id";
import { cn } from "@/lib/utils";
import { Input } from "@/components/ui/input";
import { PlainButton } from "@/components/ui/plain-button";
import { Select } from "@/components/ui/select";
import { record, requireSuccess } from "@/pages/vmlab/server/shared";

// CreateWizard: system, size, access, confirm; one request at the end.
export function CreateWizard({ images, networks, credentials, names, capacity, onOpenAccess, onClose, onCreated }: {
  images: V8VMLabImage[]; networks: V8VMLabNetwork[]; credentials: V8CredentialPublic[]; names: string[]; capacity?: V8VMLabCapacity;
  onOpenAccess: () => void; onClose: () => void; onCreated: (instanceId: string) => void;
}) {
  const { t, tx } = useI18n();
  const { toast } = useToast();
  const usableImages = images.filter((image) => image.imported);
  let suggestion = "vm-lab-1";
  for (let index = 1; names.includes(suggestion); index++) suggestion = `vm-lab-${index}`;
  const [form, setForm] = useState({ name: suggestion, imageId: usableImages[0]?.id || "", vCpu: "2", memoryGiB: "2", systemDiskGiB: "20", networkId: networks[0]?.id || "", ipv4: "", credentialId: credentials[0]?.id || "", username: "ubuntu", group: "" });
  const [dataDisks, setDataDisks] = useState<Array<{ sizeGiB: string; filesystem: "ext4" | "xfs"; mountPoint: string }>>([]);
  const [step, setStep] = useState(0);
  const [working, setWorking] = useState(false);
  const [error, setError] = useState("");
  const set = (patch: Partial<typeof form>) => setForm((current) => ({ ...current, ...patch }));
  const image = images.find((item) => item.id === form.imageId);
  const field = "h-9 w-full rounded-lg border border-input bg-background px-2.5 text-sm";
  const canNext = [
    Boolean(image?.imported),
    Number(form.vCpu) >= 1 && Number(form.memoryGiB) >= 1 && Number(form.systemDiskGiB) >= (image?.minimumDiskGb || 4) && dataDisks.every((disk) => Number(disk.sizeGiB) >= 1 && /^\/(srv|mnt)\/[A-Za-z0-9._/-]+$/.test(disk.mountPoint)),
    Boolean(form.networkId && form.credentialId && /^[A-Za-z_][A-Za-z0-9_-]{0,31}$/.test(form.username.trim())),
    /^[a-z][a-z0-9-]{1,39}$/.test(form.name.trim()) && !names.includes(form.name.trim()),
  ];
  const submit = async () => {
    setWorking(true);
    setError("");
    try {
      const payload: V8VMLabCreateRequest = {
        idempotencyKey: createRequestId(), name: form.name.trim(), imageId: form.imageId, vCpu: Number(form.vCpu), memoryBytes: Number(form.memoryGiB) * 1024 ** 3,
        systemDiskBytes: Number(form.systemDiskGiB) * 1024 ** 3, dataDisks: dataDisks.map((disk) => ({ sizeBytes: Number(disk.sizeGiB) * 1024 ** 3, filesystem: disk.filesystem, mountPoint: disk.mountPoint.trim() })),
        networkId: form.networkId, ipv4: form.ipv4.trim(), credentialId: form.credentialId, username: form.username.trim(), installAgent: false, agentAutostart: false, desktop: false,
      };
      const response = requireSuccess(await v8Api.createVMLabInstance(payload), t("vmlab.operationFailed"));
      const instanceId = String(record(response.instance).id || "");
      if (form.group.trim() && instanceId) await v8Api.setVMLabLabel(instanceId, { group: form.group.trim(), note: "" }).catch(() => undefined);
      toast(t("vmlab.createSubmitted"), form.name.trim());
      onCreated(instanceId);
    } catch (failure) {
      setError(errorMessage(failure, t));
    } finally {
      setWorking(false);
    }
  };
  const steps = [tx("系统", "System"), tx("配置", "Size"), tx("网络与登录", "Network and login"), tx("确认", "Confirm")];
  return (
    <Dialog open onOpenChange={(open) => { if (!open) onClose(); }}>
      <DialogContent className="max-w-2xl">
        <DialogHeader>
          <DialogTitle>{tx("新建服务器虚拟机", "New server machine")}</DialogTitle>
          <DialogDescription>{t("vmlab.createDescription")}</DialogDescription>
        </DialogHeader>
        <ol className="flex flex-wrap gap-1">
          {steps.map((label, index) => (
            <li key={label}><PlainButton type="button" disabled={index > step && !canNext.slice(0, index).every(Boolean)} onClick={() => setStep(index)}
              className={cn("flex items-center gap-1.5 rounded-full border px-2.5 py-1 text-xs disabled:opacity-50", index === step ? "border-primary bg-primary/10 font-medium" : "hover:bg-muted")}>
              <span className={cn("grid h-4 w-4 place-items-center rounded-full text-micro", index < step ? "bg-success text-white" : index === step ? "bg-primary text-primary-foreground" : "bg-muted")}>{index < step ? <Check className="h-3 w-3" /> : index + 1}</span>{label}
            </PlainButton></li>
          ))}
        </ol>
        <div className="min-h-[14rem] space-y-3">
          {step === 0 && (usableImages.length === 0 ? <p className="rounded-lg border border-dashed p-4 text-sm text-muted-foreground">{tx("还没有可用的镜像：先在「镜像」里下载并导入一个官方镜像。", "No image is ready: download and import an official image under Images first.")}</p> : (
            <div className="grid gap-2 sm:grid-cols-2">
              {usableImages.map((item) => (
                <PlainButton key={item.id} type="button" onClick={() => set({ imageId: item.id, systemDiskGiB: String(Math.max(Number(form.systemDiskGiB), item.minimumDiskGb)) })}
                  className={cn("rounded-xl border p-3 text-left text-sm", item.id === form.imageId ? "border-primary bg-primary/5" : "hover:bg-muted")}>
                  <span className="block font-medium">{item.distribution} {item.version}</span>
                  <span className="block text-xs text-muted-foreground">{item.architecture} · {t("vmlab.minimumDisk")} {item.minimumDiskGb} GiB</span>
                </PlainButton>
              ))}
            </div>
          ))}
          {step === 1 && (<>
            <div className="flex flex-wrap items-center gap-1.5">
              <span className="text-xs text-muted-foreground">{tx("快捷规格：", "Presets:")}</span>
              {[{ label: "1C · 2G · 20G", vCpu: "1", memoryGiB: "2", systemDiskGiB: "20" }, { label: "2C · 4G · 40G", vCpu: "2", memoryGiB: "4", systemDiskGiB: "40" }, { label: "4C · 8G · 60G", vCpu: "4", memoryGiB: "8", systemDiskGiB: "60" }].map((preset) => (
                <Button key={preset.label} type="button" size="sm" variant="outline" className="h-7 px-2 text-xs" onClick={() => set({ vCpu: preset.vCpu, memoryGiB: preset.memoryGiB, systemDiskGiB: String(Math.max(Number(preset.systemDiskGiB), image?.minimumDiskGb || 4)) })}>{preset.label}</Button>
              ))}
            </div>
            {capacity && (() => {
              const freeCpu = Math.max(0, capacity.cpuTotal - capacity.cpuHostReserve - capacity.cpuCommitted);
              const freeMemGiB = Math.max(0, Math.floor((capacity.memoryTotalBytes - capacity.memoryHostReserveBytes - capacity.memoryCommittedBytes) / 1024 ** 3));
              const freeDiskGiB = Math.max(0, Math.floor((capacity.diskTotalBytes - capacity.diskHostReserveBytes - capacity.diskCommittedBytes) / 1024 ** 3));
              const needDisk = Number(form.systemDiskGiB) + dataDisks.reduce((sum, d) => sum + Number(d.sizeGiB || 0), 0);
              const over = Number(form.vCpu) > freeCpu || Number(form.memoryGiB) > freeMemGiB || needDisk > freeDiskGiB;
              return <p className={cn("rounded-lg border px-3 py-2 text-xs", over ? "border-destructive/40 bg-destructive/5 text-destructive" : "bg-muted/30 text-muted-foreground")}>{tx("宿主机剩余可分配：{cpu} vCPU · {mem} GiB 内存 · {disk} GiB 硬盘", "Host headroom: {cpu} vCPU · {mem} GiB RAM · {disk} GiB disk", { cpu: freeCpu, mem: freeMemGiB, disk: freeDiskGiB })}{over ? tx("（当前配置超出剩余配额）", " (exceeds available quota)") : ""}</p>;
            })()}
            <div className="grid gap-3 sm:grid-cols-3">
              <label className="space-y-1 text-sm"><span className="text-muted-foreground">{t("vmlab.vcpu")}</span><Input type="number" min={1} max={64} value={form.vCpu} onChange={(event) => set({ vCpu: event.target.value })} className={`w-auto ${field}`} /></label>
              <label className="space-y-1 text-sm"><span className="text-muted-foreground">{t("vmlab.memoryGiB")}</span><Input type="number" min={1} value={form.memoryGiB} onChange={(event) => set({ memoryGiB: event.target.value })} className={`w-auto ${field}`} /></label>
              <label className="space-y-1 text-sm"><span className="text-muted-foreground">{t("vmlab.systemDiskGiB")}</span><Input type="number" min={image?.minimumDiskGb || 4} value={form.systemDiskGiB} onChange={(event) => set({ systemDiskGiB: event.target.value })} className={`w-auto ${field}`} /></label>
            </div>
            <div className="space-y-2">
              <div className="flex items-center justify-between gap-2"><span className="text-sm font-medium">{t("vmlab.dataDisks")}</span><Button type="button" size="sm" variant="outline" disabled={dataDisks.length >= 8} onClick={() => setDataDisks((current) => [...current, { sizeGiB: "10", filesystem: "ext4", mountPoint: `/srv/data${current.length ? current.length + 1 : ""}` }])}><Plus className="h-4 w-4" />{t("vmlab.addDataDisk")}</Button></div>
              {dataDisks.map((disk, index) => (
                <div key={index} className="grid gap-2 rounded-lg border p-2 sm:grid-cols-[1fr_1fr_1fr_auto]">
                  <Input type="number" min={1} max={16384} value={disk.sizeGiB} aria-label={t("vmlab.diskSizeGiB")} onChange={(event) => setDataDisks((current) => current.map((item, at) => at === index ? { ...item, sizeGiB: event.target.value } : item))} className={`w-auto ${field}`} />
                  <Select value={disk.filesystem} aria-label={t("vmlab.filesystem")} onChange={(event) => setDataDisks((current) => current.map((item, at) => at === index ? { ...item, filesystem: event.target.value as "ext4" | "xfs" } : item))} className={`w-auto ${field}`}><option value="ext4">ext4</option><option value="xfs">XFS</option></Select>
                  <Input value={disk.mountPoint} aria-label={t("vmlab.mountPoint")} onChange={(event) => setDataDisks((current) => current.map((item, at) => at === index ? { ...item, mountPoint: event.target.value } : item))} className={`w-auto ${field}`} />
                  <Button type="button" size="sm" variant="ghost" onClick={() => setDataDisks((current) => current.filter((_, at) => at !== index))}><X className="h-4 w-4" /></Button>
                </div>
              ))}
              <p className="text-xs text-muted-foreground">{t("vmlab.dataDiskNote")}</p>
            </div>
          </>)}
          {step === 2 && (<>
            <div className="grid gap-3 sm:grid-cols-2">
              <label className="space-y-1 text-sm"><span className="text-muted-foreground">{t("vmlab.network")}</span><Select value={form.networkId} onChange={(event) => set({ networkId: event.target.value })} className={`w-auto ${field}`}><option value="">{t("vmlab.selectNetwork")}</option>{networks.map((network) => <option key={network.id} value={network.id}>{network.id} · {network.cidr}</option>)}</Select></label>
              <label className="space-y-1 text-sm"><span className="text-muted-foreground">{t("vmlab.addressOptional")}</span><Input value={form.ipv4} onChange={(event) => set({ ipv4: event.target.value })} placeholder={t("vmlab.addressAutoPlaceholder")} className={`w-auto ${field}`} /></label>
              <label className="space-y-1 text-sm"><span className="text-muted-foreground">{t("vmlab.loginUsername")}</span><Input value={form.username} onChange={(event) => set({ username: event.target.value })} className={`w-auto ${field}`} /></label>
              <label className="space-y-1 text-sm"><span className="text-muted-foreground">{t("vmlab.sshKeyCredential")}</span><Select value={form.credentialId} onChange={(event) => set({ credentialId: event.target.value })} className={`w-auto ${field}`}><option value="">{t("vmlab.selectCredential")}</option>{credentials.map((credential) => <option key={credential.id} value={credential.id}>{credential.displayName}</option>)}</Select></label>
            </div>
            {(networks.length === 0 || credentials.length === 0) && <p className="text-xs text-muted-foreground">{tx("还缺网络或 SSH 密钥：", "A network or an SSH key is missing: ")}<PlainButton type="button" className="text-primary hover:underline" onClick={onOpenAccess}>{tx("去「网络与密钥」添加", "add it under Networks and keys")}</PlainButton></p>}
          </>)}
          {step === 3 && (<>
            <div className="grid gap-3 sm:grid-cols-2">
              <label className="space-y-1 text-sm"><span className="text-muted-foreground">{t("vmlab.vmName")}</span><Input value={form.name} autoFocus onChange={(event) => set({ name: event.target.value.toLowerCase() })} className={`w-auto ${field}`} />
                {!canNext[3] && <span className="block text-xs text-destructive">{names.includes(form.name.trim()) ? tx("已有同名虚拟机", "A machine with this name exists") : tx("小写字母开头，2–40 位小写字母、数字或 -", "Starts with a letter; 2–40 lowercase letters, digits or -")}</span>}</label>
              <label className="space-y-1 text-sm"><span className="text-muted-foreground">{tx("分组（可选）", "Group (optional)")}</span><Input maxLength={40} value={form.group} onChange={(event) => set({ group: event.target.value })} className={`w-auto ${field}`} /></label>
            </div>
            <dl className="grid gap-x-4 gap-y-1.5 rounded-lg border p-3 text-sm sm:grid-cols-2">
              {[
                [tx("系统", "System"), image ? `${image.distribution} ${image.version}` : "—", 0],
                [tx("配置", "Size"), `${form.vCpu} vCPU · ${form.memoryGiB} GiB · ${form.systemDiskGiB} GiB${dataDisks.length ? tx(" + {n} 块数据盘", " + {n} data disks", { n: dataDisks.length }) : ""}`, 1],
                [tx("网络", "Network"), `${form.networkId}${form.ipv4 ? ` · ${form.ipv4}` : ""}`, 2],
                [tx("登录", "Login"), form.username, 2],
              ].map(([label, value, at]) => (
                <div key={String(label)} className="flex items-baseline gap-2"><dt className="w-12 shrink-0 text-xs text-muted-foreground">{label}</dt><dd className="num min-w-0 flex-1 truncate">{value}</dd>
                  <PlainButton type="button" className="text-xs text-primary hover:underline" onClick={() => setStep(Number(at))}>{tx("修改", "Change")}</PlainButton></div>
              ))}
            </dl>
          </>)}
        </div>
        {error && <p className="rounded-lg border border-destructive/30 bg-destructive/5 p-2 text-sm text-destructive">{error}</p>}
        <div className="flex items-center justify-between gap-2">
          <Button type="button" variant="ghost" onClick={onClose}>{tx("取消", "Cancel")}</Button>
          <div className="flex gap-2">
            {step > 0 && <Button type="button" variant="outline" onClick={() => setStep(step - 1)}>{tx("上一步", "Back")}</Button>}
            {step < 3 ? <Button type="button" disabled={!canNext[step]} onClick={() => setStep(step + 1)}>{tx("下一步", "Next")}</Button>
              : <Button type="button" disabled={working || !canNext.every(Boolean)} onClick={() => void submit()}>{working && <Loader2 className="h-4 w-4 animate-spin" />}{t("vmlab.create")}</Button>}
          </div>
        </div>
      </DialogContent>
    </Dialog>
  );
}

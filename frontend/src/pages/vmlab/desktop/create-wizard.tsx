// Creating a machine, step by step.
import { useEffect, useState } from "react";
import { AlertTriangle, Layers, Check, Copy, Loader2, RefreshCw, Server } from "lucide-react";
import { Button } from "@/components/ui/button";
import { Dialog, DialogContent, DialogDescription, DialogHeader, DialogTitle } from "@/components/ui/dialog";
import { useToast } from "@/components/ui/toast";
import { useI18n, listSep } from "@/i18n";
import { cn } from "@/lib/utils";
import { gb, lab, labErrorText, type LabState, type LabTemplate } from "@/pages/vmlab-desktop-shared";
import { scriptExample } from "@/pages/vmlab-desktop-more";
import { Checkbox } from "@/components/ui/checkbox";
import { Input } from "@/components/ui/input";
import { PlainButton } from "@/components/ui/plain-button";
import { Select } from "@/components/ui/select";
import { Textarea } from "@/components/ui/textarea";
import { agentInstallCommand, memoryChoices, newPassword } from "@/pages/vmlab/desktop/shared";
import { WizardAssist, type WizardFields } from "@/components/ai-entry/wizard-assist";
import { fillVM } from "@/lib/wizard-fill";
import "@/i18n/pages/create-wizard";

const sizePresets = [
  { key: "small", cpus: 1, memoryMb: 1024, diskGb: 20, zh: "小", en: "Small" },
  { key: "standard", cpus: 2, memoryMb: 2048, diskGb: 20, zh: "标准", en: "Standard" },
  { key: "node", cpus: 2, memoryMb: 4096, diskGb: 30, zh: "集群节点", en: "Cluster node" },
] as const;

type WizardChoice = { imageId: string; cpus: number; memoryMb: number; diskGb: number; username: string; agent: boolean; labNetwork: boolean; start: boolean; autostart: boolean; group: string };

const wizardKey = "server-panel-vmlab-wizard";

// CreateWizard makes new machines in four steps: system, size, access,
// summary. It remembers the last choices, so a returning user can go
// straight to the summary.
export function CreateWizard({ state, template: initialTemplate, onClose, onCreated, onScenarios }: { state: LabState; template?: LabTemplate | null; onClose: () => void; onCreated: (firstName: string) => void; onScenarios: () => void }) {
  const { t, tx } = useI18n();
  const { toast } = useToast();
  const { engine } = state;
  const names = new Set(state.machines.map((machine) => machine.name));
  const remembered = (() => { try { return JSON.parse(window.localStorage.getItem(wizardKey) || "null") as Partial<WizardChoice> | null; } catch { return null; } })();
  const firstImage = state.images.find((image) => image.cached)?.id || state.images[0]?.id || "";
  const [choice, setChoice] = useState<WizardChoice>(() => ({
    imageId: remembered?.imageId && state.images.some((image) => image.id === remembered.imageId) ? remembered.imageId : firstImage,
    cpus: Math.min(remembered?.cpus || 2, engine.cpus), memoryMb: remembered?.memoryMb || 2048, diskGb: remembered?.diskGb || 20, username: remembered?.username || "lab",
    agent: remembered?.agent ?? true, labNetwork: remembered?.labNetwork ?? true, start: remembered?.start ?? true, autostart: remembered?.autostart ?? false, group: remembered?.group || "",
  }));
  const set = (patch: Partial<WizardChoice>) => setChoice((current) => ({ ...current, ...patch }));
  const templates = state.templates || [];
  // A template, when one is chosen, fixes the system and sets the size.
  const [templateId, setTemplateId] = useState(initialTemplate?.id || "");
  const template = templates.find((item) => item.id === templateId);
  const pickTemplate = (item: LabTemplate | null) => {
    setTemplateId(item?.id || "");
    if (item) set({ imageId: item.imageId, cpus: Math.min(item.cpus, engine.cpus), memoryMb: item.memoryMb, diskGb: item.diskGb, username: item.username });
  };
  useEffect(() => { if (initialTemplate) pickTemplate(initialTemplate); }, []); // eslint-disable-line react-hooks/exhaustive-deps
  const [script, setScript] = useState("");
  const [step, setStep] = useState(remembered && !initialTemplate ? 3 : initialTemplate ? 1 : 0);
  let suggestion = "lab-1";
  for (let index = 1; names.has(suggestion); index++) suggestion = `lab-${index}`;
  const [name, setName] = useState(suggestion);
  const [count, setCount] = useState(1);
  const [password, setPassword] = useState(newPassword);
  const [submitting, setSubmitting] = useState(false);
  const [error, setError] = useState("");
  const image = state.images.find((item) => item.id === choice.imageId);
  const maxMemory = Math.max(512, engine.memoryMb - 1024);
  const machineNames = count === 1 ? [name.trim()] : Array.from({ length: count }, (_, index) => `${name.trim()}-${index + 1}`);
  const clash = machineNames.find((item) => names.has(item));
  const nameOk = /^[a-z][a-z0-9-]{1,28}$/.test(name.trim()) && !clash;
  const memoryAfter = engine.freeMb - choice.memoryMb * count;
  const diskNeed = (image && !image.cached && !template ? image.sizeMb * 2 : 0) + 2048;
  const minDisk = Math.max(image?.minDiskGb || 4, template?.diskGb || 0);
  const preset = sizePresets.find((item) => item.cpus === choice.cpus && item.memoryMb === choice.memoryMb && item.diskGb === choice.diskGb)?.key || "custom";
  const submit = async () => {
    setSubmitting(true);
    setError("");
    try {
      for (const machineName of machineNames) {
        // An enrollment token is single-use: each machine gets its own, or
        // every machine after the first is refused (inspection V-03).
        const agentCommand = choice.agent ? await agentInstallCommand() : "";
        await lab("vms", { method: "POST", body: JSON.stringify({ name: machineName, imageId: choice.imageId, template: templateId || undefined, script: script.trim() || undefined, cpus: choice.cpus, memoryMb: choice.memoryMb, diskGb: choice.diskGb, username: choice.username.trim(), password, agentCommand, start: choice.start, labNetwork: choice.labNetwork, autostart: choice.autostart, group: choice.group.trim() }) });
      }
      try { window.localStorage.setItem(wizardKey, JSON.stringify(choice)); } catch { /* not kept */ }
      toast(t("createWizard.creating"), t("createWizard.text", { name: machineNames.join(listSep()), what: template ? t("createWizard.fromTemplate", { t: template.name }) : image?.cached ? t("createWizard.preparingTheDisk") : t("createWizard.downloadingTheImageFirst") }));
      onCreated(machineNames[0]);
    } catch (failure) {
      setError(labErrorText(failure instanceof Error ? failure.message : String(failure), tx));
    } finally {
      setSubmitting(false);
    }
  };
  const field = "h-9 w-full rounded-lg border border-input bg-background px-2.5 text-sm";
  const assist = (fields: WizardFields) => {
    const filled = fillVM(fields, state.images.map((item) => item.id), { cpus: engine.cpus, memoryMb: maxMemory });
    if (filled.imageId) pickTemplate(null);
    const { name: filledName, count: filledCount, script: filledScript, ...rest } = filled;
    set(rest);
    if (filledName) setName(filledName);
    if (filledCount) setCount(filledCount);
    if (filledScript) setScript(filledScript);
  };
  const assistHint = `Images (use the id): ${state.images.map((item) => `${item.id} = ${item.name} ${item.version}`).join("; ")}. This computer: ${engine.cpus} CPUs, ${maxMemory} MB memory free for machines. Names in use: ${[...names].slice(0, 40).join(", ") || "none"}. Linux guests only.`;
  const steps = [t("createWizard.system"), t("createWizard.size"), t("createWizard.access"), t("createWizard.confirm")];
  const canNext = [Boolean(choice.imageId), choice.cpus >= 1 && choice.diskGb >= minDisk, /^[a-z_][a-z0-9_-]{0,31}$/.test(choice.username.trim()) && choice.username.trim() !== "root" && (password === "" || password.length >= 8), nameOk];
  return (
    <Dialog open onOpenChange={(open) => { if (!open) onClose(); }}>
      <DialogContent className="max-w-2xl">
        <DialogHeader>
          <DialogTitle>{t("createWizard.newMachine")}</DialogTitle>
          <DialogDescription>{t("createWizard.runsOnThisComputer", { root: state.root, free: gb(engine.diskFreeMb) })}</DialogDescription>
        </DialogHeader>
        <WizardAssist kind="vm" hint={assistHint} onFill={assist} />
        <ol className="flex flex-wrap gap-1">
          {steps.map((label, index) => (
            <li key={label}><PlainButton type="button" disabled={index > step && !canNext.slice(0, index).every(Boolean)} onClick={() => setStep(index)}
              className={cn("flex items-center gap-1.5 rounded-full border px-2.5 py-1 text-xs disabled:opacity-50", index === step ? "border-primary bg-primary/10 font-medium" : "hover:bg-muted")}>
              <span className={cn("grid h-4 w-4 place-items-center rounded-full text-micro", index < step ? "bg-success text-white" : index === step ? "bg-primary text-primary-foreground" : "bg-muted")}>{index < step ? <Check className="h-3 w-3" /> : index + 1}</span>{label}
            </PlainButton></li>
          ))}
        </ol>

        <div className="min-h-[16rem] space-y-3">
          {step === 0 && (<>
            {(state.scenarios || []).length > 0 && (
              <PlainButton type="button" onClick={onScenarios} className="flex w-full items-center gap-2 rounded-xl border border-dashed p-3 text-left text-sm hover:bg-muted">
                <Layers className="h-4 w-4 shrink-0 text-primary" />
                <span className="min-w-0 flex-1"><span className="block font-medium">{t("createWizard.buildASetOf")}</span><span className="block text-xs text-muted-foreground">{t("createWizard.k8sHaLnmpMysql")}</span></span>
              </PlainButton>
            )}
            {templates.length > 0 && <>
              <p className="text-xs font-medium text-muted-foreground">{t("createWizard.fromATemplateSeconds")}</p>
              <div className="grid gap-2 sm:grid-cols-2">
                {templates.map((item) => (
                  <PlainButton key={item.id} type="button" onClick={() => pickTemplate(item)}
                    className={cn("rounded-xl border p-3 text-left text-sm transition-colors", item.id === templateId ? "border-primary bg-primary/5" : "hover:bg-muted")}>
                    <span className="flex items-center gap-1.5 font-medium"><Layers className="h-3.5 w-3.5 text-primary" /><span className="truncate">{item.name}</span></span>
                    <span className="block truncate text-xs text-muted-foreground">{item.image} · {item.cpus}C/{gb(item.memoryMb)} · {item.diskGb} GB{item.note ? ` · ${item.note}` : ""}</span>
                  </PlainButton>
                ))}
              </div>
              <p className="text-xs font-medium text-muted-foreground">{t("createWizard.orFromAFresh")}</p>
            </>}
            <div className="grid gap-2 sm:grid-cols-2">
              {state.images.map((item) => (
                <PlainButton key={item.id} type="button" onClick={() => { setTemplateId(""); set({ imageId: item.id, diskGb: Math.max(choice.diskGb, item.minDiskGb) }); }}
                  className={cn("rounded-xl border p-3 text-left text-sm transition-colors", item.id === choice.imageId && !templateId ? "border-primary bg-primary/5" : "hover:bg-muted")}>
                  <span className="block font-medium">{item.name} {item.version}</span>
                  <span className="block text-xs text-muted-foreground">{item.cached ? t("createWizard.downloadedReadyNow") : t("createWizard.downloadsAboutTheFirst", { s: gb(item.sizeMb) })} · {t("createWizard.defaultUser", { u: item.login })}</span>
                </PlainButton>
              ))}
            </div>
            <div className="flex flex-wrap items-center gap-2 rounded-lg bg-muted/50 px-3 py-2 text-xs">
              <Server className="h-3.5 w-3.5 text-muted-foreground" />
              <span className="text-muted-foreground">{t("createWizard.practisingK8sHighAvailability")}</span>
              <Button type="button" size="sm" variant="outline" className="ml-auto h-7" onClick={onScenarios}>{t("createWizard.openScenarios")}</Button>
            </div>
          </>)}

          {step === 1 && (<>
            <div className="grid gap-2 sm:grid-cols-4">
              {sizePresets.map((item) => (
                <PlainButton key={item.key} type="button" disabled={item.cpus > engine.cpus || item.memoryMb > maxMemory} onClick={() => set({ cpus: item.cpus, memoryMb: item.memoryMb, diskGb: Math.max(item.diskGb, minDisk) })}
                  className={cn("rounded-xl border p-3 text-left text-sm disabled:opacity-40", preset === item.key ? "border-primary bg-primary/5" : "hover:bg-muted")}>
                  <span className="block font-medium">{tx(item.zh, item.en)}</span>
                  <span className="num block text-xs text-muted-foreground [&>span]:whitespace-nowrap"><span>{item.cpus}C</span> · <span>{gb(item.memoryMb)}</span> · <span>{item.diskGb} GB</span></span>
                </PlainButton>
              ))}
              <div className={cn("rounded-xl border p-3 text-sm", preset === "custom" && "border-primary bg-primary/5")}><span className="block font-medium">{t("createWizard.custom")}</span><span className="block text-xs text-muted-foreground">{t("createWizard.changeBelow")}</span></div>
            </div>
            <div className="grid gap-3 sm:grid-cols-3">
              <label className="space-y-1 text-sm"><span className="text-muted-foreground">CPU（{t("createWizard.upTo", { n: engine.cpus })}）</span>
                <Input className={`w-auto ${field}`} type="number" min={1} max={engine.cpus} value={choice.cpus} onChange={(event) => set({ cpus: Number(event.target.value) })} /></label>
              <label className="space-y-1 text-sm"><span className="text-muted-foreground">{t("createWizard.memory")}</span>
                <Select className={`w-auto ${field}`} value={choice.memoryMb} onChange={(event) => set({ memoryMb: Number(event.target.value) })}>
                  {memoryChoices.filter((value) => value <= maxMemory).map((value) => <option key={value} value={value}>{gb(value)}</option>)}
                </Select></label>
              <label className="space-y-1 text-sm"><span className="text-muted-foreground">{t("createWizard.diskGbUsedAs")}</span>
                <Input className={`w-auto ${field}`} type="number" min={minDisk} max={2048} value={choice.diskGb} onChange={(event) => set({ diskGb: Number(event.target.value) })} /></label>
            </div>
            <div className="grid gap-2 rounded-lg border p-3 text-xs sm:grid-cols-2">
              <p className={cn(memoryAfter < 1024 ? "text-warning" : "text-muted-foreground")}>{t("createWizard.aboutOfMemoryLeft", { m: gb(Math.max(0, memoryAfter)), f: gb(engine.freeMb) })}</p>
              <p className={cn(engine.diskFreeMb && engine.diskFreeMb < diskNeed ? "text-destructive" : "text-muted-foreground")}>{t("createWizard.needsAboutOfDisk", { n: gb(diskNeed), f: gb(engine.diskFreeMb) })}</p>
            </div>
            {!engine.whpx && <p className="flex items-center gap-1.5 text-xs text-warning"><AlertTriangle className="h-3.5 w-3.5" />{t("createWizard.withoutHardwareAccelerationThe")}</p>}
          </>)}

          {step === 2 && (<>
            <label className="block space-y-1 text-sm"><span className="text-muted-foreground">{t("createWizard.userWithSudo")}</span>
              <Input className={`w-auto ${field}`} value={choice.username} onChange={(event) => set({ username: event.target.value })} /></label>
            <label className="block space-y-1 text-sm"><span className="text-muted-foreground">{t("createWizard.passwordGeneratedChangeIt")}</span>
              <span className="flex gap-1.5"><Input className={`w-auto ${cn(field, "font-mono")}`} type="text" autoComplete="off" spellCheck={false} value={password} onChange={(event) => setPassword(event.target.value)} />
                <Button type="button" variant="outline" size="icon" className="h-9 w-9 shrink-0" title={t("createWizard.copyPassword")} aria-label={t("createWizard.copyPassword")} disabled={!password} onClick={() => void navigator.clipboard.writeText(password).then(() => toast(t("createWizard.passwordCopied"), ""), () => undefined)}><Copy className="h-4 w-4" /></Button>
                <Button type="button" variant="outline" size="icon" className="h-9 w-9 shrink-0" title={t("createWizard.generateAnother")} aria-label={t("createWizard.generateAnother")} onClick={() => setPassword(newPassword())}><RefreshCw className="h-4 w-4" /></Button></span>
              {password !== "" && password.length < 8 && <span className="block text-xs text-destructive">{t("createWizard.atLeast8Characters")}</span>}</label>
            <label className="flex items-start gap-2 text-sm"><Checkbox className="mt-1" checked={choice.agent} onChange={(event) => set({ agent: event.target.checked })} />
              <span>{t("createWizard.installThePanelS")}</span></label>
            <label className="flex items-start gap-2 text-sm"><Checkbox className="mt-1" checked={choice.labNetwork} onChange={(event) => set({ labNetwork: event.target.checked })} />
              <span>{t("createWizard.joinTheLabNetwork")}</span></label>
            <label className="block space-y-1 text-sm">
              <span className="flex items-center gap-2 text-muted-foreground">{t("createWizard.firstBootScriptOptional")}
                {!script && <PlainButton type="button" className="text-xs text-primary hover:underline" onClick={() => setScript(scriptExample)}>{t("createWizard.example")}</PlainButton>}</span>
              <Textarea className="min-h-[6rem] w-full rounded-lg border border-input bg-background px-2.5 py-1.5 font-mono text-xs" spellCheck={false} maxLength={32768} value={script} onChange={(event) => setScript(event.target.value)}
                placeholder={t("createWizard.binShEG")} />
              <span className="block text-xs text-muted-foreground">{t("createWizard.runWithShWhen")}</span>
            </label>
          </>)}

          {step === 3 && (<>
            <div className="grid gap-3 sm:grid-cols-2">
              <label className="space-y-1 text-sm"><span className="text-muted-foreground">{t("createWizard.nameAlsoTheHost")}</span>
                <span className="flex gap-1.5"><Input className={`w-auto ${field}`} value={name} autoFocus onChange={(event) => setName(event.target.value.toLowerCase())} />
                  <Select className={`w-auto ${cn(field, "w-20 shrink-0")}`} value={count} onChange={(event) => setCount(Number(event.target.value))} aria-label={t("createWizard.howMany")} title={t("createWizard.howMany")}>
                    {[1, 2, 3, 4, 5].map((value) => <option key={value} value={value}>× {value}</option>)}
                  </Select></span>
                <span className={cn("block text-xs", clash || !nameOk ? "text-destructive" : "text-muted-foreground")}>{clash ? t("createWizard.aMachineNamedExists", { name: clash }) : !nameOk ? t("createWizard.startsWithALetter") : machineNames.join(listSep())}</span></label>
              <label className="space-y-1 text-sm"><span className="text-muted-foreground">{t("createWizard.groupOptional")}</span>
                <Input className={`w-auto ${field}`} maxLength={40} value={choice.group} onChange={(event) => set({ group: event.target.value })} placeholder={t("createWizard.eGK8sWeb")} /></label>
            </div>
            <dl className="grid gap-x-4 gap-y-1.5 rounded-lg border p-3 text-sm sm:grid-cols-2">
              {[
                [t("createWizard.system"), template ? t("createWizard.template", { t: template.name }) : image ? `${image.name} ${image.version}` : "—", 0],
                [t("createWizard.size"), `${choice.cpus} ${t("createWizard.vcpu")} · ${gb(choice.memoryMb)} · ${choice.diskGb} GB`, 1],
                [t("createWizard.login"), `${choice.username}${password ? t("createWizard.passwordOrKey") : t("createWizard.keyOnly")}`, 2],
                [t("createWizard.joins"), [choice.agent ? t("createWizard.thePanel") : "", choice.labNetwork ? t("createWizard.labNetwork") : "", script.trim() ? t("createWizard.script") : ""].filter(Boolean).join(" · ") || "—", 2],
              ].map(([label, value, at]) => (
                <div key={String(label)} className="flex items-baseline gap-2"><dt className="w-12 shrink-0 text-xs text-muted-foreground">{label}</dt><dd className="num min-w-0 flex-1 truncate">{value}</dd>
                  <PlainButton type="button" className="text-xs text-primary hover:underline" onClick={() => setStep(Number(at))}>{t("createWizard.change")}</PlainButton></div>
              ))}
            </dl>
            <label className="flex items-center gap-2 text-sm"><Checkbox checked={choice.start} onChange={(event) => set({ start: event.target.checked })} />{t("createWizard.startOnceCreated")}</label>
            <label className="flex items-center gap-2 text-sm"><Checkbox checked={choice.autostart} onChange={(event) => set({ autostart: event.target.checked })} />{t("createWizard.startWhenTheComputer")}</label>
            <p className="text-xs text-muted-foreground">{template || image?.cached ? t("createWizard.readyToLogIn") : t("createWizard.theImageIsDownloaded")}{!engine.whpx ? t("createWizard.withoutAccelerationTheFirst") : ""}</p>
          </>)}
        </div>

        {error && <p className="rounded-lg border border-destructive/30 bg-destructive/5 p-2 text-sm text-destructive">{error}</p>}
        <div className="flex items-center justify-between gap-2">
          <Button type="button" variant="ghost" onClick={onClose}>{t("createWizard.cancel")}</Button>
          <div className="flex gap-2">
            {step > 0 && <Button type="button" variant="outline" onClick={() => setStep(step - 1)}>{t("createWizard.back")}</Button>}
            {step < 3 ? <Button type="button" disabled={!canNext[step]} onClick={() => setStep(step + 1)}>{t("createWizard.next")}</Button>
              : <Button type="button" disabled={submitting || !canNext.every(Boolean)} onClick={() => void submit()}>{submitting && <Loader2 className="h-4 w-4 animate-spin" />}{count > 1 ? t("createWizard.create", { n: count }) : t("createWizard.create2")}</Button>}
          </div>
        </div>
      </DialogContent>
    </Dialog>
  );
}

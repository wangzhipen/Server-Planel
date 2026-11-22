// How the assistant asks before acting (DA6): approve each change, accept
// workspace edits, plan first, or run on its own. Next to the message box;
// Shift+Tab cycles. The choice is a preference of this browser or client.
// Review mode (DA7) is a switch beside the modes: file edits wait for review.
import { useState } from "react";
import { Check, ChevronDown, ClipboardList, FastForward, FilePen, ListChecks, ShieldCheck } from "lucide-react";
import { useI18n } from "@/i18n";
import "@/i18n/pages/ai-permissions";
import "@/i18n/pages/ai-review";
import { MenuLabel, MenuSeparator, Popover } from "@/components/ui/popover";
import { PlainButton } from "@/components/ui/plain-button";
import { cn } from "@/lib/utils";

export type PermissionMode = "default" | "acceptEdits" | "plan" | "auto";

export const PERMISSION_MODES: PermissionMode[] = ["default", "acceptEdits", "plan", "auto"];

/** A stored preference made usable; the old "auto" switch maps to auto mode. */
export function storedPermissionMode(prefs: { permissionMode?: unknown; autonomy?: unknown }, autoOff = false): PermissionMode {
  const raw = PERMISSION_MODES.includes(prefs.permissionMode as PermissionMode) ? (prefs.permissionMode as PermissionMode) : prefs.autonomy === "auto" ? "auto" : "default";
  return raw === "auto" && autoOff ? "default" : raw;
}

/** The modes on offer: auto only while the administrator allows it. */
export function availablePermissionModes(autoOff: boolean): PermissionMode[] {
  return autoOff ? PERMISSION_MODES.filter((mode) => mode !== "auto") : PERMISSION_MODES;
}

/** The mode Shift+Tab moves to. */
export function nextPermissionMode(mode: PermissionMode, autoOff: boolean): PermissionMode {
  const modes = availablePermissionModes(autoOff);
  const index = modes.indexOf(mode);
  return modes[(index + 1) % modes.length];
}

/** What the chat request carries for a mode. */
export function permissionPayload(mode: PermissionMode): { permissionMode?: PermissionMode; autonomy?: "auto" } {
  if (mode === "default") return {};
  return mode === "auto" ? { permissionMode: mode, autonomy: "auto" } : { permissionMode: mode };
}

const icons: Record<PermissionMode, typeof ShieldCheck> = { default: ShieldCheck, acceptEdits: FilePen, plan: ClipboardList, auto: FastForward };
const tones: Record<PermissionMode, string> = {
  default: "text-muted-foreground hover:bg-muted hover:text-foreground",
  acceptEdits: "bg-primary/10 text-primary hover:bg-primary/15",
  plan: "bg-info/10 text-info hover:bg-info/15",
  auto: "bg-warning/10 text-warning hover:bg-warning/15",
};

export function PermissionModePicker({ value, onChange, autoOff, disabled, compact, review = false, onReview }: { value: PermissionMode; onChange: (mode: PermissionMode) => void; autoOff: boolean; disabled?: boolean; compact?: boolean; review?: boolean; onReview?: () => void }) {
  const { t } = useI18n();
  const [open, setOpen] = useState(false);
  const Icon = icons[value];
  return (
    <Popover
      open={open}
      onOpenChange={setOpen}
      side="top"
      align="start"
      className="w-72"
      trigger={
        <PlainButton type="button" disabled={disabled} onClick={() => setOpen((next) => !next)} aria-expanded={open} aria-haspopup="menu" title={t("aiPermissions.modeTitle")} data-testid="permission-mode" data-mode={value} className={cn("inline-flex h-8 min-w-0 items-center gap-1 rounded-lg px-2 text-xs transition-colors disabled:opacity-50", tones[value])}>
          <Icon className="h-3.5 w-3.5 shrink-0" />
          {(!compact || value !== "default") && <span className="shrink-0">{t(`aiPermissions.modes.${value}`)}</span>}
          {review && value !== "plan" && <span data-testid="review-on" className="inline-flex shrink-0 items-center gap-0.5 rounded bg-success/15 px-1 text-micro text-success"><ListChecks className="h-3 w-3" />{!compact && t("aiReview.on")}</span>}
          <ChevronDown className="h-3.5 w-3.5 shrink-0 opacity-70" />
        </PlainButton>
      }
    >
      <MenuLabel>{t("aiPermissions.modeTitle")}</MenuLabel>
      {PERMISSION_MODES.map((mode) => {
        const ModeIcon = icons[mode];
        const off = mode === "auto" && autoOff;
        return (
          <PlainButton key={mode} type="button" role="menuitemradio" aria-checked={value === mode} disabled={off} onClick={() => { setOpen(false); onChange(mode); }} className={cn("flex min-h-10 w-full items-start gap-2.5 rounded-lg px-2.5 py-1.5 text-left text-sm transition-colors disabled:cursor-not-allowed disabled:opacity-50", value === mode ? "bg-primary/10" : "hover:bg-muted")}>
            <ModeIcon className={cn("mt-0.5 h-4 w-4 shrink-0", mode === "auto" ? "text-warning" : mode === "plan" ? "text-info" : mode === "acceptEdits" ? "text-primary" : "text-muted-foreground")} />
            <span className="min-w-0 flex-1">
              <span className="block">{t(`aiPermissions.modes.${mode}`)}</span>
              <span className="block text-micro leading-4 text-muted-foreground">{off ? t("aiPermissions.autoOff") : t(`aiPermissions.modeHints.${mode}`)}</span>
            </span>
            {value === mode && <Check className="mt-0.5 h-3.5 w-3.5 shrink-0 text-primary" />}
          </PlainButton>
        );
      })}
      {onReview && (
        <>
          <MenuSeparator />
          <PlainButton type="button" role="menuitemcheckbox" aria-checked={review} data-testid="review-toggle" onClick={onReview} className="flex min-h-10 w-full items-start gap-2.5 rounded-lg px-2.5 py-1.5 text-left text-sm transition-colors hover:bg-muted">
            <ListChecks className="mt-0.5 h-4 w-4 shrink-0 text-success" />
            <span className="min-w-0 flex-1">
              <span className="block">{t("aiReview.toggle")}</span>
              <span className="block text-micro leading-4 text-muted-foreground">{t("aiReview.toggleHint")}</span>
            </span>
            <span aria-hidden className={cn("mt-0.5 flex h-4 w-7 shrink-0 items-center rounded-full p-0.5 transition-colors", review ? "bg-success" : "bg-foreground/20")}><span className={cn("h-3 w-3 rounded-full bg-background transition-transform", review && "translate-x-3")} /></span>
          </PlainButton>
        </>
      )}
      <MenuSeparator />
      <p className="px-2 pb-1 text-micro leading-4 text-muted-foreground">{t("aiPermissions.cycleHint")}</p>
    </Popover>
  );
}

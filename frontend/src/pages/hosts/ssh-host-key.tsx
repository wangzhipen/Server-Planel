// Confirming a Direct SSH host's key on first connect: the panel shows the
// key the server presents, an admin checks its fingerprint on the server and
// trusts it. A trusted key that later changes is refused until confirmed
// again; the trusted key can also be forgotten here.
import { useCallback, useEffect, useState } from "react";
import { AlertTriangle, CheckCircle2, Fingerprint, Loader2, ShieldQuestion } from "lucide-react";
import { v8Api } from "@/api/v8";
import { useConfirm } from "@/components/confirm-dialog";
import { Button } from "@/components/ui/button";
import { Checkbox } from "@/components/ui/checkbox";
import { Dialog, DialogBody, DialogContent, DialogDescription, DialogFooter, DialogHeader, DialogTitle } from "@/components/ui/dialog";
import { useToast } from "@/components/ui/toast";
import { errorMessage } from "@/errors";
import { useI18n } from "@/i18n";
import { formatTimestamp } from "@/lib/formatters";
import "@/i18n/pages/ssh-host-key";

export type SSHKey = { keyType: string; fingerprint: string; trustedBy?: string; trustedAt?: string };
export type SSHKeyState = {
  hostId: string;
  address: string;
  port: number;
  status: "trusted" | "unknown" | "changed" | "unreachable" | "unavailable";
  source?: string;
  trusted?: SSHKey | null;
  presented?: SSHKey | null;
  error?: string;
};

const path = (hostId: string) => `/api/v8/hosts/${encodeURIComponent(hostId)}/ssh-host-key`;

/** A refused SSH host key: the server answers 412 with this message. */
export function isHostKeyError(error: unknown) {
  const status = (error as { status?: number } | null)?.status;
  const message = String(error instanceof Error ? error.message : error || "").toLowerCase();
  return message.includes("host key") && (status === undefined || status === 412);
}

// The host key file a key type lives in, for the check command.
function keyFile(keyType: string) {
  if (keyType.includes("ed25519")) return "ed25519";
  if (keyType.includes("ecdsa")) return "ecdsa";
  return "rsa";
}

function KeyLine({ value }: { value: SSHKey }) {
  return (
    <p className="break-all font-mono text-xs">
      <span className="text-muted-foreground">{value.keyType}</span> {value.fingerprint}
    </p>
  );
}

/** The state of one host's key, without the buttons. */
export function SSHHostKeyView({ state, isAdmin, checked, onChecked }: { state: SSHKeyState; isAdmin: boolean; checked: boolean; onChecked: (value: boolean) => void }) {
  const { t } = useI18n();
  const status = state.status === "trusted" && state.source === "config" ? "statusTrustedConfig" : ({ trusted: "statusTrusted", unknown: "statusUnknown", changed: "statusChanged", unreachable: "statusUnreachable", unavailable: "statusUnavailable" } as const)[state.status] || "statusUnknown";
  const canTrust = isAdmin && Boolean(state.presented) && (state.status === "unknown" || state.status === "changed");
  const tone = state.status === "trusted" ? "text-success" : state.status === "changed" ? "text-destructive" : "text-warning";
  const Icon = state.status === "trusted" ? CheckCircle2 : state.status === "changed" ? AlertTriangle : ShieldQuestion;
  return (
    <div className="space-y-3 text-sm">
      <p className="text-xs text-muted-foreground">{t("sshHostKey.endpoint", { address: state.address, port: state.port })}</p>
      <p className={`flex items-start gap-2 ${tone}`} role={state.status === "changed" ? "alert" : "status"}>
        <Icon className="mt-0.5 h-4 w-4 shrink-0" />
        <span>{t(`sshHostKey.${status}`)}</span>
      </p>
      {state.presented && (
        <div className="space-y-1 rounded-md border p-3">
          <p className="text-xs font-medium">{t("sshHostKey.presented")}</p>
          <KeyLine value={state.presented} />
        </div>
      )}
      <div className="space-y-1 rounded-md border p-3">
        <p className="text-xs font-medium">{t("sshHostKey.trusted")}</p>
        {state.trusted ? (
          <>
            <KeyLine value={state.trusted} />
            <p className="text-xs text-muted-foreground">{t("sshHostKey.trustedMeta", { by: state.trusted.trustedBy || "-", at: state.trusted.trustedAt ? formatTimestamp(state.trusted.trustedAt) : "-" })}</p>
          </>
        ) : (
          <p className="text-xs text-muted-foreground">{t("sshHostKey.none")}</p>
        )}
      </div>
      {canTrust && state.presented && (
        <div className="space-y-2">
          <p className="text-xs text-muted-foreground">{t("sshHostKey.checkHint")}</p>
          <pre className="overflow-x-auto rounded bg-muted px-2 py-1 font-mono text-xs">{t("sshHostKey.checkCommand", { type: keyFile(state.presented.keyType) })}</pre>
          <label className="flex items-center gap-2 text-sm">
            <Checkbox checked={checked} onChange={(event) => onChecked(event.target.checked)} />
            {t("sshHostKey.confirmCheck")}
          </label>
        </div>
      )}
      {!isAdmin && state.status !== "trusted" && <p className="text-xs text-muted-foreground">{t("sshHostKey.adminOnly")}</p>}
    </div>
  );
}

/** The host-key dialog. onTrusted runs after a key was trusted. */
export function SSHHostKeyDialog({ hostId, open, isAdmin, onOpenChange, onTrusted }: { hostId: string | null; open: boolean; isAdmin: boolean; onOpenChange: (open: boolean) => void; onTrusted?: (hostId: string) => void }) {
  const { t } = useI18n();
  const { toast } = useToast();
  const [confirm, confirmDialog] = useConfirm();
  const [state, setState] = useState<SSHKeyState | null>(null);
  const [loadError, setLoadError] = useState<string | null>(null);
  const [checked, setChecked] = useState(false);
  const [busy, setBusy] = useState<"load" | "trust" | "reset" | null>(null);

  const load = useCallback(async () => {
    if (!hostId) return;
    setBusy("load");
    setLoadError(null);
    setChecked(false);
    try {
      setState(await v8Api.call<SSHKeyState>("GET", path(hostId)));
    } catch (error) {
      setState(null);
      setLoadError(errorMessage(error, t));
    } finally {
      setBusy(null);
    }
  }, [hostId, t]);

  useEffect(() => {
    if (open && hostId) void load();
    if (!open) {
      setState(null);
      setLoadError(null);
    }
  }, [open, hostId, load]);

  async function trust() {
    if (!hostId || !state?.presented) return;
    setBusy("trust");
    try {
      setState(await v8Api.call<SSHKeyState>("POST", path(hostId), { fingerprint: state.presented.fingerprint, confirm: true }));
      setChecked(false);
      toast(t("sshHostKey.trustedToast"));
      onTrusted?.(hostId);
    } catch (error) {
      toast(t("sshHostKey.trustFailed"), errorMessage(error, t));
    } finally {
      setBusy(null);
    }
  }

  async function reset() {
    if (!hostId) return;
    if (!(await confirm(t("sshHostKey.resetConfirm"), { destructive: true, confirmLabel: t("sshHostKey.resetConfirmLabel") }))) return;
    setBusy("reset");
    try {
      await v8Api.call("DELETE", path(hostId));
      toast(t("sshHostKey.resetDone"));
      await load();
    } catch (error) {
      toast(t("sshHostKey.resetFailed"), errorMessage(error, t));
      setBusy(null);
    }
  }

  const canTrust = isAdmin && Boolean(state?.presented) && (state?.status === "unknown" || state?.status === "changed");
  return (
    <>
      <Dialog open={open} onOpenChange={(next) => { if (busy !== "trust" && busy !== "reset") onOpenChange(next); }}>
        <DialogContent>
          <DialogHeader>
            <DialogTitle>{t("sshHostKey.title")}</DialogTitle>
            <DialogDescription>{t("sshHostKey.intro")}</DialogDescription>
          </DialogHeader>
          <DialogBody>
            {busy === "load" && !state ? (
              <p className="flex items-center gap-2 text-sm text-muted-foreground"><Loader2 className="h-4 w-4 animate-spin" />{t("sshHostKey.loading")}</p>
            ) : state ? (
              <SSHHostKeyView state={state} isAdmin={isAdmin} checked={checked} onChecked={setChecked} />
            ) : loadError ? (
              <p className="text-sm text-destructive" role="alert">{t("sshHostKey.loadFailed")}: {loadError}</p>
            ) : null}
          </DialogBody>
          <DialogFooter>
            {isAdmin && state?.trusted && <Button variant="outline" disabled={busy !== null} onClick={() => void reset()}>{busy === "reset" && <Loader2 className="h-4 w-4 animate-spin" />}{t("sshHostKey.reset")}</Button>}
            <Button variant="outline" disabled={busy !== null} onClick={() => void load()}>{t("sshHostKey.retry")}</Button>
            {canTrust ? (
              <Button variant={state?.status === "changed" ? "destructive" : "default"} disabled={!checked || busy !== null} onClick={() => void trust()}>
                {busy === "trust" && <Loader2 className="h-4 w-4 animate-spin" />}
                {busy === "trust" ? t("sshHostKey.trusting") : state?.status === "changed" ? t("sshHostKey.trustNew") : t("sshHostKey.trust")}
              </Button>
            ) : (
              <Button variant="outline" disabled={busy === "trust" || busy === "reset"} onClick={() => onOpenChange(false)}>{t("sshHostKey.close")}</Button>
            )}
          </DialogFooter>
        </DialogContent>
      </Dialog>
      {confirmDialog}
    </>
  );
}

/** Host action: see, trust or forget the host's SSH key. */
export function SSHHostKeyButton({ hostId, isAdmin, disabled, onTrusted }: { hostId: string; isAdmin: boolean; disabled?: boolean; onTrusted?: (hostId: string) => void }) {
  const { t } = useI18n();
  const [open, setOpen] = useState(false);
  return (
    <>
      <Button size="sm" variant="outline" disabled={disabled} onClick={() => setOpen(true)}>
        <Fingerprint className="h-4 w-4" />
        {t("sshHostKey.button")}
      </Button>
      <SSHHostKeyDialog hostId={hostId} open={open} isAdmin={isAdmin} onOpenChange={setOpen} onTrusted={onTrusted} />
    </>
  );
}

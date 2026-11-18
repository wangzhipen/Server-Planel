// Answers the server's recovery_unprotected (log-audit design LA7): a
// delete that cannot keep a recovery point first goes ahead only when the
// user types the object's name. The generated API client calls
// window.serverPanelRecoveryConfirm and sends the request again with the
// typed name. The dialog loads only when the first prompt is needed.
import { useEffect, useRef, useState, type ComponentType } from "react";

export type Unprotected = { kind?: string; object?: string; size?: number; limit?: number; reason?: string; detail?: string; latestBackupAt?: string };
export type RecoveryConfirmOpener = (refusal: Unprotected) => Promise<string | null>;
type DialogProps = { onReady: (open: RecoveryConfirmOpener | null) => void };

declare global {
  interface Window {
    serverPanelRecoveryConfirm?: RecoveryConfirmOpener;
  }
}

export function RecoveryConfirmHost() {
  const [Dialog, setDialog] = useState<ComponentType<DialogProps> | null>(null);
  const opener = useRef<RecoveryConfirmOpener | null>(null);
  const waiting = useRef<Array<() => void>>([]);
  const pending = useRef<Promise<string | null>>(Promise.resolve(null));

  useEffect(() => {
    let loading = false;
    const ready = () => new Promise<void>((resume) => {
      if (opener.current) return resume();
      waiting.current.push(resume);
      if (loading) return;
      loading = true;
      import("@/components/recovery-confirm-dialog").then((module) => setDialog(() => module.RecoveryConfirmDialog), () => {
        loading = false;
        const queued = waiting.current;
        waiting.current = [];
        queued.forEach((next) => next());
      });
    });
    // One prompt at a time: a second refusal waits for the first answer.
    window.serverPanelRecoveryConfirm = (refusal) => {
      const next = pending.current.then(async () => {
        await ready();
        return opener.current ? opener.current(refusal) : null;
      });
      pending.current = next.catch(() => null);
      return next;
    };
    return () => { delete window.serverPanelRecoveryConfirm; };
  }, []);

  const onReady = (open: RecoveryConfirmOpener | null) => {
    opener.current = open;
    if (open) {
      const queued = waiting.current;
      waiting.current = [];
      queued.forEach((next) => next());
    }
  };

  return Dialog ? <Dialog onReady={onReady} /> : null;
}

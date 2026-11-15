// Answers the server's REAUTH_REQUIRED (the generated API client calls
// window.serverPanelReauth and sends the request again when it resolves
// true). The dialog itself loads only when the first prompt is needed, so
// it stays out of the entry script.
import { useEffect, useRef, useState, type ComponentType } from "react";

declare global {
  interface Window {
    serverPanelReauth?: () => Promise<boolean>;
  }
}

export type ReauthOpener = () => Promise<boolean>;
type DialogProps = { onReady: (open: ReauthOpener | null) => void };

/** reauthRequest shares one pending prompt between concurrent requests. */
export function reauthRequest(open: () => Promise<boolean>) {
  let pending: Promise<boolean> | null = null;
  return () => {
    if (!pending) pending = open().finally(() => { pending = null; });
    return pending;
  };
}

/**
 * lazyOpener loads the dialog once, waits until it is mounted and then
 * opens it. A chunk that fails to load answers false, so the request that
 * asked fails like any refused one instead of waiting forever.
 */
export function lazyOpener(load: () => Promise<unknown>) {
  let opener: ReauthOpener | null = null;
  let waiting: Array<(open: ReauthOpener | null) => void> = [];
  let loading = false;
  const ready = (open: ReauthOpener | null) => {
    opener = open;
    loading = false;
    const queued = waiting;
    waiting = [];
    queued.forEach((resume) => resume(open));
  };
  const open: ReauthOpener = async () => {
    if (opener) return opener();
    const next = await new Promise<ReauthOpener | null>((resume) => {
      waiting.push(resume);
      if (loading) return;
      loading = true;
      load().catch(() => ready(null));
    });
    return next ? next() : false;
  };
  return { open, ready };
}

export function ReauthHost() {
  const [Dialog, setDialog] = useState<ComponentType<DialogProps> | null>(null);
  const lazy = useRef<ReturnType<typeof lazyOpener> | null>(null);
  if (!lazy.current) {
    lazy.current = lazyOpener(() => import("@/components/reauth-dialog").then((module) => {
      setDialog(() => module.ReauthDialog);
    }));
  }

  useEffect(() => {
    window.serverPanelReauth = reauthRequest(lazy.current!.open);
    return () => { delete window.serverPanelReauth; };
  }, []);

  return Dialog ? <Dialog onReady={lazy.current.ready} /> : null;
}

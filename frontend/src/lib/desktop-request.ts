// Requests to the Windows client that the page waits on. The client answers
// "ack" as soon as one arrives; one it never answers means its native side is
// stuck, and the page says so instead of waiting for ever (B4, B10 in
// acceptance, r390).
import "@/i18n/pages/native-request";
import { useCallback } from "react";
import { useToast } from "@/components/ui/toast";
import { onNativeEvent } from "@/desktop/native";
import { useI18n } from "@/i18n";
import { desktopPost } from "@/lib/desktop";

/** How long the client has to acknowledge a request. */
export const NATIVE_ACK_TIMEOUT = 10_000;

const waiting = new Map<string, () => void>();
let listening = false;
let counter = 0;

function listen() {
  if (listening) return;
  listening = true;
  onNativeEvent((event) => {
    if (event.t !== "ack") return;
    const settle = waiting.get(String(event.req || ""));
    if (settle) settle();
  });
}

/**
 * Sends message and calls onNoAnswer if the client does not acknowledge it in
 * time. A client too old to acknowledge (no ack capability) is not timed.
 */
export function desktopRequest(message: Record<string, unknown>, onNoAnswer: () => void, acknowledges = typeof window !== "undefined" && Boolean(window.__SP_DESKTOP__?.capabilities?.ack), timeout = NATIVE_ACK_TIMEOUT) {
  if (!acknowledges) {
    desktopPost(message);
    return;
  }
  listen();
  const req = `r${Date.now().toString(36)}${(counter++).toString(36)}`;
  const timer = setTimeout(() => {
    waiting.delete(req);
    onNoAnswer();
  }, timeout);
  waiting.set(req, () => {
    clearTimeout(timer);
    waiting.delete(req);
  });
  desktopPost({ ...message, req });
}

/** desktopRequest with the page's "the client did not answer" note. */
export function useDesktopRequest() {
  const { t } = useI18n();
  const { toast } = useToast();
  return useCallback((message: Record<string, unknown>, onNoAnswer?: () => void) => desktopRequest(message, () => {
    onNoAnswer?.();
    toast(t("nativeRequest.noAnswer"), t("nativeRequest.noAnswerHint"));
  }), [t, toast]);
}

// The tray's count of AI changes waiting for confirmation (plan CA4). The
// window reports a number only; the tray menu opens the inbox, where they
// are confirmed in the signed-in page.
import { useEffect, useState } from "react";
import { loadWaiting, OPEN_INBOX_EVENT } from "@/components/inbox-waiting";
import { desktopPost } from "@/lib/desktop";
import { useNativeEvent } from "@/desktop/native";

const POLL_MS = 30_000;

export function useTrayWaiting(enabled: boolean) {
  const [count, setCount] = useState(0);
  const [tick, setTick] = useState(0);
  useNativeEvent("resume", () => setTick((value) => value + 1));
  useNativeEvent("showWaiting", () => window.dispatchEvent(new CustomEvent(OPEN_INBOX_EVENT, { detail: { section: "waiting" } })));
  useEffect(() => {
    if (!enabled) return;
    const controller = new AbortController();
    const read = () => loadWaiting(controller.signal).then((items) => setCount(items.length)).catch(() => undefined);
    void read();
    const timer = window.setInterval(read, POLL_MS);
    return () => { controller.abort(); window.clearInterval(timer); };
  }, [enabled, tick]);
  useEffect(() => { desktopPost({ t: "trayWaiting", count: enabled ? count : 0 }); }, [enabled, count]);
  // A closed window stops counting for its panel.
  useEffect(() => () => desktopPost({ t: "trayWaiting", count: 0 }), []);
}

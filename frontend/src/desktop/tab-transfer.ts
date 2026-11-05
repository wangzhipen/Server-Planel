import { appRelativePath } from "@/app/routes";
import { desktopPost } from "@/lib/desktop";
import { announceHandoff, cancelHandoff } from "@/lib/terminal-handoff";
import { onNativeEvent } from "@/desktop/native";

const moving = new Set<string>();

/** Do not release the source tab until native capacity and the exact ID agree. */
export function moveTabToWindow(path: string, close: (path: string) => void) {
  if (moving.has(path)) return;
  moving.add(path);
  const id = `d${crypto.randomUUID().replaceAll("-", "")}`;
  let handedOff = false;
  let finished = false;
  const finish = (ok: boolean) => {
    if (finished) return;
    finished = true;
    clearTimeout(timer);
    stop();
    moving.delete(path);
    if (ok) close(path);
    else {
      if (handedOff) cancelHandoff(path, id);
      window.dispatchEvent(new Event("server-panel:window-transfer-failed"));
    }
  };
  const stop = onNativeEvent((event) => {
    if (event.id !== id || finished) return;
    if (event.t === "windowPrepared") {
      if (event.ok !== true) { finish(false); return; }
      if (handedOff) return;
      handedOff = true;
      desktopPost({ t: "windowCommit", id, path: appRelativePath(announceHandoff(path, id)) });
    } else if (event.t === "windowOpened") {
      finish(event.ok === true && handedOff);
    }
  });
  const timer = window.setTimeout(() => finish(false), 10_000);
  desktopPost({ t: "windowPrepare", id });
}

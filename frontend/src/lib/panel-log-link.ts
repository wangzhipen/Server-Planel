import { openAppPath } from "@/lib/app-navigate";

const key = "server-panel-log-query";

/** Opens the panel log (System settings) already searching for a request ID. */
export function openPanelLog(query: string) {
  try {
    sessionStorage.setItem(key, query);
  } catch {
    /* storage blocked: the log opens unfiltered */
  }
  openAppPath("/settings/system");
}

/** The search handed over by openPanelLog, once. */
export function takePanelLogQuery(): string {
  try {
    const query = sessionStorage.getItem(key) || "";
    sessionStorage.removeItem(key);
    return query;
  } catch {
    return "";
  }
}

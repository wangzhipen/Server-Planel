// The auditor role (log audit LA5) reads audit records, logs, recordings and
// reports and nothing else; the server refuses everything else, and the shell
// shows only the pages that work for it.
import type { RouteKey } from "@/app/routes";

export const AUDITOR_NAV_KEYS: RouteKey[] = ["audit", "notifications"];

/** auditorPath says whether an auditor may stay on a page (an app-relative path). */
export function auditorPath(path: string) {
  const clean = (path || "/").split(/[?#]/)[0].replace(/\/+$/, "") || "/";
  return clean === "/audit" || clean.startsWith("/audit/") || clean === "/notifications" || clean === "/settings/account";
}

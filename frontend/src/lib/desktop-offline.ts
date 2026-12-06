import { useEffect, useState } from "react";

// The offline package (client + QEMU pack) is only in releases built where the
// QEMU pack was at hand; CI releases ship without it. Its download link is
// shown only when this panel actually serves the file, so it never leads to
// "the desktop client is not part of this release".

const OFFLINE_PACKAGE = "/desktop/ServerPanel-offline.zip";
let probe: Promise<boolean> | null = null;

export function offlinePackageAvailable(fetcher: typeof fetch = fetch): Promise<boolean> {
  if (!probe) {
    probe = fetcher(OFFLINE_PACKAGE, { method: "HEAD", credentials: "same-origin" })
      .then((response) => response.ok)
      .catch(() => false);
    // A failed probe (offline, panel restarting) is asked again next time.
    void probe.then((ok) => { if (!ok) probe = null; });
  }
  return probe;
}

/** Forget the answer (tests). */
export function resetOfflinePackageProbe() {
  probe = null;
}

/** Whether to show the offline package link: false until the panel says it has one. */
export function useOfflinePackage(enabled = true) {
  const [available, setAvailable] = useState(false);
  useEffect(() => {
    if (!enabled) return;
    let active = true;
    void offlinePackageAvailable().then((ok) => { if (active) setAvailable(ok); });
    return () => { active = false; };
  }, [enabled]);
  return available;
}

export const OFFLINE_PACKAGE_PATH = OFFLINE_PACKAGE;

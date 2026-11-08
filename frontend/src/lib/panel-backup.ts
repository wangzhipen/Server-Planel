/* The panel's own disaster-recovery backups (settings page and migration wizard). */

export interface PanelBundle { name: string; size: number; createdAt: string; version?: string; reason?: string }

/** Downloads a bundle encrypted with the passphrase (the panel does not keep it). */
export async function downloadPanelBackup(name: string, passphrase: string) {
  const response = await fetch("/api/v8/settings/panel-backups/download", { method: "POST", credentials: "include", headers: { "Content-Type": "application/json" }, body: JSON.stringify({ name, passphrase }) });
  if (!response.ok) {
    let message = `HTTP ${response.status}`;
    try { message = (await response.json()).message || message; } catch { /* not JSON */ }
    throw new Error(message);
  }
  const url = URL.createObjectURL(await response.blob());
  const anchor = Object.assign(document.createElement("a"), { href: url, download: `${name}.enc` });
  anchor.click();
  URL.revokeObjectURL(url);
}

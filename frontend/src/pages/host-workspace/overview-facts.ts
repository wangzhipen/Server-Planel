// Pure helpers for the host details card of the workspace overview.
import type { JsonRecord } from "@/pages/host-workspace/shared";

/** Agents before r428 report the kernel of a Windows host as just "windows";
 * the build number in the OS version ("22H2 (19045)") gives the NT version. */
export function displayKernel(kernel: unknown, osVersion: unknown) {
  const value = String(kernel ?? "").trim();
  if (value && value.toLowerCase() !== "windows") return value;
  const build = Number(/\((\d+)\)/.exec(String(osVersion ?? ""))?.[1]);
  // Windows 10, 11 and Server 2016 onwards are all NT 10.0.
  if (Number.isFinite(build) && build >= 10240) return `10.0.${build}`;
  return value || undefined;
}

/** IPv4 addresses worth showing: interface addresses first, then the ones
 * the Agent reports, without loopback or link-local addresses. */
export function preferredAddresses(...lists: string[][]) {
  const seen = new Set<string>();
  for (const value of lists.flat()) {
    const address = String(value || "").split("/")[0].trim();
    if (!/^\d+\.\d+\.\d+\.\d+$/.test(address) || address.startsWith("127.") || address.startsWith("169.254.")) continue;
    seen.add(address);
  }
  return [...seen];
}

/** The disk the system runs from: "/" on Linux, C: on Windows. */
export function systemDisk(disks: JsonRecord[], windows: boolean): JsonRecord | undefined {
  const mountOf = (item: JsonRecord) => String(item.mount || item.mountpoint || "").replace(/\\+$/, "").toUpperCase();
  const target = windows ? "C:" : "/";
  return disks.find((item) => mountOf(item) === target) || disks[0];
}

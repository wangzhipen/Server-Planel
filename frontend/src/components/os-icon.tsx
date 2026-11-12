import { osBrands } from "@/lib/os-brands";
import { cn } from "@/lib/utils";

const PATTERNS: Array<[RegExp, string]> = [
  [/windows/i, "windows"], [/ubuntu/i, "ubuntu"], [/debian/i, "debian"], [/centos/i, "centos"], [/rocky/i, "rocky"], [/alma/i, "alma"],
  [/red\s*hat|rhel/i, "redhat"], [/fedora/i, "fedora"], [/suse/i, "opensuse"], [/arch/i, "arch"], [/alpine/i, "alpine"], [/kali/i, "kali"],
  [/mint/i, "mint"], [/freebsd/i, "freebsd"], [/mac\s*os|darwin/i, "apple"],
];

/** The logo for a system name; other Linux systems get Tux, an unknown name nothing. */
export function osIconKey(os: string | undefined) {
  const name = (os || "").trim();
  if (!name) return "";
  return PATTERNS.find(([pattern]) => pattern.test(name))?.[1] || "linux";
}

export function OSIcon({ os, title, className }: { os?: string; title?: string; className?: string }) {
  const icon = osBrands[osIconKey(os)];
  if (!icon) return null;
  return (
    <svg role="img" aria-label={title || os} viewBox="0 0 24 24" className={cn("h-4 w-4 shrink-0", className)} style={{ color: icon.color }} fill="currentColor">
      <title>{title || os}</title>
      <path d={icon.path} />
    </svg>
  );
}

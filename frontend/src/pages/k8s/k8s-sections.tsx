import { useState } from "react";
import { Activity, Archive, Boxes, ChevronDown, FolderKanban, Globe, HardDrive, LayoutDashboard, Map as MapIcon, Rocket, Package, Server, ShieldCheck, SlidersHorizontal, type LucideIcon } from "lucide-react";

import { localize } from "@/i18n";
import { cn } from "@/lib/utils";
import { PlainButton } from "@/components/ui/plain-button";
import "@/i18n/pages/k8s-sections";
import { translate } from "@/i18n";

export type Section = { id: string; zh: string; en: string };

const icons: Record<string, LucideIcon> = {
  overview: LayoutDashboard, map: MapIcon, monitoring: Activity, projects: FolderKanban, helm: Package, delivery: Rocket, backups: Archive,
  workloads: Boxes, network: Globe, config: SlidersHorizontal, storage: HardDrive, cluster: Server, access: ShieldCheck,
};

/** Phone sections in groups, so twelve entries read as three short lists. */
export const SECTION_GROUPS: Array<{ zh: string; en: string; ids: string[] }> = [
  { zh: "总览", en: "At a glance", ids: ["overview", "map", "monitoring"] },
  { zh: "应用与资源", en: "Apps and resources", ids: ["workloads", "network", "config", "storage", "helm", "delivery", "projects"] },
  { zh: "集群管理", en: "Cluster", ids: ["cluster", "access", "backups"] },
];

/**
 * Phone navigation for the cluster workspace: the current section as a
 * button that opens every section as a grid, instead of a tab strip that
 * scrolls sideways and hides most entries.
 */
export function SectionPicker({ sections, current, onSelect }: { sections: Section[]; current: string; onSelect: (id: string) => void }) {
  const [open, setOpen] = useState(false);
  const byId = new Map(sections.map((section) => [section.id, section]));
  const active = byId.get(current) || sections[0];
  const ActiveIcon = icons[active.id] || LayoutDashboard;
  return (
    <div className="md:hidden">
      <PlainButton type="button" aria-expanded={open} onClick={() => setOpen((value) => !value)}
        className="flex h-11 w-full items-center gap-2 rounded-lg border bg-card px-3 text-sm shadow-elev1">
        <ActiveIcon className="h-4 w-4 text-primary" />
        <span className="font-medium">{localize(active.zh, active.en)}</span>
        <span className="ml-auto text-xs text-muted-foreground">{translate("k8sSections.switch")}</span>
        <ChevronDown className={cn("h-4 w-4 text-muted-foreground transition-transform", open && "rotate-180")} />
      </PlainButton>
      {open && (
        <div className="mt-2 space-y-3 rounded-lg border bg-card p-3 shadow-elev2">
          {SECTION_GROUPS.map((group) => (
            <div key={group.en} className="space-y-1.5">
              <p className="text-micro font-medium text-muted-foreground">{localize(group.zh, group.en)}</p>
              <div className="grid grid-cols-3 gap-1.5">
                {group.ids.filter((id) => byId.has(id)).map((id) => {
                  const section = byId.get(id)!;
                  const Icon = icons[id] || LayoutDashboard;
                  return (
                    <PlainButton key={id} type="button" aria-current={id === current ? "page" : undefined}
                      onClick={() => { setOpen(false); onSelect(id); }}
                      className={cn("flex min-h-14 flex-col items-center justify-center gap-1 rounded-md border px-1 py-2 text-xs", id === current ? "border-primary bg-primary/10 font-medium text-foreground" : "text-muted-foreground")}>
                      <Icon className="h-4 w-4" />
                      <span className="text-center leading-tight">{localize(section.zh, section.en)}</span>
                    </PlainButton>
                  );
                })}
              </div>
            </div>
          ))}
        </div>
      )}
    </div>
  );
}

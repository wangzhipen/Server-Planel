import type { RouteKey } from "@/app/routes";
import { WorkbenchLayout, type WorkbenchTab } from "@/layouts/workbench-layout";

export type { WorkbenchTab } from "@/layouts/workbench-layout";

export function MainLayout(props: {
  activeRoute: RouteKey;
  activePath: string;
  title: string;
  description: string;
  tabs: WorkbenchTab[];
  splitPath: string;
  splitDirection: "columns" | "rows";
  splitRatio: number;
  onNavigate: (path: string) => void;
  onActivateTab: (path: string) => void;
  onCloseTab: (path: string) => void;
  onReorderTabs: (source: string, target: string) => void;
  onToggleSplit: () => void;
  onSplitRatioChange: (ratio: number) => void;
  onSplitDirectionChange: (direction: "columns" | "rows") => void;
  onSplitPathChange: (path: string) => void;
}) {
  return <WorkbenchLayout {...props} />;
}

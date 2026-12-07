import type { ReactNode } from "react";
import * as DialogPrimitive from "@radix-ui/react-dialog";
import { X } from "lucide-react";
import { Drawer, DrawerContent } from "@/components/ui/drawer";
import { Tabs, TabsContent, TabsList, TabsTrigger } from "@/components/ui/tabs";
import { useI18n } from "@/i18n";
import { LazyDrawerAIPanel } from "@/components/ai-entry/lazy";
import { usePageObject } from "@/lib/page-context";
import { cn } from "@/lib/utils";
import "@/i18n/pages/detail-drawer";

export type DetailTab = { key: string; label: ReactNode; content: ReactNode; badge?: ReactNode };

/**
 * Details of one row, slid in from the right so the list keeps its place.
 * The header holds the name, its state and actions; deeper information sits
 * in tabs. Escape or a click outside closes it.
 */
export function DetailDrawer({
  open,
  onClose,
  title,
  subtitle,
  status,
  actions,
  tabs,
  tab,
  onTabChange,
  children,
  size = "lg",
  context,
}: {
  open: boolean;
  onClose: () => void;
  title: ReactNode;
  subtitle?: ReactNode;
  status?: ReactNode;
  actions?: ReactNode;
  tabs?: DetailTab[];
  tab?: string;
  onTabChange?: (key: string) => void;
  children?: ReactNode;
  size?: "md" | "lg" | "xl";
  /** What this drawer shows, for the AI assistant: "what is wrong with it"
   * then means this object. A plain-text title is used when it is left out. */
  context?: { type?: string; id?: string; name?: string };
}) {
  const { t } = useI18n();
  const objectName = context?.name || (typeof title === "string" ? title : undefined);
  // Every drawer has the assistant (plan I4): an AI tab, or a row of quick asks.
  const allTabs: DetailTab[] | undefined = tabs && tabs.length > 0 && !tabs.some((item) => item.key === "ai") ? [...tabs, { key: "ai", label: "AI", content: <LazyDrawerAIPanel name={objectName} /> }] : tabs;
  const tabLabel = tabs?.find((item) => item.key === (tab || tabs[0]?.key))?.label;
  usePageObject(open ? { ...(context || {}), name: context?.name || (typeof title === "string" ? title : undefined), ...(typeof tabLabel === "string" ? { tab: tabLabel } : {}) } : undefined);
  const width = size === "md" ? "w-[min(32rem,calc(100%-1rem))]" : size === "xl" ? "w-[min(64rem,calc(100%-1rem))]" : "w-[min(46rem,calc(100%-1rem))]";
  return (
    <Drawer open={open} onOpenChange={(next) => { if (!next) onClose(); }}>
      <DrawerContent className={cn(width, "flex flex-col gap-0 p-0")} aria-describedby={undefined}>
        <div className="sticky top-0 z-10 border-b bg-card/95 px-6 pb-4 pt-5 backdrop-blur">
          <div className="flex items-start gap-3">
            <div className="min-w-0 flex-1">
              <DialogPrimitive.Title className="flex flex-wrap items-center gap-2 text-lg font-semibold">
                <span className="min-w-0 break-all">{title}</span>
                {status}
              </DialogPrimitive.Title>
              {subtitle && <div className="mt-1 text-sm text-muted-foreground">{subtitle}</div>}
            </div>
            <DialogPrimitive.Close className="rounded-md p-1.5 text-muted-foreground hover:bg-accent hover:text-foreground" aria-label={t("detailDrawer.close")}>
              <X className="h-4 w-4" />
            </DialogPrimitive.Close>
          </div>
          {actions && <div className="mt-3 flex flex-wrap items-center gap-2">{actions}</div>}
        </div>
        <div className="flex-1 px-6 py-4">
          {allTabs && allTabs.length > 0 ? (
            <Tabs value={tab || allTabs[0].key} onValueChange={onTabChange} defaultValue={allTabs[0].key}>
              <TabsList className="max-w-full justify-start overflow-x-auto overflow-y-hidden">
                {allTabs.map((item) => <TabsTrigger key={item.key} value={item.key} className="shrink-0 whitespace-nowrap">{item.label}{item.badge}</TabsTrigger>)}
              </TabsList>
              {allTabs.map((item) => <TabsContent key={item.key} value={item.key}>{item.content}</TabsContent>)}
            </Tabs>
          ) : <>{children}{open && <LazyDrawerAIPanel name={objectName} compact />}</>}
        </div>
      </DrawerContent>
    </Drawer>
  );
}

/** Label / value pairs for the overview tab of a drawer. */
export function DetailFields({ items }: { items: Array<[ReactNode, ReactNode] | false | null | undefined> }) {
  return (
    <dl className="grid grid-cols-1 gap-x-6 gap-y-3 text-sm sm:grid-cols-2">
      {items.filter((item): item is [ReactNode, ReactNode] => Boolean(item)).map(([label, value], index) => (
        <div key={index} className="min-w-0">
          <dt className="text-xs text-muted-foreground">{label}</dt>
          <dd className="mt-0.5 break-words">{value === null || value === undefined || value === "" ? "—" : value}</dd>
        </div>
      ))}
    </dl>
  );
}

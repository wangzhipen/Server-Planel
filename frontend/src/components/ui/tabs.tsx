import * as TabsPrimitive from "@radix-ui/react-tabs";
import { forwardRef, useCallback, useRef, type ComponentPropsWithoutRef, type ElementRef } from "react";
import { useSlidingIndicator } from "@/lib/use-sliding-indicator";
import { cn } from "@/lib/utils";

export const Tabs = TabsPrimitive.Root;

// The selected tab's background is one shared highlight that slides between
// tabs (the triggers themselves stay transparent, see .tabs-sliding in index.css).
export const TabsList = forwardRef<ElementRef<typeof TabsPrimitive.List>, ComponentPropsWithoutRef<typeof TabsPrimitive.List>>(({ className, children, ...props }, ref) => {
  const own = useRef<HTMLDivElement | null>(null);
  const setRef = useCallback((node: HTMLDivElement | null) => {
    own.current = node;
    if (typeof ref === "function") ref(node);
    else if (ref) ref.current = node;
  }, [ref]);
  const slider = useSlidingIndicator(own, '[role="tab"][data-state="active"]', null);
  return (
    <TabsPrimitive.List ref={setRef} data-sliding="" className={cn("tabs-sliding relative inline-flex h-10 max-w-full items-center justify-center gap-0.5 rounded-xl border border-border/60 bg-muted/70 p-1 text-muted-foreground max-md:justify-start max-md:overflow-x-auto max-md:[scrollbar-width:none]", className)} {...props}>
      <span aria-hidden="true" className="tabs-slider" style={slider} />
      {children}
    </TabsPrimitive.List>
  );
});
TabsList.displayName = TabsPrimitive.List.displayName;

export const TabsTrigger = forwardRef<ElementRef<typeof TabsPrimitive.Trigger>, ComponentPropsWithoutRef<typeof TabsPrimitive.Trigger>>(({ className, ...props }, ref) => (
  <TabsPrimitive.Trigger ref={ref} className={cn("relative z-[1] inline-flex shrink-0 items-center justify-center gap-1.5 whitespace-nowrap rounded-lg px-3 py-1.5 text-sm font-medium transition-colors duration-200 hover:text-foreground data-[state=active]:bg-card data-[state=active]:text-foreground data-[state=active]:shadow-elev1", className)} {...props} />
));
TabsTrigger.displayName = TabsPrimitive.Trigger.displayName;

export const TabsContent = forwardRef<ElementRef<typeof TabsPrimitive.Content>, ComponentPropsWithoutRef<typeof TabsPrimitive.Content>>(({ className, ...props }, ref) => (
  <TabsPrimitive.Content ref={ref} className={cn("mt-4 focus-visible:outline-none focus-visible:ring-2 focus-visible:ring-ring data-[state=active]:animate-[content-in_200ms_cubic-bezier(0.22,1,0.36,1)]", className)} {...props} />
));
TabsContent.displayName = TabsPrimitive.Content.displayName;

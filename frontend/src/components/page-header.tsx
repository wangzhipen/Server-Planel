import type { ReactNode } from "react";
import { useWorkbenchEmbedded } from "@/layouts/workbench-context";
import { PageBarActions } from "@/components/page-bar-actions";

export function PageHeader({
  title,
  description,
  actions,
  level = "h2",
}: {
  title: string;
  description?: string;
  actions?: ReactNode;
  level?: "h1" | "h2";
}) {
  const embedded = useWorkbenchEmbedded();
  const Heading = level;
  return (
    <div className="min-w-0">
      <Heading className={`truncate font-semibold tracking-tight ${embedded ? "text-sm" : "text-lg"}`}>{title}</Heading>
      {description && <p className={`mt-0.5 text-muted-foreground ${embedded ? "truncate text-xs" : "line-clamp-2 text-sm"}`}>{description}</p>}
      {actions && <PageBarActions className={`${embedded ? "mt-2" : "mt-3"} flex flex-wrap gap-2`}>{actions}</PageBarActions>}
    </div>
  );
}

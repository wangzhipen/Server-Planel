import type { ReactNode } from "react";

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
  const Heading = level;
  return (
    <div className="min-w-0">
      <Heading className="truncate text-lg font-semibold tracking-tight">{title}</Heading>
      {description && <p className="mt-0.5 line-clamp-2 text-sm text-muted-foreground">{description}</p>}
      {actions && <div className="mt-3 flex flex-wrap gap-2">{actions}</div>}
    </div>
  );
}

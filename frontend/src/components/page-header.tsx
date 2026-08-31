import type { ReactNode } from "react";

export function PageHeader({
  title,
  description,
  actions,
}: {
  title: string;
  description?: string;
  actions?: ReactNode;
}) {
  return (
    <div className="min-w-0">
      <h1 className="truncate text-lg font-semibold tracking-tight">{title}</h1>
      {description && <p className="mt-0.5 line-clamp-2 text-sm text-muted-foreground">{description}</p>}
      {actions && <div className="mt-3 flex flex-wrap gap-2">{actions}</div>}
    </div>
  );
}

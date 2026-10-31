import { Button } from "@/components/ui/button";
import { useI18n } from "@/i18n";

// LoadFailed stands where a list would say "nothing yet": a read that failed must
// not look like an empty list.
export function LoadFailed({ onRetry, className = "" }: { onRetry?: () => void; className?: string }) {
  const { tx } = useI18n();
  return (
    <p role="alert" className={`flex flex-wrap items-center gap-2 p-2 text-sm text-destructive ${className}`}>
      {tx("读取失败", "Could not be read")}
      {onRetry ? <Button type="button" size="sm" variant="outline" onClick={onRetry}>{tx("重试", "Retry")}</Button> : null}
    </p>
  );
}

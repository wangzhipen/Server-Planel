import { Button } from "@/components/ui/button";
import { ErrorNotice } from "@/components/error-notice";
import { useI18n } from "@/i18n";

// LoadFailed stands where a list would say "nothing yet": a read that failed must
// not look like an empty list. With the error it says why and offers diagnostics.
export function LoadFailed({ onRetry, error, className = "" }: { onRetry?: () => void; error?: unknown; className?: string }) {
  const { tx } = useI18n();
  if (error) return <ErrorNotice error={error} onRetry={onRetry} compact className={className} />;
  return (
    <p role="alert" className={`flex flex-wrap items-center gap-2 p-2 text-sm text-destructive ${className}`}>
      {tx("读取失败", "Could not be read")}
      {onRetry ? <Button type="button" size="sm" variant="outline" onClick={onRetry}>{tx("重试", "Retry")}</Button> : null}
    </p>
  );
}

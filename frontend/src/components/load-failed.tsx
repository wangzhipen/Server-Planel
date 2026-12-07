import { Button } from "@/components/ui/button";
import { ErrorNotice } from "@/components/error-notice";
import { useI18n } from "@/i18n";
import "@/i18n/pages/load-failed";

// LoadFailed stands where a list would say "nothing yet": a read that failed must
// not look like an empty list. With the error it says why and offers diagnostics.
export function LoadFailed({ onRetry, error, className = "" }: { onRetry?: () => void; error?: unknown; className?: string }) {
  const { t } = useI18n();
  if (error) return <ErrorNotice error={error} onRetry={onRetry} compact className={className} />;
  return (
    <p role="alert" className={`flex flex-wrap items-center gap-2 p-2 text-sm text-destructive ${className}`}>
      {t("loadFailed.couldNotBeRead")}
      {onRetry ? <Button type="button" size="sm" variant="outline" onClick={onRetry}>{t("loadFailed.retry")}</Button> : null}
    </p>
  );
}

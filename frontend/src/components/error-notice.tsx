import { AlertCircle, RefreshCw } from "lucide-react";
import { errorDetails } from "@/errors";
import { useI18n } from "@/i18n";
import { Button } from "@/components/ui/button";
import { Card, CardContent } from "@/components/ui/card";

export function ErrorNotice({
  error,
  onRetry,
}: {
  error: unknown;
  onRetry?: () => void;
}) {
  const { t } = useI18n();
  const details = errorDetails(error, t);
  return (
    <Card className="border-red-200 bg-red-50/70 dark:border-red-900 dark:bg-red-950/30">
      <CardContent className="space-y-2 pt-5 text-sm text-red-800 dark:text-red-200">
        <p className="flex items-center gap-2 font-medium">
          <AlertCircle className="h-4 w-4" />
          {t("errors.api")}
        </p>
        <p>{details.reason}</p>
        <p className="text-xs opacity-80">
          {details.suggestion}
          {details.requestId
            ? " · " + t("errors.requestId") + ": " + details.requestId
            : ""}
        </p>
        {onRetry && (
          <Button size="sm" variant="outline" onClick={onRetry}>
            <RefreshCw className="h-4 w-4" />
            {t("actions.reload")}
          </Button>
        )}
      </CardContent>
    </Card>
  );
}

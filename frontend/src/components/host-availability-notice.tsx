import { v8Api } from "@/api/v8";
import { useV8Query } from "@/hooks/use-v8-query";
import { useI18n } from "@/i18n";
import { appPath } from "@/app/routes";
import { Loader2 } from "lucide-react";
import type { HostAvailabilityState } from "@/lib/host-availability";
import {
  Card,
  CardContent,
  CardDescription,
  CardHeader,
  CardTitle,
} from "@/components/ui/card";

function requireSuccess<T extends { success?: boolean }>(
  response: T,
  message: string,
) {
  if (response.success !== true) throw new Error(message);
  return response;
}

function isAdminRole(role: unknown) {
  return ["admin", "administrator", "owner", "superadmin", "super_admin"].includes(
    String(role || "").trim().toLowerCase(),
  );
}

export function HostAvailabilityNotice({
  state,
  message,
}: {
  state: HostAvailabilityState;
  message: string;
}) {
  const { t } = useI18n();
  const session = useV8Query(
    (signal) =>
      v8Api
        .getCurrentSession({ signal })
        .then((response) =>
          requireSuccess(response, t("header.sessionUnavailable")),
        ),
    [],
    { passSignal: true, dedupKey: "current-session" },
  );
  const isAdmin = isAdminRole(session.data?.user?.role);
  const noHosts = state === "NO_HOSTS";
  // Still loading the host context is not a warning; keep it quiet.
  if (!noHosts && message === t("core.loading")) {
    return (
      <p role="status" className="flex items-center gap-2 px-1 text-xs text-muted-foreground">
        <Loader2 className="h-3.5 w-3.5 animate-spin" />
        {message}
      </p>
    );
  }

  return (
    <Card
      role="status"
      className="border-amber-200 bg-amber-50 dark:border-amber-900 dark:bg-amber-950/30"
    >
      {noHosts ? (
        <>
          <CardHeader>
            <CardTitle>
              {isAdmin
                ? t("hostAvailability.noHostsTitle")
                : t("hostAvailability.noHostsMemberTitle")}
            </CardTitle>
            <CardDescription>
              {isAdmin
                ? t("hostAvailability.noHostsDescription")
                : t("hostAvailability.noHostsMemberDescription")}
            </CardDescription>
          </CardHeader>
          {isAdmin && (
            <CardContent className="pt-0">
              <a
                href={appPath("/hosts")}
                className="inline-flex h-9 items-center rounded-md bg-primary px-3 text-sm font-medium text-primary-foreground hover:bg-primary/90"
              >
                {t("hostAvailability.addHost")}
              </a>
            </CardContent>
          )}
        </>
      ) : (
        <CardContent className="pt-5 text-sm text-amber-800 dark:text-amber-200">
          {message}
        </CardContent>
      )}
    </Card>
  );
}

// The number of firing alerts as the alert center counts them (every
// source, incidents once), so the status bar, the overview and the alert
// center show the same figure.
import { useEffect, useState } from "react";
import { v8Api } from "@/api/v8";
import type { V8AlertCenterEvents } from "@/api/generated/v8";
import { useV8Query } from "@/hooks/use-v8-query";

export function useAlertCenterFiring(): number | undefined {
  const [tick, setTick] = useState(0);
  useEffect(() => {
    const timer = window.setInterval(() => setTick((value) => value + 1), 60_000);
    return () => window.clearInterval(timer);
  }, []);
  const events = useV8Query<V8AlertCenterEvents>(
    (signal) => v8Api.call("GET", "/api/v8/alert-center/events?state=firing&topLevel=1&limit=1", undefined, { signal }),
    [],
    { passSignal: true, refresh: tick, dedupKey: "alert-center-firing", retry: 0 },
  );
  return events.data?.summary?.firing;
}

// Host modules that need the host's readiness checked before they show.
import type { HostAvailabilityState } from "@/lib/host-availability";
import { HostAvailabilityNotice } from "@/components/host-availability-notice";
import { ServicesPage } from "@/pages/services-page";
import { DiagnosticPage } from "@/pages/diagnostic-page";
import { DockerPage } from "@/pages/host-workspace/lazy-pages";

export function ReadinessNotice({
  state,
  message,
}: {
  state: HostAvailabilityState;
  message: string;
}) {
  return <HostAvailabilityNotice state={state} message={message} />;
}

// These adapters keep the existing V8 pages intact while the new Core routes
// provide one host-workspace navigation boundary.
export function ServicesPageAdapter({
  hostId,
  hostReady,
  hostReadyMessage,
}: {
  hostId: string;
  hostReady: boolean;
  hostReadyMessage: string;
}) {
  return (
    <ServicesPage
      hostId={hostId}
      locked
      hostReady={hostReady}
      hostReadyMessage={hostReadyMessage}
    />
  );
}

export function DockerPageAdapter({
  hostId,
  hostReady,
  hostReadyMessage,
}: {
  hostId: string;
  hostReady: boolean;
  hostReadyMessage: string;
}) {
  return (
    <DockerPage
      hostId={hostId}
      locked
      hostReady={hostReady}
      hostReadyMessage={hostReadyMessage}
    />
  );
}

export function DiagnosticPageAdapter({
  hostId,
  hostReady,
  hostReadyMessage,
}: {
  hostId: string;
  hostReady: boolean;
  hostReadyMessage: string;
}) {
  return (
    <DiagnosticPage
      hostId={hostId}
      locked
      hostReady={hostReady}
      hostReadyMessage={hostReadyMessage}
    />
  );
}

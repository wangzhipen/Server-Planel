// A host workspace's command sandbox (DA11, D14: off unless turned on):
// commands run in bubblewrap or systemd-run with the system read-only.
import "@/i18n/pages/ai-task";
import { useState } from "react";
import { Box } from "lucide-react";
import { v8Api } from "@/api/v8";
import { Segmented } from "@/components/ui/segmented";
import { useToast } from "@/components/ui/toast";
import { errorMessage } from "@/errors";
import { useV8Query } from "@/hooks/use-v8-query";
import { useI18n } from "@/i18n";

export type SandboxMode = "" | "on" | "nonet";
type SandboxWorkspace = { id: string; backend?: string; sandbox?: string };

export function sandboxMode(value: unknown): SandboxMode {
  return value === "on" || value === "nonet" ? value : "";
}

export function WorkspaceSandbox({ workspaceId, sample }: { workspaceId: string; sample?: SandboxWorkspace }) {
  const { t } = useI18n();
  const { toast } = useToast();
  const query = useV8Query(`ai-workspaces-sandbox:${workspaceId}`, () => (sample ? Promise.resolve({ workspaces: [sample] }) : v8Api.call<{ workspaces?: SandboxWorkspace[] }>("GET", "/api/v8/ai/workspaces")), [workspaceId, Boolean(sample)], { retry: 0 });
  const workspace = query.data?.workspaces?.find((item) => item.id === workspaceId);
  const [mode, setMode] = useState<SandboxMode | null>(null);
  const [busy, setBusy] = useState(false);
  if (!workspace) return null;
  const current = mode ?? sandboxMode(workspace.sandbox);

  async function choose(next: SandboxMode) {
    if (next === current || busy) return;
    setMode(next);
    if (sample) return;
    setBusy(true);
    try {
      await v8Api.call("PUT", `/api/v8/ai/workspaces/${encodeURIComponent(workspaceId)}/sandbox`, { mode: next });
      toast(t("aiTask.sandboxSaved"));
      query.reload();
    } catch (error) {
      setMode(null);
      toast(t("aiTask.sandboxFailed"), errorMessage(error, t));
    } finally {
      setBusy(false);
    }
  }

  return (
    <section className="space-y-2" data-testid="workspace-sandbox">
      <h3 className="flex items-center gap-2 text-sm font-medium"><Box className="h-4 w-4 text-muted-foreground" />{t("aiTask.sandboxTitle")}</h3>
      {workspace.backend === "client" ? (
        <p className="text-xs text-muted-foreground">{t("aiTask.sandboxClient")}</p>
      ) : (
        <>
          <p className="text-micro leading-4 text-muted-foreground">{t("aiTask.sandboxHint")}</p>
          <Segmented label={t("aiTask.sandboxTitle")} value={current || "off"} onValueChange={(value) => void choose(value === "off" ? "" : (value as SandboxMode))} options={[{ value: "off", label: t("aiTask.sandboxOff") }, { value: "on", label: t("aiTask.sandboxOn") }, { value: "nonet", label: t("aiTask.sandboxNoNet") }]} />
          {current && <p className="text-micro leading-4 text-muted-foreground">{t("aiTask.sandboxCaches")}</p>}
        </>
      )}
    </section>
  );
}

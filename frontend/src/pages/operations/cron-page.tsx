// Scheduled jobs (cron): the list, checking expressions and editing jobs.
import { useEffect, useState, type FormEvent } from "react";
import { FileText, Play, RefreshCw, Trash2 } from "lucide-react";
import { Button } from "@/components/ui/button";
import { Card, CardContent, CardDescription, CardHeader, CardTitle } from "@/components/ui/card";
import { useI18n } from "@/i18n";
import { errorMessage } from "@/errors";
import { useToast } from "@/components/ui/toast";
import { Output, type ReadyProps, Shell } from "@/pages/operations/shared";
import { Input } from "@/components/ui/input";
import { Select } from "@/components/ui/select";

export function CronPage({
  hostId,
  hostReady,
  hostReadyMessage,
}: ReadyProps = {}) {
  const { t } = useI18n();
  const [name, setName] = useState("");
  const [schedule, setSchedule] = useState("*/5 * * * *");
  const [command, setCommand] = useState("echo server-panel");
  const [scope, setScope] = useState("user");
  const { toast } = useToast();
  return (
    <Shell
      area="cron"
      title={t("nav.cron.label")}
      description={t("core.cronLegacyDescription")}
      preferredHostId={hostId}
      capability="cron"
      requestedReady={hostReady}
      requestedMessage={hostReadyMessage}
    >
      {(state) => {
        useEffect(() => {
          if (state.ready && state.hostId && !state.output)
            void state.run("list");
        }, [state.hostId, state.output, state.ready, state.run]);
        async function submit(event: FormEvent) {
          event.preventDefault();
          await state.run("create", {
            name,
            schedule,
            command,
            scope,
            user: scope === "system" ? "root" : "",
            confirm: true,
          });
          toast(t("core.operationSuccess"));
        }
        return (
          <>
            <Card>
              <CardHeader>
                <CardTitle>{t("core.create")}</CardTitle>
                <CardDescription>
                  {t("core.cronBackendValidation")}
                </CardDescription>
              </CardHeader>
              <CardContent>
                <form className="grid gap-3 md:grid-cols-5" onSubmit={submit}>
                  <Input
                    required
                    value={name}
                    onChange={(event) => setName(event.target.value)}
                    placeholder={t("core.taskName")}
                    className="w-auto h-10 rounded-md border bg-background px-3 text-sm"
                  />
                  <Input
                    required
                    value={schedule}
                    onChange={(event) => setSchedule(event.target.value)}
                    placeholder="*/5 * * * *"
                    className="w-auto h-10 rounded-md border bg-background px-3 font-mono text-sm"
                  />
                  <Input
                    required
                    value={command}
                    onChange={(event) => setCommand(event.target.value)}
                    placeholder="echo server-panel"
                    className="w-auto h-10 rounded-md border bg-background px-3 font-mono text-sm"
                  />
                  <Select
                    value={scope}
                    onChange={(event) => setScope(event.target.value)}
                    className="w-auto h-10 rounded-md border bg-background px-3 text-sm"
                  >
                    <option value="user">{t("core.userScope")}</option>
                    <option value="system">{t("core.systemScope")}</option>
                  </Select>
                  <Button type="submit" disabled={!state.ready || state.busy}>
                    <Play className="h-4 w-4" />
                    {t("core.create")}
                  </Button>
                </form>
              </CardContent>
            </Card>
            <Card>
              <CardHeader>
                <div className="flex items-center justify-between">
                  <div>
                    <CardTitle>{t("core.list")}</CardTitle>
                    <CardDescription>
                      {t("core.cronOutputDescription")}
                    </CardDescription>
                  </div>
                  <Button
                    variant="outline"
                    onClick={() => void state.run("list")}
                    disabled={!state.ready || state.busy}
                  >
                    <RefreshCw className="h-4 w-4" />
                    {t("core.refreshData")}
                  </Button>
                </div>
              </CardHeader>
              <CardContent>
                {state.error ? (
                  <p className="text-sm text-red-600" role="alert">
                    {errorMessage(state.error, t)}
                  </p>
                ) : (
                  <Output
                    value={state.output}
                    busy={state.busy}
                    placeholder={t("core.noData")}
                  />
                )}
                <div className="mt-4 flex flex-wrap gap-2">
                  <Button
                    variant="outline"
                    onClick={() => void state.run("logs")}
                    disabled={!state.ready || state.busy}
                  >
                    <FileText className="h-4 w-4" />
                    {t("core.serviceLogs")}
                  </Button>
                  {name && (
                    <>
                      <Button
                        variant="outline"
                        onClick={() =>
                          void state.run("run", {
                            name,
                            command,
                            confirm: true,
                          })
                        }
                        disabled={!state.ready || state.busy}
                      >
                        {t("common.execute")}
                      </Button>
                      <Button
                        variant="destructive"
                        onClick={() =>
                          void state.run("delete", {
                            name,
                            scope,
                            confirm: true,
                          })
                        }
                        disabled={!state.ready || state.busy}
                      >
                        <Trash2 className="h-4 w-4" />
                        {t("core.delete")}
                      </Button>
                    </>
                  )}
                </div>
              </CardContent>
            </Card>
          </>
        );
      }}
    </Shell>
  );
}

export type CronEntry = { name: string; schedule: string; command: string; enabled: boolean };

/** Splits `crontab -l` output into panel-managed tasks (tagged
 * "# panel:<name>", optionally disabled) and every other line. */
export function parseCronList(output: string) {
  const tasks: CronEntry[] = [];
  const other: string[] = [];
  for (const raw of output.split("\n")) {
    const line = raw.trimEnd();
    if (!line.trim()) continue;
    const match = /^(#\s)?(\S+\s+\S+\s+\S+\s+\S+\s+\S+)\s+(.*?)\s+# panel:([A-Za-z0-9_.@:-]+)( disabled)?$/.exec(line);
    if (match) {
      tasks.push({ name: match[4], schedule: match[2], command: match[3].replace(/\\%/g, "%"), enabled: !match[1] && !match[5] });
    } else {
      other.push(line);
    }
  }
  return { tasks, other };
}

export function cronExpressionValid(value: string) {
  const fields = value.trim().split(/\s+/);
  return (
    fields.length === 5 &&
    fields.every((field) => /^[0-9A-Za-z*/?,\-]+$/.test(field))
  );
}

export function cronSummary(
  value: string,
  language: "zh-CN" | "en-US" = "zh-CN",
) {
  const fields = value.trim().split(/\s+/);
  if (!cronExpressionValid(value))
    return language === "en-US"
      ? "Cannot parse; you can still edit it"
      : "无法解析，仍可编辑";
  if (
    fields[0] === "0" &&
    /^\d{1,2}$/.test(fields[1]) &&
    fields[2] === "*" &&
    fields[3] === "*" &&
    fields[4] === "*"
  )
    return language === "en-US"
      ? `Daily at ${fields[1].padStart(2, "0")}:00`
      : `每天 ${fields[1].padStart(2, "0")}:00`;
  if (fields.every((field) => field === "*"))
    return language === "en-US" ? "Every minute" : "每分钟";
  return language === "en-US" ? `Cron: ${value}` : `Cron：${value}`;
}

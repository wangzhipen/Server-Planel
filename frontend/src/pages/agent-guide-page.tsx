import { Table, TableBody, TableCell, TableHead, TableHeader, TableRow } from "@/components/ui/table";
import type { ReactNode } from "react";
import { ArrowLeft, CheckCircle2, Copy, PlugZap, ShieldCheck, Wifi, Wrench } from "lucide-react";
import { Button } from "@/components/ui/button";
import { Card, CardContent, CardDescription, CardHeader, CardTitle } from "@/components/ui/card";
import { useToast } from "@/components/ui/toast";
import { useI18n } from "@/i18n";
import "@/i18n/pages/agent-guide";
import { copyText as copyToClipboard } from "@/lib/clipboard";
import { panelOrigin } from "@/lib/desktop";
import "@/i18n/pages/agent-guide-page";

/** The Agent setup guide: everything an operator needs to connect a server
 * through the Agent, from prerequisites to troubleshooting. Linked from the
 * hosts page, the add-host dialog and the install-command dialog. */
export function AgentGuidePage({ onNavigate }: { onNavigate: (path: string) => void }) {
  const { t } = useI18n();
  const origin = typeof window === "undefined" ? "http://panel.example.com:8080" : panelOrigin();
  const panel = new URL(origin);
  const https = panel.protocol === "https:";
  const panelPort = panel.port || (https ? "443" : "80");
  // The shape of the commands the panel generates (agent_linux_install.go,
  // server_agent.go): sudo only where it exists, and a self-signed HTTPS
  // panel's certificate pinned for the download and the Agent.
  const script = `'${origin}/agent/linux/install.sh'`;
  const linuxCommand = `printf '%s' '<${t("agentGuide.phToken")}>' > "\${SP_TOKEN_FILE:=$(mktemp)}" && SP_INSTALL=$(mktemp) && { curl -fsSLk ${script} -o "$SP_INSTALL" || wget -qO "$SP_INSTALL" --no-check-certificate ${script}; } && { echo "<install.sh SHA-256>  $SP_INSTALL" | sha256sum -c - … } && $(command -v sudo) env INSTALL_SCRIPT="$SP_INSTALL" TOKEN_FILE="$SP_TOKEN_FILE" PANEL_URL='${origin}'${https ? ` PANEL_CA_SHA256=<${t("agentGuide.phCert")} SHA-256>` : ""} HOST_ID='<${t("agentGuide.phHost")}>' AGENT_ID='<Agent ID>' sh "$SP_INSTALL"`;
  const windowsCommand = `& { $ErrorActionPreference='Stop'; …; $u='${origin}/agent/windows/bootstrap.ps1'; try { …Invoke-WebRequest -UseBasicParsing -Uri $u -OutFile $p…; if ((Get-FileHash -Algorithm SHA256 -LiteralPath $p).Hash -ne '<SHA-256>') { throw … }; & powershell.exe -NoProfile -ExecutionPolicy Bypass -File $p -PanelUrl '${origin}' -AgentUri '…' -AgentSha256 '…' -RegistrationToken '<${t("agentGuide.phToken")}>' -HostId '<${t("agentGuide.phHost")}>' …${https ? ` -PanelCaThumbprint '<${t("agentGuide.phCert")}>'` : ""} } finally { … } }`;
  return (
    <div className="mx-auto max-w-4xl space-y-6">
      <div className="flex flex-wrap items-center gap-3">
        <Button variant="ghost" size="sm" onClick={() => onNavigate("/hosts")}><ArrowLeft className="h-4 w-4" />{t("agentGuidePage.backToHosts")}</Button>
        <Button size="sm" className="ml-auto" onClick={() => onNavigate("/hosts?add=agent")}><PlugZap className="h-4 w-4" />{t("agentGuidePage.addAnAgentHost")}</Button>
      </div>

      <Card>
        <CardHeader>
          <CardTitle className="text-xl">{t("agentGuidePage.connectingAServerWith")}</CardTitle>
          <CardDescription>{t("agentGuidePage.theAgentIsA")}</CardDescription>
        </CardHeader>
        <CardContent className="grid gap-3 sm:grid-cols-3">
          <Point icon={<Wifi className="h-4 w-4" />} title={t("agentGuidePage.noInboundPorts")} text={t("agentGuidePage.theServerOnlyNeeds")} />
          <Point icon={<ShieldCheck className="h-4 w-4" />} title={t("agentGuidePage.noServerPasswordsStored")} text={t("agentGuidePage.thePanelNeedsNo")} />
          <Point icon={<CheckCircle2 className="h-4 w-4" />} title={t("agentGuidePage.reconnectsByItself")} text={t("agentGuidePage.itReconnectsAfterNetwork")} />
        </CardContent>
      </Card>

      <Section title={t("agentGuidePage.n1BeforeYouStart")}>
        <ul className="space-y-2 text-sm">
          <Check>{t("agentGuidePage.aLinuxServerX86")}</Check>
          <Check>{t("agentGuidePage.youCanRunCommands")}</Check>
          <Check>{t("agentGuidePage.curlOrWgetIs")}</Check>
          <Check>{t("agentGuidePage.theServerCanReach", { url: origin, port: panelPort })}</Check>
          <Check>{t("agentGuidePage.theServerClockIs")}</Check>
        </ul>
        <p className="mt-3 text-xs text-muted-foreground">{t("agentGuidePage.checkFromTheServer")}</p>
        <Code value={`curl -s${https ? "k" : ""} -o /dev/null -w '%{http_code}\\n' ${origin}/agent/linux/install.sh`} />
        {https && <p className="mt-2 text-xs text-muted-foreground">{t("agentGuide.reachHttps")}</p>}
      </Section>

      <Section title={t("agentGuidePage.n2AddTheHost")}>
        <ol className="list-decimal space-y-2 pl-5 text-sm">
          <li>{t("agentGuidePage.openHostsAndClick")}</li>
          <li>{t("agentGuidePage.enterANameAnd")}</li>
          <li>{t("agentGuidePage.afterSavingAWindow")}</li>
        </ol>
        <p className="mt-3 text-sm text-muted-foreground">{t("agentGuide.sshConvert")}</p>
      </Section>

      <Section title={t("agentGuidePage.n3RunTheInstall")}>
        <p className="text-sm">{t("agentGuidePage.clickCopyCommandIn")}</p>
        <Code value={linuxCommand} />
        <p className="mt-2 text-xs text-muted-foreground">{t("agentGuide.sudoNote")}{https ? " " + t("agentGuide.selfSignedNote") : ""}</p>
        <p className="mt-3 text-sm">{t("agentGuidePage.theScriptThen")}</p>
        <ul className="mt-1 list-disc space-y-1 pl-5 text-sm text-muted-foreground">
          <li>{t("agentGuidePage.downloadsTheAgentMatching")}</li>
          <li>{t("agentGuidePage.registersWithTheOne")}</li>
          <li>{t("agentGuidePage.installsAndStartsThe")}</li>
          <li>{t("agentGuidePage.ifDockerIsRunning")}</li>
        </ul>
        <p className="mt-3 text-sm">{t("agentGuidePage.agentInstalledMeansIt")}</p>
      </Section>

      <Section title={t("agentGuidePage.optionalSettings")}>
        <p className="mb-3 text-sm text-muted-foreground">{t("agentGuidePage.addThemAfterEnv")}</p>
        <div className="overflow-x-auto">
          <Table>
            <TableHeader><TableRow><TableHead>{t("agentGuidePage.setting")}</TableHead><TableHead>{t("agentGuidePage.effect")}</TableHead></TableRow></TableHeader>
            <TableBody>
              <TableRow><TableCell className="font-mono text-xs">ALLOWED_ROOTS</TableCell><TableCell>{t("agentGuidePage.foldersTheFileManager")}</TableCell></TableRow>
              <TableRow><TableCell className="font-mono text-xs">WITH_DOCKER=no</TableCell><TableCell>{t("agentGuidePage.skipTheDockerBroker")}</TableCell></TableRow>
            </TableBody>
          </Table>
        </div>
      </Section>

      <Section title={t("agentGuide.windowsTitle")}>
        <ul className="space-y-2 text-sm">
          <Check>{t("agentGuide.windowsNeeds")}</Check>
        </ul>
        <p className="mt-3 text-sm">{t("agentGuide.windowsSteps")}</p>
        <p className="mt-3 text-sm">{t("agentGuide.windowsShape")}</p>
        <Code value={windowsCommand} />
        <p className="mt-3 text-sm">{t("agentGuide.windowsDone")}</p>
        <Code value="Get-Service ServerPanelAgent" />
      </Section>

      <Section title={t("agentGuidePage.n4CheckThatIt")}>
        <p className="text-sm">{t("agentGuidePage.inHostsTheServer")}</p>
        <Code value="systemctl status server-panel-agent-v8 server-panel-software-broker --no-pager" />
      </Section>

      <Section title={t("agentGuidePage.troubleshooting")} icon={<Wrench className="h-4 w-4" />}>
        <div className="space-y-2">
          <Faq q={t("agentGuidePage.theCommandFailsWith")}>
            {t("agentGuidePage.theServerCanT", { port: panelPort })}
          </Faq>
          <Faq q={t("agentGuide.faqTlsQ")}>{t("agentGuide.faqTlsA")}</Faq>
          <Faq q={t("agentGuide.faqSudoQ")}>{t("agentGuide.faqSudoA")}</Faq>
          <Faq q={t("agentGuidePage.theTokenIsReported")}>
            {t("agentGuidePage.theOneTimeToken")}
          </Faq>
          <Faq q={t("agentGuide.faqArchQ")}>{t("agentGuide.faqArchA")}</Faq>
          <Faq q={t("agentGuide.faqClockQ")}>{t("agentGuide.faqClockA")}</Faq>
          <Faq q={t("agentGuide.faqCertQ")}>{t("agentGuide.faqCertA")}</Faq>
          <Faq q={t("agentGuidePage.installedButThePanel")}>
            <span>{t("agentGuidePage.lookAtTheAgent")}</span>
            <Code value="journalctl -u server-panel-agent-v8 -n 50 --no-pager" />
            <span>{t("agentGuidePage.ifTheClockIs")}</span>
            <Code value="timedatectl set-ntp true && systemctl restart server-panel-agent-v8" />
          </Faq>
          <Faq q={t("agentGuidePage.aFolderDoesnT")}>
            {t("agentGuidePage.theAgentOnlyReaches")}
          </Faq>
          <Faq q={t("agentGuidePage.theServerWasReinstalled")}>
            {t("agentGuidePage.useReRegisterAgent")}
          </Faq>
        </div>
      </Section>

      <Section title={t("agentGuidePage.removingTheAgent")}>
        <p className="text-sm">{t("agentGuidePage.deleteOrDisableThe")}</p>
        <p className="mt-3 text-sm font-medium">Linux · root</p>
        <Code value={"systemctl disable --now server-panel-agent-v8 server-panel-software-broker server-panel-docker-broker 2>/dev/null\nrm -f /etc/systemd/system/server-panel-agent-v8.service /etc/systemd/system/server-panel-software-broker.service /etc/systemd/system/server-panel-docker-broker.service\nrm -rf /usr/local/libexec/server-panel-v8 /etc/server-panel-agent-v8\nsystemctl daemon-reload"} />
        <p className="mt-4 text-sm font-medium">{t("agentGuidePage.windowsAdministratorPowershell")}</p>
        <Code value={windowsUninstallCommand} />
        <p className="mt-2 text-xs text-muted-foreground">{t("agentGuidePage.theWindowsCommandRemoves")}</p>
      </Section>
    </div>
  );
}

export const windowsUninstallCommand = `& {
  $ErrorActionPreference = 'Stop'
  $admin = [Security.Principal.WindowsPrincipal][Security.Principal.WindowsIdentity]::GetCurrent()
  if (-not $admin.IsInRole([Security.Principal.WindowsBuiltInRole]::Administrator)) { throw 'Open PowerShell as administrator (right-click, Run as administrator) and run this command again.' }
  $dir = Join-Path $env:ProgramFiles 'ServerPanel\\Agent'
  foreach ($name in @('ServerPanelAgent', 'ServerPanelV4Agent', 'ServerPanelV8Agent')) {
    if (Get-Service -Name $name -ErrorAction SilentlyContinue) {
      Stop-Service -Name $name -Force -ErrorAction SilentlyContinue
      $null = & sc.exe delete $name
      # 1072: already marked for deletion (an open Services window holds it).
      if ($LASTEXITCODE -ne 0 -and $LASTEXITCODE -ne 1072) { throw "Could not remove the service $name (sc.exe exit $LASTEXITCODE)." }
    }
  }
  # Agent processes still running (desktop helpers in signed-in sessions) hold the files.
  Get-CimInstance Win32_Process | Where-Object { $_.ExecutablePath -and $_.ExecutablePath.StartsWith($dir, [StringComparison]::OrdinalIgnoreCase) } | ForEach-Object { Stop-Process -Id $_.ProcessId -Force -ErrorAction SilentlyContinue }
  $files = @(Get-ChildItem -LiteralPath $dir -Filter 'server-panel-*agent*.exe' -ErrorAction SilentlyContinue | ForEach-Object { $_.FullName }) + @(Join-Path $env:ProgramData 'ServerPanel\\Agent\\config.json')
  foreach ($file in $files) {
    for ($try = 1; Test-Path -LiteralPath $file -PathType Leaf; $try++) {
      try { Remove-Item -LiteralPath $file -Force } catch { if ($try -ge 10) { throw "Could not delete \${file}: $($_.Exception.Message)" }; Start-Sleep -Seconds 1 }
    }
  }
  Write-Output 'Agent removed.'
}`;

function Section({ title, icon, children }: { title: string; icon?: ReactNode; children: ReactNode }) {
  return (
    <Card>
      <CardHeader className="pb-3"><CardTitle className="flex items-center gap-2 text-base">{icon}{title}</CardTitle></CardHeader>
      <CardContent>{children}</CardContent>
    </Card>
  );
}

function Point({ icon, title, text }: { icon: ReactNode; title: string; text: string }) {
  return (
    <div className="rounded-lg border bg-muted/20 p-3">
      <p className="flex items-center gap-2 text-sm font-medium"><span className="text-primary">{icon}</span>{title}</p>
      <p className="mt-1 text-xs leading-5 text-muted-foreground">{text}</p>
    </div>
  );
}

function Check({ children }: { children: ReactNode }) {
  return <li className="flex gap-2"><CheckCircle2 className="mt-0.5 h-4 w-4 shrink-0 text-primary" /><span>{children}</span></li>;
}

function Faq({ q, children }: { q: string; children: ReactNode }) {
  return (
    <details className="group rounded-lg border px-3 py-2">
      <summary className="cursor-pointer select-none text-sm font-medium">{q}</summary>
      <div className="mt-2 space-y-2 text-sm text-muted-foreground">{children}</div>
    </details>
  );
}

function Code({ value }: { value: string }) {
  const { t } = useI18n();
  const { toast } = useToast();
  return (
    <div className="group relative mt-2">
      <pre className="overflow-x-auto whitespace-pre-wrap break-all rounded-md border bg-muted/40 p-3 pr-20 font-mono text-xs leading-5 text-foreground">{value}</pre>
      <Button type="button" size="sm" variant="outline" className="absolute right-2 top-2 h-7 px-2 text-xs" onClick={() => { void copyToClipboard(value).then(() => toast(t("agentGuidePage.copied")), () => toast(t("agentGuidePage.copyFailed"))); }}>
        <Copy className="h-3.5 w-3.5" />{t("agentGuidePage.copy")}
      </Button>
    </div>
  );
}

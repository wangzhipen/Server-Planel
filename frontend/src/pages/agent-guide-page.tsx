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

/** The Agent setup guide: everything an operator needs to connect a server
 * through the Agent, from prerequisites to troubleshooting. Linked from the
 * hosts page, the add-host dialog and the install-command dialog. */
export function AgentGuidePage({ onNavigate }: { onNavigate: (path: string) => void }) {
  const { t, tx } = useI18n();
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
        <Button variant="ghost" size="sm" onClick={() => onNavigate("/hosts")}><ArrowLeft className="h-4 w-4" />{tx("返回主机列表", "Back to hosts")}</Button>
        <Button size="sm" className="ml-auto" onClick={() => onNavigate("/hosts?add=agent")}><PlugZap className="h-4 w-4" />{tx("添加 Agent 主机", "Add an Agent host")}</Button>
      </div>

      <Card>
        <CardHeader>
          <CardTitle className="text-xl">{tx("Agent 接入指南", "Connecting a server with the Agent")}</CardTitle>
          <CardDescription>{tx("Agent 是装在被管理服务器上的一个小程序。它主动连回面板，面板通过它查看监控、打开终端、管理文件、软件和 Docker。整个过程只需要在服务器上执行一条命令。", "The Agent is a small program on the managed server. It connects out to the panel, and the panel uses it for monitoring, terminal, files, software and Docker. Setting it up takes one command on the server.")}</CardDescription>
        </CardHeader>
        <CardContent className="grid gap-3 sm:grid-cols-3">
          <Point icon={<Wifi className="h-4 w-4" />} title={tx("不用开放入站端口", "No inbound ports")} text={tx("服务器只需能访问面板地址，防火墙无需为面板放行任何入站端口，内网和 NAT 后的机器也能接入。", "The server only needs to reach the panel. No inbound firewall rule is needed, so machines behind NAT work too.")} />
          <Point icon={<ShieldCheck className="h-4 w-4" />} title={tx("不保存服务器密码", "No server passwords stored")} text={tx("面板不需要 SSH 密码或私钥。Agent 以受限服务运行，只能访问你允许的目录。", "The panel needs no SSH password or key. The Agent runs as a restricted service and only reaches the folders you allow.")} />
          <Point icon={<CheckCircle2 className="h-4 w-4" />} title={tx("断线自动重连", "Reconnects by itself")} text={tx("网络抖动或面板重启后会自动重连；面板主端口不通时可经 443 端口的中继通道连接。", "It reconnects after network blips or panel restarts, and can fall back to the relay on port 443 when the main port is blocked.")} />
        </CardContent>
      </Card>

      <Section title={tx("1. 准备条件", "1. Before you start")}>
        <ul className="space-y-2 text-sm">
          <Check>{tx("Linux 服务器（x86_64 或 arm64），使用 systemd（CentOS 7+/Rocky/Alma、Debian 10+、Ubuntu 18.04+ 等）。", "A Linux server (x86_64 or arm64) with systemd (CentOS 7+/Rocky/Alma, Debian 10+, Ubuntu 18.04+ and similar).")}</Check>
          <Check>{tx("能以 root 身份执行命令（root 登录或 sudo）。", "You can run commands as root (log in as root or use sudo).")}</Check>
          <Check>{tx("已安装 curl 或 wget。", "curl or wget is installed.")}</Check>
          <Check>{tx("服务器能访问面板：{url}（出站 TCP {port}）。如需中继兜底，还需能访问面板服务器的 443 端口。", "The server can reach the panel at {url} (outbound TCP {port}). For the relay fallback it also needs outbound port 443 to the panel server.", { url: origin, port: panelPort })}</Check>
          <Check>{tx("服务器时间基本准确（误差在几分钟内），否则安全校验会失败。", "The server clock is roughly right (within a few minutes), or the security checks fail.")}</Check>
        </ul>
        <p className="mt-3 text-xs text-muted-foreground">{tx("在服务器上先测一下能否访问面板，返回 200 即可：", "Check from the server that the panel is reachable; 200 means yes:")}</p>
        <Code value={`curl -s${https ? "k" : ""} -o /dev/null -w '%{http_code}\\n' ${origin}/agent/linux/install.sh`} />
        {https && <p className="mt-2 text-xs text-muted-foreground">{t("agentGuide.reachHttps")}</p>}
      </Section>

      <Section title={tx("2. 在面板中添加主机", "2. Add the host in the panel")}>
        <ol className="list-decimal space-y-2 pl-5 text-sm">
          <li>{tx("打开「主机」页，点击右上角「添加主机」。", "Open Hosts and click \"Add host\" at the top right.")}</li>
          <li>{tx("填写名称和服务器地址（IP 或域名，仅用于显示和识别），连接方式选择「Agent（推荐）」。", "Enter a name and the server address (IP or domain, used for display), and choose \"Agent (recommended)\".")}</li>
          <li>{tx("保存后会弹出「安装命令」窗口，里面有一条一次性安装命令，15 分钟内有效，只能使用一次。", "After saving, a window shows a one-time install command. It is valid for 15 minutes and works once.")}</li>
        </ol>
        <p className="mt-3 text-sm text-muted-foreground">{t("agentGuide.sshConvert")}</p>
      </Section>

      <Section title={tx("3. 在服务器上执行安装命令", "3. Run the install command on the server")}>
        <p className="text-sm">{tx("点击窗口里的「复制命令」，SSH 登录到目标服务器，粘贴执行。命令的格式如下（令牌等参数由面板自动填好，请勿手动拼写）：", "Click \"Copy command\" in that window, log in to the server over SSH and paste it. It looks like this (the panel fills in the token and IDs; don't type them by hand):")}</p>
        <Code value={linuxCommand} />
        <p className="mt-2 text-xs text-muted-foreground">{t("agentGuide.sudoNote")}{https ? " " + t("agentGuide.selfSignedNote") : ""}</p>
        <p className="mt-3 text-sm">{tx("脚本会自动完成：", "The script then:")}</p>
        <ul className="mt-1 list-disc space-y-1 pl-5 text-sm text-muted-foreground">
          <li>{tx("从本面板下载与面板版本一致的 Agent，并校验 SHA-256；", "downloads the Agent matching this panel's version and verifies its SHA-256;")}</li>
          <li>{tx("用一次性令牌向面板注册，换取这台服务器专属的连接凭据；", "registers with the one-time token and receives this server's own connection credential;")}</li>
          <li>{tx("安装并启动系统服务 server-panel-agent-v8 和 server-panel-software-broker（软件安装代理）；", "installs and starts the server-panel-agent-v8 and server-panel-software-broker (software installer) services;")}</li>
          <li>{tx("检测到 Docker 正在运行时，再安装受限的 Docker 代理 server-panel-docker-broker。", "if Docker is running, also installs the restricted Docker broker, server-panel-docker-broker.")}</li>
        </ul>
        <p className="mt-3 text-sm">{tx("看到「Agent installed」即安装完成，回到面板几秒内主机会显示为在线。", "\"Agent installed\" means it's done; the host shows as online in the panel within seconds.")}</p>
      </Section>

      <Section title={tx("可选参数", "Optional settings")}>
        <p className="mb-3 text-sm text-muted-foreground">{tx("把参数加在 env 后面、与 TOKEN_FILE 等并列即可，例如 … && $(command -v sudo) env WITH_DOCKER=no INSTALL_SCRIPT=… TOKEN_FILE=… sh \"$SP_INSTALL\"。", "Add them after env next to TOKEN_FILE, for example … && $(command -v sudo) env WITH_DOCKER=no INSTALL_SCRIPT=… TOKEN_FILE=… sh \"$SP_INSTALL\".")}</p>
        <div className="overflow-x-auto">
          <Table>
            <TableHeader><TableRow><TableHead>{tx("参数", "Setting")}</TableHead><TableHead>{tx("作用", "Effect")}</TableHead></TableRow></TableHeader>
            <TableBody>
              <TableRow><TableCell className="font-mono text-xs">ALLOWED_ROOTS</TableCell><TableCell>{tx("文件管理可以访问的目录，冒号分隔。默认 /var/www:/tmp:/var/log:/opt/server-panel/apps。例如要管理 /data，写 ALLOWED_ROOTS=/var/www:/tmp:/var/log:/opt/server-panel/apps:/data", "Folders the file manager may access, colon-separated. Default /var/www:/tmp:/var/log:/opt/server-panel/apps. To manage /data, use ALLOWED_ROOTS=/var/www:/tmp:/var/log:/opt/server-panel/apps:/data")}</TableCell></TableRow>
              <TableRow><TableCell className="font-mono text-xs">WITH_DOCKER=no</TableCell><TableCell>{tx("不安装 Docker 代理（面板中将不能管理这台机器的容器）。", "Skip the Docker broker (containers on this server can't be managed from the panel).")}</TableCell></TableRow>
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

      <Section title={tx("4. 确认接入成功", "4. Check that it worked")}>
        <p className="text-sm">{tx("在面板「主机」列表中，该主机状态为「在线」，点进去能看到实时监控即表示成功。也可以在服务器上检查服务状态：", "In Hosts the server shows as online and its page shows live metrics. On the server you can also check the services:")}</p>
        <Code value="systemctl status server-panel-agent-v8 server-panel-software-broker --no-pager" />
      </Section>

      <Section title={tx("常见问题", "Troubleshooting")} icon={<Wrench className="h-4 w-4" />}>
        <div className="space-y-2">
          <Faq q={tx("执行命令提示 curl: (7) / (28) 连接失败或超时", "The command fails with curl: (7) / (28), connection failed or timed out")}>
            {tx("服务器访问不到面板。请检查：面板地址和端口是否正确；面板服务器的云安全组/防火墙是否放行了 {port} 端口；被管理服务器是否限制了出站访问。", "The server can't reach the panel. Check the panel address and port, that the panel server's cloud security group or firewall allows port {port}, and that the managed server allows outbound traffic.", { port: panelPort })}
          </Faq>
          <Faq q={t("agentGuide.faqTlsQ")}>{t("agentGuide.faqTlsA")}</Faq>
          <Faq q={t("agentGuide.faqSudoQ")}>{t("agentGuide.faqSudoA")}</Faq>
          <Faq q={tx("提示令牌无效或已过期", "The token is reported invalid or expired")}>
            {tx("一次性令牌 15 分钟内有效且只能使用一次。在「主机」列表该主机的操作中点「重新注册 Agent」，获取新的安装命令后重新执行。", "The one-time token lasts 15 minutes and works once. In Hosts, use \"Re-register Agent\" on that host to get a new command and run it again.")}
          </Faq>
          <Faq q={t("agentGuide.faqArchQ")}>{t("agentGuide.faqArchA")}</Faq>
          <Faq q={t("agentGuide.faqClockQ")}>{t("agentGuide.faqClockA")}</Faq>
          <Faq q={t("agentGuide.faqCertQ")}>{t("agentGuide.faqCertA")}</Faq>
          <Faq q={tx("安装成功但面板里一直显示离线", "Installed, but the panel keeps showing it offline")}>
            <span>{tx("先查看 Agent 日志，最后几行通常会写明原因（网络不通、时间不准、凭据已被重新注册替换等）：", "Look at the Agent log; the last lines usually say why (network blocked, clock wrong, credential replaced by a re-registration and so on):")}</span>
            <Code value="journalctl -u server-panel-agent-v8 -n 50 --no-pager" />
            <span>{tx("如果服务器时间不准，校准后重启 Agent：", "If the clock is wrong, fix it and restart the Agent:")}</span>
            <Code value="timedatectl set-ntp true && systemctl restart server-panel-agent-v8" />
          </Faq>
          <Faq q={tx("文件管理里看不到某个目录", "A folder doesn't show up in the file manager")}>
            {tx("Agent 只能访问允许的目录。用新的 ALLOWED_ROOTS 重新执行一次安装命令（先「重新注册 Agent」获取新命令）即可调整。", "The Agent only reaches allowed folders. Re-run the install command with a new ALLOWED_ROOTS (get a fresh command with \"Re-register Agent\" first).")}
          </Faq>
          <Faq q={tx("服务器重装或想换一台机器", "The server was reinstalled, or the Agent should move to another machine")}>
            {tx("在「主机」中对该主机点「重新注册 Agent」，在新系统上执行新命令。旧的连接凭据会立即失效。", "Use \"Re-register Agent\" on the host and run the new command on the new system. The old credential stops working immediately.")}
          </Faq>
        </div>
      </Section>

      <Section title={tx("卸载 Agent", "Removing the Agent")}>
        <p className="text-sm">{tx("先在面板中删除或停用该主机，再在服务器本机、SSH 或远程桌面里执行下面的命令。不要用面板的终端执行：终端经由 Agent 连接，卸载到一半会断开。", "Delete or disable the host in the panel first, then run this on the server itself, over SSH or remote desktop. Not in the panel's terminal: it runs through the Agent and drops halfway through the removal.")}</p>
        <p className="mt-3 text-sm font-medium">Linux · root</p>
        <Code value={"systemctl disable --now server-panel-agent-v8 server-panel-software-broker server-panel-docker-broker 2>/dev/null\nrm -f /etc/systemd/system/server-panel-agent-v8.service /etc/systemd/system/server-panel-software-broker.service /etc/systemd/system/server-panel-docker-broker.service\nrm -rf /usr/local/libexec/server-panel-v8 /etc/server-panel-agent-v8\nsystemctl daemon-reload"} />
        <p className="mt-4 text-sm font-medium">{tx("Windows · 管理员 PowerShell", "Windows · Administrator PowerShell")}</p>
        <Code value={windowsUninstallCommand} />
        <p className="mt-2 text-xs text-muted-foreground">{tx("Windows 命令移除当前与旧版 Agent 服务，结束仍在运行的 Agent 进程，删除 Agent 程序（含升级留下的旧版本）及接入凭据；保留独立安装的 VNC 软件。需在「以管理员身份运行」的 PowerShell（5.1 或 7）中执行。重新接入需从面板获取新命令。不会删除网站、数据库、容器等业务数据。", "The Windows command removes current and legacy Agent services, ends Agent processes still running, and deletes the Agent programs (old versions left by upgrades included) and the enrollment credential. Separately installed VNC software is kept. Run it in PowerShell 5.1 or 7 opened with Run as administrator. Get a new command from the panel to reconnect. Business data is preserved.")}</p>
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
  const { tx } = useI18n();
  const { toast } = useToast();
  return (
    <div className="group relative mt-2">
      <pre className="overflow-x-auto whitespace-pre-wrap break-all rounded-md border bg-muted/40 p-3 pr-20 font-mono text-xs leading-5 text-foreground">{value}</pre>
      <Button type="button" size="sm" variant="outline" className="absolute right-2 top-2 h-7 px-2 text-xs" onClick={() => { void copyToClipboard(value).then(() => toast(tx("已复制", "Copied")), () => toast(tx("复制失败", "Copy failed"))); }}>
        <Copy className="h-3.5 w-3.5" />{tx("复制", "Copy")}
      </Button>
    </div>
  );
}

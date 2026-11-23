// The Agent setup guide: Windows install and the HTTPS details of the commands.
import { definePageMessages } from "@/i18n";

const zh = {
  phToken: "一次性令牌",
  phHost: "主机ID",
  phCert: "面板证书",
  selfSignedNote: "面板使用自签名 HTTPS 证书时，命令开头还会多一步：把面板证书写到 /tmp/server-panel-ca.pem，下载和 Agent 都只信任这张证书（curl --cacert、PANEL_CA_FILE），不会跳过校验。",
  reachHttps: "面板是 HTTPS 时，这条检查命令用了 -k 只测网络是否通；真正安装时会校验面板证书。",
  sudoNote: "命令会自动判断：有 sudo 就用 sudo，root 登录且系统没装 sudo（精简镜像）也能直接执行。",
  windowsTitle: "Windows 服务器",
  windowsNeeds: "Windows 10 / Windows Server 2016 及以上（x64），用「以管理员身份运行」打开 PowerShell（自带的 5.1 或 7 都可以）。",
  windowsSteps: "在面板添加主机时选择 Windows，复制弹出的安装命令，粘贴到管理员 PowerShell 执行。命令会下载安装脚本并校验 SHA-256，面板是自签名证书时只信任这张证书；系统代理连不到面板时会自动直连重试一次。",
  windowsShape: "命令的格式如下（令牌、证书和校验值都由面板填好，请勿手动拼写）：",
  windowsDone: "看到 Agent 服务启动即完成，面板中几秒内显示在线。服务名为 ServerPanelAgent，可用下面的命令查看：",
  faqTlsQ: "Windows 上报错「基础连接已经关闭：发送时发生错误」或「未能为 SSL/TLS 安全通道建立信任关系」",
  faqTlsA: "r426 之前生成的 Windows 安装命令在 PowerShell 5.1 里会出现前一个错误：请回到面板「重新注册 Agent」复制新命令再执行。新命令仍报错时，多半是本机的代理或安全软件拦截了到面板的 HTTPS 连接：把面板地址加入代理的直连（绕过）列表后重试。出现后一个错误说明证书不对：面板换过证书，需要重新复制命令。",
  faqSudoQ: "提示 sudo: command not found",
  faqSudoA: "新版命令已不再依赖 sudo：用 root 登录后重新复制面板里的命令执行即可。",
};

const en: typeof zh = {
  phToken: "one-time token",
  phHost: "host ID",
  phCert: "panel certificate",
  selfSignedNote: "When the panel uses a self-signed HTTPS certificate, the command starts with one more step: it writes the panel's certificate to /tmp/server-panel-ca.pem, and both the download and the Agent trust only that certificate (curl --cacert, PANEL_CA_FILE) instead of skipping the check.",
  reachHttps: "For an HTTPS panel this check uses -k to test the network only; the install itself verifies the panel's certificate.",
  sudoNote: "The command uses sudo when it is there, and also runs as is in a root shell on systems without sudo (minimal images).",
  windowsTitle: "Windows servers",
  windowsNeeds: "Windows 10 / Windows Server 2016 or later (x64). Open PowerShell with Run as administrator (the built-in 5.1 or 7 both work).",
  windowsSteps: "Choose Windows when adding the host, copy the install command it shows and paste it into the administrator PowerShell. It downloads the installer and checks its SHA-256; with a self-signed panel certificate it trusts only that certificate, and if the system proxy cannot reach the panel it retries once directly.",
  windowsShape: "It looks like this (the panel fills in the token, certificate and checksums; don't type them by hand):",
  windowsDone: "When the Agent service starts it's done; the host shows as online within seconds. The service is ServerPanelAgent:",
  faqTlsQ: "On Windows: \"The underlying connection was closed: An unexpected error occurred on a send\" or \"Could not establish trust relationship for the SSL/TLS secure channel\"",
  faqTlsA: "Windows install commands made before r426 fail with the first error in PowerShell 5.1: use \"Re-register Agent\" in the panel and run the new command. If a new command still fails, a proxy or security tool on the machine is usually blocking HTTPS to the panel: add the panel address to its bypass list and try again. The second error means the certificate does not match: the panel's certificate changed, so copy the command again.",
  faqSudoQ: "It says sudo: command not found",
  faqSudoA: "Current commands no longer need sudo: log in as root, copy the command from the panel again and run it.",
};

definePageMessages("agentGuide", zh, en);

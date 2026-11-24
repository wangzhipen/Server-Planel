// The Agent setup guide: Windows install and the HTTPS details of the commands.
import { definePageMessages } from "@/i18n";

const zh = {
  phToken: "一次性令牌",
  phHost: "主机ID",
  phCert: "面板证书",
  selfSignedNote: "命令先下载安装脚本并核对它的 SHA-256；面板使用自签名 HTTPS 证书时，命令还带着证书的 SHA-256（PANEL_CA_SHA256），脚本取回面板证书核对一致后，之后的下载和 Agent 都只信任这张证书。",
  sshConvert: "已经用「SSH 直连」添加的 Linux 主机，可以在主机详情里点「改用 Agent」：面板用保存的 SSH 连接执行同一条安装命令，成功后自动切换为 Agent 连接。",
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
  faqArchQ: "提示 not supported / systemd is required",
  faqArchA: "Agent 支持 x86_64 和 arm64 的 Linux，且需要 systemd。其他架构或不使用 systemd 的系统（如默认的 Alpine、容器内）请改用「SSH 直连」添加。",
  faqClockQ: "提示 This machine's clock is …s off the panel's",
  faqClockA: "服务器时间与面板相差超过 5 分钟，安全校验会失败。校准时间后（如 timedatectl set-ntp true，Windows 上 w32tm /resync）重新执行同一条命令即可：检查没通过时一次性令牌不会被消耗。",
  faqCertQ: "提示 certificate does not match 或 install.sh does not match",
  faqCertA: "取回的面板证书或安装脚本和命令里的校验值不一致：面板换过证书或升级过版本（请重新复制命令），或者本机和面板之间有代理在改写 HTTPS（请让面板地址直连）。",
};

const en: typeof zh = {
  phToken: "one-time token",
  phHost: "host ID",
  phCert: "panel certificate",
  selfSignedNote: "The command downloads the install script and checks its SHA-256 first. With a self-signed HTTPS certificate it also carries the certificate's SHA-256 (PANEL_CA_SHA256): the script fetches the panel's certificate, checks it, and from then on the downloads and the Agent trust only that certificate.",
  sshConvert: "A Linux host already added with Direct SSH can switch from its details: Switch to Agent runs the same install command over the saved SSH connection and moves the host to the Agent when it succeeds.",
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
  faqArchQ: "It says not supported / systemd is required",
  faqArchA: "The Agent runs on x86_64 and arm64 Linux with systemd. Add other architectures and systems without systemd (default Alpine, inside containers) with Direct SSH instead.",
  faqClockQ: "It says This machine's clock is …s off the panel's",
  faqClockA: "The server clock is more than 5 minutes off the panel's, so the security checks would fail. Correct the time (for example timedatectl set-ntp true, or w32tm /resync on Windows) and run the same command again: the one-time token is not used up when a check fails.",
  faqCertQ: "It says certificate does not match or install.sh does not match",
  faqCertA: "The panel certificate or install script it fetched does not match the checksum in the command: the panel changed its certificate or was updated (copy the command again), or a proxy between this machine and the panel rewrites HTTPS (let the panel address connect directly).",
};

definePageMessages("agentGuide", zh, en);

package market

import "strings"

// pkgApp is a distribution-package app: the version is whatever the host's
// repositories provide, reported after install.
type pkgApp struct {
	id, name, cat, zh, en, site string
	rhel, debian, alpine        string
	epel                        bool
	unit                        map[string]string // family -> unit; "" = no service
	noStart                     bool
	port                        int
	bin                         string
	config                      string
	req                         Req
	post                        string
}

func (p pkgApp) entry() Entry {
	packages := map[string]string{}
	query := map[string]string{}
	for family, value := range map[string]string{"rhel": p.rhel, "debian": p.debian, "alpine": p.alpine} {
		if value != "" {
			packages[family] = value
			query[family] = firstWord(value)
		}
	}
	r := recipe{Packages: packages, Query: query, Epel: p.epel, Bin: p.bin, Post: p.post}
	if len(p.unit) > 0 {
		r.Units = []Unit{{ByFamily: p.unit, NoStart: p.noStart}}
	}
	if p.port > 0 && !p.noStart {
		r.Port = true
		if r.Post != "" {
			r.Post += "\n"
		}
		r.Post += "PORT=" + itoa(p.port)
	}
	if p.bin != "" {
		r.Version = p.bin + " --version 2>&1 | head -n1"
		if strings.Contains(p.bin, " ") {
			r.Version = "{ " + p.bin + "; } 2>&1 | head -n1"
			r.Bin = firstWord(p.bin)
		}
	}
	if p.config != "" {
		r.Results = append(r.Results, `result config "`+p.config+`"`)
	}
	var ports []int
	if p.port > 0 {
		ports = []int{p.port}
	}
	families := []string{}
	for family := range packages {
		families = append(families, family)
	}
	req := p.req
	if len(req.Families) == 0 {
		req.Families = families
	}
	return Entry{ID: p.id, Name: p.name, Category: p.cat, Summary: p.zh, SummaryEn: p.en, Website: p.site, Kind: KindPackage,
		Ports: ports, Req: req, Verified: "repository GPG", recipe: r,
		Lines: []Line{{ID: "repo", Label: "系统仓库 / distribution", Fallback: []string{"repo"}}}}
}

func firstWord(s string) string {
	for i, r := range s {
		if r == ' ' {
			return s[:i]
		}
	}
	return s
}

func itoa(n int) string {
	if n == 0 {
		return "0"
	}
	var b [12]byte
	i := len(b)
	for n > 0 {
		i--
		b[i] = byte('0' + n%10)
		n /= 10
	}
	return string(b[i:])
}

var packageApps = []pkgApp{
	// network services
	{id: "httpd", name: "Apache HTTP Server", cat: "web", zh: "发行版仓库中的 Apache httpd（与 Nginx 同时安装时注意 80 端口）。", en: "Apache httpd from the distribution (mind port 80 next to Nginx).", site: "https://httpd.apache.org/", rhel: "httpd", debian: "apache2", alpine: "apache2", unit: map[string]string{"rhel": "httpd", "debian": "apache2", "alpine": "apache2"}, port: 80, bin: "httpd -v || apache2 -v", config: "/etc/httpd/conf/httpd.conf"},
	{id: "rabbitmq", name: "RabbitMQ", cat: "mq", zh: "AMQP 消息队列（发行版 / EPEL 仓库，含 Erlang 运行时）。", en: "AMQP broker from the distribution or EPEL, with Erlang.", site: "https://www.rabbitmq.com/", rhel: "rabbitmq-server", debian: "rabbitmq-server", epel: true, unit: map[string]string{"rhel": "rabbitmq-server", "debian": "rabbitmq-server"}, port: 5672, req: Req{MinMemoryMB: 1024}},
	{id: "openvpn", name: "OpenVPN", cat: "network", zh: "经典 SSL VPN；安装后需按需编写 server.conf 再启动 openvpn@server。", en: "Classic SSL VPN; write server.conf, then start openvpn@server.", site: "https://openvpn.net/", rhel: "openvpn", debian: "openvpn", alpine: "openvpn", epel: true, bin: "openvpn", config: "/etc/openvpn"},
	{id: "wireguard", name: "WireGuard", cat: "network", zh: "现代内核级 VPN 工具（wg / wg-quick）；内核 5.6+ 自带模块。", en: "Modern kernel VPN tools (wg / wg-quick); kernels 5.6+ include the module.", site: "https://www.wireguard.com/", rhel: "wireguard-tools", debian: "wireguard-tools", alpine: "wireguard-tools", epel: true, bin: "wg", config: "/etc/wireguard"},
	{id: "squid", name: "Squid", cat: "network", zh: "HTTP 正向代理与缓存。", en: "HTTP forward proxy and cache.", site: "http://www.squid-cache.org/", rhel: "squid", debian: "squid", alpine: "squid", unit: map[string]string{"rhel": "squid", "debian": "squid", "alpine": "squid"}, port: 3128, bin: "squid -v", config: "/etc/squid/squid.conf"},
	{id: "dnsmasq", name: "dnsmasq", cat: "network", zh: "轻量 DNS 缓存与 DHCP 服务（与 systemd-resolved 同时使用时注意 53 端口）。", en: "Lightweight DNS cache and DHCP (mind port 53 with systemd-resolved).", site: "https://thekelleys.org.uk/dnsmasq/doc.html", rhel: "dnsmasq", debian: "dnsmasq", alpine: "dnsmasq", unit: map[string]string{"rhel": "dnsmasq", "debian": "dnsmasq", "alpine": "dnsmasq"}, port: 53, bin: "dnsmasq", config: "/etc/dnsmasq.conf"},
	{id: "bind", name: "BIND 9", cat: "network", zh: "权威与递归 DNS 服务器（named）。", en: "Authoritative and recursive DNS server (named).", site: "https://www.isc.org/bind/", rhel: "bind bind-utils", debian: "bind9 bind9-utils", alpine: "bind", unit: map[string]string{"rhel": "named", "debian": "named", "alpine": "named"}, port: 53, bin: "named -v", config: "/etc/named.conf"},
	{id: "vsftpd", name: "vsftpd", cat: "network", zh: "安全的 FTP 服务器。", en: "Secure FTP server.", site: "https://security.appspot.com/vsftpd.html", rhel: "vsftpd", debian: "vsftpd", alpine: "vsftpd", unit: map[string]string{"rhel": "vsftpd", "debian": "vsftpd", "alpine": "vsftpd"}, port: 21, config: "/etc/vsftpd/vsftpd.conf"},
	{id: "samba", name: "Samba", cat: "network", zh: "Windows 文件共享（SMB/CIFS）。", en: "Windows file sharing (SMB/CIFS).", site: "https://www.samba.org/", rhel: "samba", debian: "samba", alpine: "samba", unit: map[string]string{"rhel": "smb", "debian": "smbd", "alpine": "samba"}, port: 445, bin: "smbd -V", config: "/etc/samba/smb.conf"},
	{id: "nfs", name: "NFS Server", cat: "network", zh: "Linux 网络文件系统服务端。", en: "Linux network file system server.", site: "https://linux-nfs.org/", rhel: "nfs-utils", debian: "nfs-kernel-server", alpine: "nfs-utils", unit: map[string]string{"rhel": "nfs-server", "debian": "nfs-server", "alpine": "nfs"}, port: 2049, config: "/etc/exports"},
	{id: "postfix", name: "Postfix", cat: "network", zh: "邮件传输代理（SMTP）。", en: "Mail transfer agent (SMTP).", site: "https://www.postfix.org/", rhel: "postfix", debian: "postfix", alpine: "postfix", unit: map[string]string{"rhel": "postfix", "debian": "postfix", "alpine": "postfix"}, port: 25, config: "/etc/postfix/main.cf"},
	{id: "chrony", name: "Chrony", cat: "network", zh: "NTP 时间同步服务。", en: "NTP time synchronisation.", site: "https://chrony-project.org/", rhel: "chrony", debian: "chrony", alpine: "chrony", unit: map[string]string{"rhel": "chronyd", "debian": "chrony", "alpine": "chronyd"}, bin: "chronyd -v", config: "/etc/chrony.conf"},
	{id: "keepalived", name: "Keepalived", cat: "network", zh: "VRRP 高可用与虚拟 IP；按需编辑配置后启动。", en: "VRRP high availability and virtual IPs; edit the config, then start it.", site: "https://www.keepalived.org/", rhel: "keepalived", debian: "keepalived", alpine: "keepalived", unit: map[string]string{"rhel": "keepalived", "debian": "keepalived", "alpine": "keepalived"}, noStart: true, bin: "keepalived -v", config: "/etc/keepalived/keepalived.conf"},
	{id: "fail2ban", name: "Fail2ban", cat: "security", zh: "根据日志自动封禁暴力破解来源。", en: "Bans brute-force sources found in logs.", site: "https://github.com/fail2ban/fail2ban", rhel: "fail2ban", debian: "fail2ban", alpine: "fail2ban", epel: true, unit: map[string]string{"rhel": "fail2ban", "debian": "fail2ban", "alpine": "fail2ban"}, bin: "fail2ban-client --version", config: "/etc/fail2ban/jail.local"},
	{id: "lynis", name: "Lynis", cat: "security", zh: "开源主机安全审计工具，检查系统加固项并给出建议；安全中心用它做基线检查。", en: "Open-source host security auditing; the Security Center uses it for hardening checks.", site: "https://cisofy.com/lynis/", rhel: "lynis", debian: "lynis", alpine: "lynis", epel: true, bin: "lynis show version"},
	{id: "clamav", name: "ClamAV", cat: "security", zh: "开源杀毒引擎（clamscan + freshclam 病毒库更新）；安全中心用它做病毒查杀。", en: "Open-source antivirus engine (clamscan + freshclam updates); the Security Center uses it for malware scans.", site: "https://www.clamav.net/", rhel: "clamav clamav-update", debian: "clamav clamav-freshclam", alpine: "clamav", epel: true, bin: "clamscan --version"},
	{id: "certbot", name: "Certbot", cat: "network", zh: "Let's Encrypt 证书申请与续期工具。", en: "Let's Encrypt certificate client.", site: "https://certbot.eff.org/", rhel: "certbot", debian: "certbot", alpine: "certbot", epel: true, bin: "certbot"},
	{id: "frr", name: "FRRouting", cat: "network", zh: "BGP/OSPF 等动态路由协议套件。", en: "Routing suite for BGP, OSPF and more.", site: "https://frrouting.org/", rhel: "frr", debian: "frr", alpine: "frr", unit: map[string]string{"rhel": "frr", "debian": "frr", "alpine": "frr"}, noStart: true, config: "/etc/frr"},
	{id: "node-exporter", name: "Node Exporter", cat: "monitoring", zh: "Prometheus 主机指标采集器（发行版 / EPEL）。", en: "Prometheus host metrics exporter (distribution or EPEL).", site: "https://prometheus.io/", rhel: "golang-github-prometheus-node-exporter", debian: "prometheus-node-exporter", alpine: "prometheus-node-exporter", epel: true, unit: map[string]string{"rhel": "node_exporter", "debian": "prometheus-node-exporter", "alpine": "node-exporter"}, port: 9100},
	{id: "zabbix-agent", name: "Zabbix Agent", cat: "monitoring", zh: "Zabbix 监控客户端（发行版 / EPEL）。", en: "Zabbix monitoring agent (distribution or EPEL).", site: "https://www.zabbix.com/", rhel: "zabbix-agent", debian: "zabbix-agent", alpine: "zabbix-agent", epel: true, unit: map[string]string{"rhel": "zabbix-agent", "debian": "zabbix-agent", "alpine": "zabbix-agentd"}, port: 10050, config: "/etc/zabbix/zabbix_agentd.conf"},
	{id: "docker-ce", name: "Docker CE", cat: "cloud", zh: "Docker 官方社区版（阿里云 docker-ce 仓库），含 Compose 插件；Docker 应用都依赖它。安装时会把能连通的镜像加速（docker.m.daocloud.io、mirror.ccs.tencentyun.com、第三方公共代理 dockerproxy.net）写入 /etc/docker/daemon.json，拉取的镜像会经过这些服务；已有 daemon.json 时保持不变，想用自己的镜像源可先写好它，或装完在容器页的镜像加速里修改。", en: "Official Docker CE (Aliyun docker-ce repository) with the Compose plugin; every Docker app needs it. Install writes the registry mirrors that answer (docker.m.daocloud.io, mirror.ccs.tencentyun.com and the third-party public proxy dockerproxy.net) to /etc/docker/daemon.json, so pulled images go through them; an existing daemon.json is kept, so write your own first or change it later under registry mirrors on the containers page.", site: "https://www.docker.com/", rhel: "docker-ce docker-ce-cli containerd.io docker-compose-plugin", debian: "docker-ce docker-ce-cli containerd.io docker-compose-plugin", unit: map[string]string{"rhel": "docker", "debian": "docker"}, bin: "docker", req: Req{Arch: amdArm, MinKernel: "3.10", MinMemoryMB: 1024}},
	{id: "git", name: "Git", cat: "tools", zh: "分布式版本控制。", en: "Distributed version control.", site: "https://git-scm.com/", rhel: "git", debian: "git", alpine: "git", bin: "git"},
	{id: "htop", name: "htop", cat: "tools", zh: "交互式进程查看器。", en: "Interactive process viewer.", rhel: "htop", debian: "htop", alpine: "htop", epel: true, bin: "htop"},
	{id: "tmux", name: "tmux", cat: "tools", zh: "终端复用器，断线后会话不丢失。", en: "Terminal multiplexer that survives disconnects.", rhel: "tmux", debian: "tmux", alpine: "tmux", bin: "tmux -V"},
	{id: "iperf3", name: "iperf3", cat: "tools", zh: "网络带宽测试。", en: "Network bandwidth testing.", rhel: "iperf3", debian: "iperf3", alpine: "iperf3", bin: "iperf3"},
	{id: "mtr", name: "mtr", cat: "tools", zh: "结合 ping 与 traceroute 的链路诊断。", en: "Path diagnostics combining ping and traceroute.", rhel: "mtr", debian: "mtr-tiny", alpine: "mtr", bin: "mtr"},
	{id: "tcpdump", name: "tcpdump", cat: "tools", zh: "命令行抓包工具。", en: "Command-line packet capture.", rhel: "tcpdump", debian: "tcpdump", alpine: "tcpdump", bin: "tcpdump"},
	{id: "nmap", name: "Nmap", cat: "tools", zh: "端口扫描与网络发现（仅限授权网络）。", en: "Port scanning and discovery (authorised networks only).", rhel: "nmap", debian: "nmap", alpine: "nmap", bin: "nmap"},
	{id: "sysstat", name: "sysstat", cat: "tools", zh: "iostat / sar / pidstat 性能统计。", en: "iostat, sar and pidstat.", rhel: "sysstat", debian: "sysstat", alpine: "sysstat", bin: "iostat -V"},
	{id: "jq", name: "jq", cat: "tools", zh: "命令行 JSON 处理器。", en: "Command-line JSON processor.", rhel: "jq", debian: "jq", alpine: "jq", epel: true, bin: "jq"},
	{id: "rsync", name: "rsync", cat: "tools", zh: "增量文件同步。", en: "Incremental file sync.", rhel: "rsync", debian: "rsync", alpine: "rsync", bin: "rsync"},
	{id: "lsof", name: "lsof", cat: "tools", zh: "查看进程打开的文件与端口。", en: "Lists open files and ports per process.", rhel: "lsof", debian: "lsof", alpine: "lsof", bin: "lsof -v"},
	{id: "vim", name: "Vim", cat: "tools", zh: "文本编辑器。", en: "Text editor.", rhel: "vim-enhanced", debian: "vim", alpine: "vim", bin: "vim"},
	{id: "net-tools", name: "net-tools", cat: "tools", zh: "ifconfig / netstat / route 等传统网络命令。", en: "ifconfig, netstat, route and friends.", rhel: "net-tools", debian: "net-tools", alpine: "net-tools", bin: "netstat"},
	{id: "dnsutils", name: "dig / nslookup", cat: "tools", zh: "dig / nslookup / host。", en: "dig, nslookup and host.", rhel: "bind-utils", debian: "dnsutils", alpine: "bind-tools", bin: "dig -v"},
	{id: "traceroute", name: "traceroute", cat: "tools", zh: "路由追踪。", en: "Route tracing.", rhel: "traceroute", debian: "traceroute", alpine: "traceroute", bin: "traceroute"},
	{id: "iftop", name: "iftop", cat: "tools", zh: "按连接实时查看网卡带宽。", en: "Live bandwidth per connection.", rhel: "iftop", debian: "iftop", alpine: "iftop", epel: true, bin: "iftop"},
	{id: "ncdu", name: "ncdu", cat: "tools", zh: "交互式磁盘占用分析。", en: "Interactive disk usage analyser.", rhel: "ncdu", debian: "ncdu", alpine: "ncdu", epel: true, bin: "ncdu"},
	{id: "tree", name: "tree", cat: "tools", zh: "以树状显示目录。", en: "Directory tree listing.", rhel: "tree", debian: "tree", alpine: "tree", bin: "tree"},
	{id: "unzip", name: "zip / unzip", cat: "tools", zh: "ZIP 压缩与解压。", en: "ZIP compression tools.", rhel: "zip unzip", debian: "zip unzip", alpine: "zip unzip", bin: "unzip"},
	{id: "sqlite3", name: "SQLite 3", cat: "database", zh: "轻量嵌入式关系数据库命令行工具与运行库。", en: "Lightweight embedded relational database CLI and library.", site: "https://www.sqlite.org/", rhel: "sqlite", debian: "sqlite3", alpine: "sqlite", bin: "sqlite3"},
	{id: "supervisor", name: "Supervisor", cat: "devops", zh: "经典进程守护与自动拉起管理工具（supervisord / supervisorctl）。", en: "Classic process control system (supervisord / supervisorctl).", site: "http://supervisord.org/", rhel: "supervisor", debian: "supervisor", alpine: "supervisor", epel: true, unit: map[string]string{"rhel": "supervisord", "debian": "supervisor", "alpine": "supervisord"}, bin: "supervisord", config: "/etc/supervisor/supervisord.conf"},
	{id: "ansible", name: "Ansible", cat: "devops", zh: "无代理 IT 自动化与批量主机编排工具。", en: "Agentless IT automation and multi-host configuration management.", site: "https://www.ansible.com/", rhel: "ansible", debian: "ansible", alpine: "ansible", epel: true, bin: "ansible", config: "/etc/ansible/ansible.cfg"},
	{id: "podman", name: "Podman", cat: "cloud", zh: "无守护进程 OCI 容器引擎，命令行兼容 Docker。", en: "Daemonless OCI container engine compatible with Docker CLI.", site: "https://podman.io/", rhel: "podman", debian: "podman", alpine: "podman", bin: "podman"},
	{id: "socat", name: "socat", cat: "network", zh: "多功能网络数据中继与端口转发瑞士军刀。", en: "Multipurpose relay for bidirectional TCP/UDP/Unix socket forwarding.", site: "http://www.dest-unreach.org/socat/", rhel: "socat", debian: "socat", alpine: "socat", bin: "socat -V"},
	{id: "rclone", name: "rclone", cat: "storage", zh: "支持 70+ 对象存储与云盘的命令行文件同步工具。", en: "Command-line file sync for 70+ cloud storage and S3 backends.", site: "https://rclone.org/", rhel: "rclone", debian: "rclone", alpine: "rclone", epel: true, bin: "rclone"},
	{id: "btop", name: "btop", cat: "tools", zh: "现代化终端系统资源监视器（CPU / 内存 / 磁盘 / 网卡 / 进程）。", en: "Modern terminal resource monitor for CPU, memory, disk, network and processes.", site: "https://github.com/aristocratos/btop", rhel: "btop", debian: "btop", alpine: "btop", epel: true, bin: "btop"},
	{id: "ripgrep", name: "ripgrep (rg)", cat: "tools", zh: "Rust 编写的超高速代码与日志全文检索命令行工具。", en: "Blazing-fast recursive text search CLI written in Rust.", site: "https://github.com/BurntSushi/ripgrep", rhel: "ripgrep", debian: "ripgrep", alpine: "ripgrep", epel: true, bin: "rg"},
	{id: "fzf", name: "fzf", cat: "tools", zh: "通用命令行交互式模糊搜索过滤器。", en: "General-purpose interactive command-line fuzzy finder.", site: "https://github.com/junegunn/fzf", rhel: "fzf", debian: "fzf", alpine: "fzf", epel: true, bin: "fzf"},
}

func packageEntries() []Entry {
	out := make([]Entry, 0, len(packageApps))
	for _, p := range packageApps {
		e := p.entry()
		if p.id == "docker-ce" {
			e.recipe.Repo = `case "$FAMILY" in rhel)
  if rpm -q docker >/dev/null 2>&1 || rpm -q docker-common >/dev/null 2>&1; then
    [ "$LINE" = replace ] || fail "已安装发行版 Docker（$(rpm -q docker 2>/dev/null)），请选择「替换旧版 Docker」 / a distribution docker is installed: use the replace option"
    step "替换系统自带的旧版 Docker / replacing the distribution Docker"
    docker ps --format '{{.Names}} {{.Image}} {{.Status}}' > "$STATE/docker-before-replace.txt" 2>/dev/null && info "containers before the replacement are listed in $STATE/docker-before-replace.txt"
    [ -d /etc/docker.distro-backup ] || cp -a /etc/docker /etc/docker.distro-backup 2>/dev/null
    systemctl stop docker docker.socket >/dev/null 2>&1
    yum remove -y -q docker docker-client docker-common docker-rhel-push-plugin >>"$WORK/packages.log" 2>&1 || { tail -n 20 "$WORK/packages.log"; fail "无法卸载旧版 Docker / cannot remove the old docker"; }
    info "removed the distribution Docker packages; /var/lib/docker is kept"
    tr -d ' \n\t' < /etc/docker/daemon.json 2>/dev/null | grep -qx '{}' && rm -f /etc/docker/daemon.json
  fi
  # The near mirror first; Docker's own servers when the host cannot reach
  # it (MK-02). The package manager talks to the source directly, so test
  # from the host itself.
  if curl -fsS -o /dev/null -m 20 https://mirrors.aliyun.com/docker-ce/linux/centos/gpg 2>/dev/null; then
    fetch /etc/yum.repos.d/docker-ce.repo https://mirrors.aliyun.com/docker-ce/linux/centos/docker-ce.repo || fail "无法下载 docker-ce.repo / cannot download docker-ce.repo"
    sed -i 's+download.docker.com+mirrors.aliyun.com/docker-ce+' /etc/yum.repos.d/docker-ce.repo
  elif curl -fsS -o /dev/null -m 20 https://download.docker.com/linux/centos/gpg 2>/dev/null; then
    info "mirrors.aliyun.com is not reachable from this host; using download.docker.com"
    fetch /etc/yum.repos.d/docker-ce.repo https://download.docker.com/linux/centos/docker-ce.repo || fail "无法下载 docker-ce.repo / cannot download docker-ce.repo"
  else
    fail "Docker 软件源连不上（mirrors.aliyun.com 和 download.docker.com 都无法访问） / the host cannot reach a Docker package source (mirrors.aliyun.com or download.docker.com)"
  fi
  # Docker publishes CentOS 7/8/9 builds only: other RHEL-family systems
  # (Alibaba Cloud Linux, Anolis, openEuler, Kylin, TencentOS…) use the
  # matching CentOS release instead of their own version number.
  case "$OSID" in
  centos|rhel|rocky|almalinux|ol|fedora) DREL=$ELV ;;
  alinux) if [ "$ELV" = 2 ]; then DREL=7; else DREL=8; fi ;;
  anolis|opencloudos|tencentos) if [ "$ELV" -ge 23 ] 2>/dev/null; then DREL=9; else DREL=$ELV; fi ;;
  *) DREL=8 ;;
  esac
  case "$DREL" in 7|8|9) ;; *) DREL=8 ;; esac
  [ "$OSID" = fedora ] || sed -i "s/\\\$releasever/$DREL/g" /etc/yum.repos.d/docker-ce.repo
  info "Docker CE repository: CentOS $DREL builds" ;;
debian)
  if dpkg -l docker.io 2>/dev/null | grep -q '^ii'; then
    [ "$LINE" = replace ] || fail "已安装发行版 docker.io，请选择「替换旧版 Docker」 / docker.io is installed: use the replace option"
    step "替换系统自带的旧版 Docker / replacing docker.io"
    systemctl stop docker docker.socket >/dev/null 2>&1
    DEBIAN_FRONTEND=noninteractive apt-get remove -y -q docker.io docker-compose >>"$WORK/packages.log" 2>&1 || fail "无法卸载 docker.io / cannot remove docker.io"
  fi
  pkg_install ca-certificates curl gnupg
  install -m 0755 -d /etc/apt/keyrings
  # Derivatives (UOS, Deepin, Kali, Mint…) use the Debian or Ubuntu builds
  # of the release they are based on.
  DOS=$OSID; DCODE=${VERSION_CODENAME:-}
  case "$OSID" in debian|ubuntu|raspbian) ;; *) case " ${ID_LIKE:-} " in *" ubuntu "*) DOS=ubuntu; DCODE=${UBUNTU_CODENAME:-$DCODE};; *) DOS=debian;; esac;; esac
  # The near mirror first; Docker's own servers when the host cannot reach
  # it (MK-02). apt talks to the source directly, so test from the host.
  DB=""
  for base in "https://mirrors.aliyun.com/docker-ce/linux/$DOS" "https://download.docker.com/linux/$DOS"; do
    if curl -fsS -o /dev/null -m 20 "$base/gpg" 2>/dev/null; then DB=$base; break; fi
  done
  [ -n "$DB" ] || fail "Docker 软件源连不上（mirrors.aliyun.com 和 download.docker.com 都无法访问） / the host cannot reach a Docker package source (mirrors.aliyun.com or download.docker.com)"
  case "$DB" in https://download.docker.com/*) info "mirrors.aliyun.com is not reachable from this host; using download.docker.com";; esac
  if [ -z "$DCODE" ] || ! curl -fsS -o /dev/null -m 20 "$DB/dists/$DCODE/Release" 2>/dev/null; then
    case $DOS in ubuntu) DCODE=jammy;; *) DCODE=bookworm;; esac; info "using the $DOS $DCODE build of Docker CE"; fi
  fetch /etc/apt/keyrings/docker.asc "$DB/gpg" || fail "无法下载 Docker 仓库密钥 / cannot download the Docker repository key"
  chmod a+r /etc/apt/keyrings/docker.asc
  echo "deb [arch=$(dpkg --print-architecture) signed-by=/etc/apt/keyrings/docker.asc] $DB $DCODE stable" > /etc/apt/sources.list.d/docker.list
  APT_UPDATED=0 ;;
esac`
			// The "replace" line swaps out a distribution Docker that is too
			// old for current images (CentOS 7's 1.13).
			e.Lines = append(e.Lines, Line{ID: "replace", Label: "替换旧版 Docker / replace an old Docker", Fallback: []string{"replace"}})
			// Docker Hub is often unreachable from mainland China: add the
			// registry mirrors that answer from this host, unless the
			// administrator already configured Docker.
			e.recipe.Post = `[ -f /etc/docker/daemon.json ] && tr -d ' \n\t' < /etc/docker/daemon.json | grep -qx '{}' && rm -f /etc/docker/daemon.json
if [ ! -s /etc/docker/daemon.json ]; then MIRRORS=""
  for m in https://docker.m.daocloud.io https://mirror.ccs.tencentyun.com https://dockerproxy.net; do c=$(curl -s -o /dev/null -m 6 -w '%{http_code}' "$m/v2/" 2>/dev/null); case "$c" in 200|401) MIRRORS="${MIRRORS:+$MIRRORS, }\"$m\"";; esac; done
  if [ -n "$MIRRORS" ]; then mkdir -p /etc/docker; printf '{\n  "registry-mirrors": [%s],\n  "log-driver": "json-file",\n  "log-opts": {"max-size": "20m", "max-file": "3"}\n}\n' "$MIRRORS" > /etc/docker/daemon.json; info "registry mirrors: $MIRRORS"
    [ $HAS_SYSTEMD = 1 ] && systemctl is-active docker >/dev/null 2>&1 && systemctl restart docker; fi
else info "keeping the existing /etc/docker/daemon.json"; fi
docker compose version >/dev/null 2>&1 && info "$(docker compose version | head -n1)"`
			e.recipe.Results = append(e.recipe.Results, `result config "/etc/docker/daemon.json"`, `docker compose version >/dev/null 2>&1 && result compose "$(docker compose version --short 2>/dev/null)"`)
			e.Req.MinMemoryMB = 512
			e.Sources = []string{"mirrors.aliyun.com"}
		}
		out = append(out, e)
	}
	return out
}

var catalog = func() []Entry {
	all := append([]Entry{}, languageEntries...)
	all = append(all, serverEntries...)
	all = append(all, packageEntries()...)
	all = append(all, cloudEntries...)
	all = append(all, stackEntries...)
	return append(all, dockerEntries()...)
}()

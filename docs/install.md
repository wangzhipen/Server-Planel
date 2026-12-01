# 安装

本文从一台空的 Linux 服务器开始，到在浏览器里登录面板、接入第一台主机、收到第一条通知为止。一条命令安装，其余按顺序做，大约 20～30 分钟。

## 1. 准备

| 项目 | 要求 |
|---|---|
| 系统 | 64 位 Linux（x86_64），使用 systemd，内核 3.10 以上：Ubuntu 20.04+、Debian 11+、Rocky/Alma 8+、OpenCloudOS 等 |
| 配置 | 建议 **2 核、4 GB 内存、40 GB 磁盘**。1–2 GB 内存可以用轻量安装；从源码编译时内存不够会临时建交换文件，装完自动删除 |
| 磁盘 | 从源码编译需要约 5 GB 空闲空间，装完自动清理；用发布包安装需要约 3 GB |
| 权限 | root，或能 `sudo` |
| 网络 | 能访问 Go 模块和 Docker 镜像的官方源，或国内镜像（自动选择） |
| 端口 | 对外开放面板端口（默认 **8443/TCP**）。被管理的服务器只需要能访问这个端口，不需要为面板开放任何入站端口 |

云服务器还要在安全组里放行面板端口。

## 2. 下载并解压

源码包（`server-panel-<版本>-source.tar.gz`）和发布包（`v<版本>.tar.gz`）都可以，安装方法一样。源码包在你的服务器上编译，发布包直接安装、更快。

```bash
tar -xzf server-panel-1.2.0-r470-source.tar.gz
cd server-panel-1.2.0-r470
```

也可以直接下载 Git 仓库的源码压缩包；它不含编译好的界面，安装程序会多下载 Node.js 来编译，约多用 2 GB 磁盘和 10 分钟。

### 核对下载的文件

安装程序开始前会自己核对包里的每个文件，有缺失或被改动就不安装，并列出是哪些文件；带官方签名的包还会核对签名（系统的 OpenSSL 低于 3.0 时只核对文件）。

要在解压之前就确认下载的文件来自官方，把同名的 `.sha256` 和 `.sha256.sig` 也下载下来，放在一起执行：

```bash
cat > server-panel.pub <<'EOF'
-----BEGIN PUBLIC KEY-----
MCowBQYDK2VwAyEABHsY0lS1XZoa9sOkVHeBRVEfk28AkVkkXAj/0Tw95t8=
-----END PUBLIC KEY-----
EOF
F=server-panel-1.2.0-r475-source.tar.gz
openssl pkeyutl -verify -pubin -inkey server-panel.pub -rawin -in "$F.sha256" -sigfile "$F.sha256.sig"
sha256sum -c "$F.sha256"
```

两条都成功（`Signature Verified Successfully` 和 `OK`）才解压。任何一条失败都不要安装，重新下载。

## 3. 一键安装

### 先检测，不安装（可选）

```bash
sudo bash install.sh --check
```

只核对安装包、检测服务器，不改动系统。每项前面：`✓` 满足，`!` 提醒（能装），`✗` 不满足（先解决），后面的 `→` 是解决办法。有 `✗` 时退出码是 1。除了系统和硬件，还会检测：

- **Docker**：是不是 Podman 冒充的、snap 装的、太旧或没有运行；
- **软件包管理器**：有没有装了一半的软件、正在进行的自动更新；
- **磁盘**：安装目录、Docker 目录和编译目录的空间，inode 是否用完，系统分区是否只读；
- **端口和其他面板**：面板端口被谁占用，是否装有宝塔、1Panel 等；
- **网络**：每一类需要下载的内容（系统软件、Docker、容器镜像、Go）至少有一个来源能连上，连不上时区分域名解析问题；
- **系统时间**：和网络时间差多少，差得多会导致证书和两步验证码失败。

正式安装前也会做同样的检测。

### 安装

```bash
sudo bash install.sh
```

安装程序会先检测服务器（系统和版本、架构、内核、虚拟化、systemd、cgroup、SELinux、内存磁盘、内核参数、Docker、防火墙），不满足条件时直接说明原因，不改动系统。然后依次询问，直接回车就用方括号里的默认值：

| 选项 | 说明 |
|---|---|
| 安装目录 | 默认 `/opt/server-panel`。换成例如 `/data/server-panel` 时，程序、数据、日志、数据库和监控历史都放在这个目录下 |
| 面板端口 | 默认 8443，可以用 443。被占用会要求换一个 |
| 管理员账号 | 默认 `admin` |
| 管理员密码 | 至少 10 位，同时有字母和数字，输入时不显示。直接回车则生成只显示一次的随机密码，首次登录必须修改 |
| 轻量安装 | 不装 guacd（浏览器远程桌面）和 Prometheus（监控历史），省约 300 MB 内存 |
| 内核参数 | inotify、文件句柄等偏低时，询问是否调高（写在 `/etc/sysctl.d/60-server-panel.conf`） |

之后全部自动完成：安装缺少的软件包和 Docker、编译面板（只用源码包时）、启动数据库、建表、启动面板、创建管理员、放行防火墙端口，最后打印地址、账号和证书指纹：

```
面板安装完成
  地址：     https://203.0.113.10:8443
  账号：     admin
  密码：     你刚才设置的密码
  证书指纹（浏览器首次打开会提示不安全，请核对后继续）：
    6C:F2:...
```

- **证书指纹**：面板默认用安装时生成的自签证书。浏览器第一次打开会提示"不安全"，在提示页查看证书，确认 SHA-256 指纹和这里打印的一致再继续。以后可以换成受信任的证书（见《用户手册 · 设置 · 系统》）。
- **中断或失败**：按提示解决后重新运行 `sudo bash install.sh`，会接着安装。完整日志在 `/var/log/server-panel-install.log`（不会记录密码）。
- **错过一次性密码或忘记密码**：`server-panel-admin reset-password admin`。

### 不提问的安装

```bash
sudo bash install.sh -y --dir /data/server-panel --port 9443 --admin-user boss --admin-password-file /root/pw
```

密码写在文件的第一行（`-` 表示从标准输入读取），不写则随机生成。其他选项：`--lite` 轻量安装，`--mirror cn|global` 指定下载源，`--no-tune` 不改内核参数，`--no-firewall` 不改防火墙，`--check` 只检测，`--no-verify` 不校验安装包（自己改过文件时用），`--lang en` 英文界面。`bash install.sh --help` 有完整说明。

### 升级

下载新版本，解压后同样运行 `sudo bash install.sh`。它识别出已安装的面板，编译（或直接使用发布包）后按《升级与回滚》里的流程升级：先备份数据库，升级后检查，失败自动恢复。

### 卸载

```bash
sudo bash install.sh --uninstall            # 停止并移除服务，数据保留，以后再装会接着用
sudo bash install.sh --uninstall --purge    # 连同数据库和全部数据彻底删除（要输入 DELETE 确认）
```

Docker 不会被卸载，其他程序可能在用。

## 4. 分步安装（可选）

要用已有的 PostgreSQL，或想自己控制每一步时，可以在发布包目录里分开执行：

```bash
bash deploy/deps/setup.sh --write-env       # Docker、PostgreSQL、guacd、Prometheus
RELEASE=$(cat VERSION) bash deploy/install.sh
```

`setup.sh` 会启动固定版本的官方镜像（按摘要核对），只监听 127.0.0.1，并把地址写进 `/etc/server-panel.env`；可以重复执行，已有的数据和密码会保留。`install.sh` 最后打印 `admin` 的一次性密码。

## 5. 首次登录

打开安装程序打印的地址，用管理员账号登录（一次性密码会先要求修改），然后进入**首次设置向导**，五步：

1. **账号安全**：修改密码，用手机验证器（Google Authenticator、Microsoft Authenticator、1Password 等）扫码开启两步验证。
2. **面板地址与证书**：确认以 HTTPS 打开，勾选「浏览器跳转到 HTTPS」。
3. **第一台主机**：见下一节。
4. **通知渠道**：见第 7 节。
5. **面板备份**：确认每日备份已开启；建议再加一个异地副本（对象存储或另一台机器）。

向导随时可以离开，之后在「设置 → 系统」顶部重新打开。

## 6. 接入第一台主机

被管理的服务器上装一个 Agent。Agent 主动连回面板，所以内网、NAT 后面的机器也能接入，面板不需要它的 SSH 密码。

1. 打开「主机」，点右上角「添加主机」。
2. 填名称和地址（只用于显示），连接方式选「Agent（推荐）」。
3. 复制面板给出的命令：
   - Linux：以 root 执行一条 `curl ... | bash` 命令；
   - Windows：以管理员身份打开 PowerShell，执行给出的命令。
4. 命令执行完，主机一般在 10 秒内显示「在线」。

先在被管理的服务器上确认能访问面板：

```bash
curl -k -s -o /dev/null -w '%{http_code}\n' https://面板地址:8443/health
```

返回 `200` 才能接入。不在线时，打开「主机 → Agent 接入指南」按提示排查，或看《故障排查》。

没法装 Agent 的机器可以选「SSH 直连」，填 SSH 账号和密码或私钥（加密保存）。面板要能访问这台机器的 SSH 端口；部分功能（例如 Agent 内置的屏幕共享）只在 Agent 主机上有。

## 7. 配置通知并发一条测试

1. 打开「设置 → 通知」，点「添加渠道」。
2. 选一种：钉钉、企业微信、飞书、邮件（SMTP）、Telegram、Bark、ntfy、Gotify、Server 酱或通用 Webhook。
3. 填机器人地址、签名密钥或邮箱服务器，点「保存并测试」。
4. 到对应的群或邮箱确认收到测试消息。

建议再把一个渠道设为**备用渠道**：其他渠道重试后仍发送失败的消息会转给它。

到这里安装就完成了。下一步可以看《用户手册》了解各个模块，或《备份、恢复与迁移》确认备份方案。

## 安装后的文件位置

| 位置 | 内容 |
|---|---|
| `/opt/server-panel/current` | 当前版本（指向 `releases/<版本>`） |
| `/opt/server-panel/releases/` | 已安装的版本，升级后保留最近两个 |
| `/opt/server-panel/backup/` | 每次升级前的数据库备份 |
| `/etc/server-panel.env` | 数据库地址、凭据加密密钥等，权限 600。**丢失加密密钥就无法解密已保存的主机凭据**，面板备份会包含它 |
| `/var/lib/server-panel/` | 面板数据：备份包、证书、升级状态等 |
| `/var/log/server-panel/` | 安装和升级日志 |

安装目录换成其他位置时，上面的路径不变，实际内容在该目录下的 `app`、`data`、`log`、`postgres`、`prometheus` 里（由 systemd 挂载）。

常用命令：

```bash
systemctl status server-panel        # 运行状态
journalctl -u server-panel -f        # 实时日志
server-panel-admin reset-password admin   # 忘记密码
server-panel-admin reset-mfa admin        # 手机丢了，关闭两步验证
server-panel-admin allow-all-addresses    # 地址白名单把自己挡在外面
server-panel-admin rotate-key             # 预演：更换主密钥会改动哪些数据（不改任何东西）
```

## 更换主密钥

`/etc/server-panel.env` 里的 `PANEL_CREDENTIAL_ENCRYPTION_KEY` 加密了所有保存的密码、私钥、AI 密钥、两步验证密钥和通知、备份凭据，也用来给审计日志签名。怀疑它泄露时（例如这个文件被别人读到过），按下面的步骤更换：

1. 先预演一次，看会改动哪些数据：`server-panel-admin rotate-key`
2. 停止面板：`systemctl stop server-panel`
3. 执行：`server-panel-admin rotate-key --apply`。所有数据在一个数据库事务里换成新密钥，审计日志链重新签名；新密钥写进 `/etc/server-panel.env`，不会显示在屏幕上；原来的文件保留为 `/etc/server-panel.env.before-key-rotation-时间`。
4. 启动面板：`systemctl start server-panel`，确认能登录、主机能连上、审计日志「完整性」显示正常。
5. 删除保留的旧文件，并重新做一次面板备份（旧备份里还是旧密钥）。

如果第 3 步报错，数据库不会有任何改动，面板照旧用原来的密钥启动。

## 常见问题

- **提示内存或磁盘不足**：加内存、清理磁盘，或改用发布包（不需要编译）和 `--lite`。
- **下载很慢或失败**：加 `--mirror cn` 或 `--mirror global` 指定下载源后重新运行，已下载的部分不会重复下载。
- **提示安装包不完整或被改动过**：重新下载并完整解压。自己改过源码时加 `--no-verify`。
- **Docker 装不上**：先按发行版的方法装好 Docker 和 compose 插件，再运行 `install.sh`，它会直接使用。
- **浏览器打不开**：检查云安全组和服务器防火墙是否放行面板端口；在服务器上执行 `curl -k https://127.0.0.1:面板端口/health` 确认面板本身正常。
- **想用自己的域名和证书**：先用 IP 装好，再到「设置 → 系统 → 面板访问与 HTTPS」上传证书，或用 DNS 验证自动申请 Let's Encrypt 证书。

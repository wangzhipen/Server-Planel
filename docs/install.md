# 安装

本文从一台空的 Linux 服务器开始，到在浏览器里登录面板、接入第一台主机、收到第一条通知为止。按顺序做大约 20～30 分钟。

## 1. 准备

| 项目 | 要求 |
|---|---|
| 系统 | 64 位 Linux（x86_64），使用 systemd：Ubuntu 20.04+、Debian 11+、Rocky/Alma 8+、CentOS 7、OpenCloudOS 等 |
| 配置 | 最低 **2 核、4 GB 内存、40 GB 磁盘**。面板、PostgreSQL 和 Prometheus 共用这台机器；低于最低配置能装，但安装程序和面板自检都会警告 |
| 权限 | root，或能 `sudo` |
| 网络 | 能访问 Docker 镜像源（安装依赖时拉取 PostgreSQL、guacd、Prometheus 镜像） |
| 端口 | 对外开放 **8443/TCP**（面板 HTTPS）。被管理的服务器只需要能访问这个端口，不需要为面板开放任何入站端口 |

云服务器还要在安全组里放行 8443。

## 2. 取得发布包

发布包是一个 `v<版本>.tar.gz` 文件（例如 `v1.0.0-2cd67a20-r369.tar.gz`），由发布方提供。上传到服务器后解压：

```bash
mkdir -p /root/server-panel && tar -xzf v1.0.0-2cd67a20-r369.tar.gz -C /root/server-panel
cd /root/server-panel
```

包里的 `SHA256SUMS` 记录了每个文件的校验和，安装程序会逐个核对。

## 3. 安装依赖（PostgreSQL、guacd、Prometheus）

```bash
bash deploy/deps/setup.sh --write-env
```

这一步会：

- 没有 Docker 时用系统的包管理器装上 Docker 和 compose 插件（这是唯一装到系统里的软件包）；
- 用固定版本的官方镜像启动 PostgreSQL 16、guacd 1.5.5（远程桌面）和 Prometheus 2.53（监控历史），全部只监听 127.0.0.1；
- 装好 `pg_dump` / `pg_restore` / `psql` 的包装命令，升级时用它们备份数据库；
- 把数据库、guacd、Prometheus 的地址写进 `/etc/server-panel.env`。

可以重复执行：已有的数据和密码会保留。

## 4. 安装面板

```bash
RELEASE=v1.0.0-2cd67a20-r369 bash deploy/install.sh
```

`RELEASE` 填发布包的版本名。安装程序会生成凭据加密密钥（只写在 `/etc/server-panel.env`，权限 600）、建好数据库表、启动 `server-panel` 服务，最后打印三样东西：

```
open:   https://<this server's address>:8443
        certificate SHA-256 fingerprint (check it on the browser's warning page):
        6C:F2:...
sign in: user admin, one-time password Xy3...
```

- **地址**：把 `<this server's address>` 换成服务器的公网 IP 或域名。
- **证书指纹**：面板默认用安装时生成的自签证书。浏览器第一次打开会提示"不安全"，在提示页查看证书，确认 SHA-256 指纹和这里打印的一致再继续。以后可以换成受信任的证书（见《用户手册 · 设置 · 系统》）。
- **一次性密码**：只显示这一次，24 小时内有效，第一次登录后必须修改。错过了或过期了，在服务器上执行 `server-panel-admin reset-password admin` 重新生成。

## 5. 首次登录

打开 `https://服务器地址:8443`，用 `admin` 和一次性密码登录。面板会先要求设置新密码，然后进入**首次设置向导**，五步：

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

- **安装时提示 `PANEL_DATABASE_URL must be a PostgreSQL URI`**：没有先执行第 3 步，或执行时没有加 `--write-env`。
- **提示 `an installation already exists`**：这台机器已经装过，用《升级与回滚》里的方法升级。
- **浏览器打不开**：检查云安全组和服务器防火墙是否放行 8443；在服务器上执行 `curl -k https://127.0.0.1:8443/health` 确认面板本身正常。
- **想用自己的域名和证书**：先用 IP 装好，再到「设置 → 系统 → 面板访问与 HTTPS」上传证书，或用 DNS 验证自动申请 Let's Encrypt 证书。

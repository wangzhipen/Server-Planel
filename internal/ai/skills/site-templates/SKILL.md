---
name: site-templates
description: 在服务器上从零搭一个网站（静态站、Node / Python / Go / PHP 应用），含目录、进程守护、反向代理和 HTTPS 的标准做法
---

# 建站模板

先弄清楚：站点类型、域名（有没有）、端口、运行用户、数据要不要持久化。问不清的先用只读工具查主机现状（已有的 nginx / caddy、占用的端口、已装的运行时），不要猜。

## 通用约定

- 代码放 `/srv/<站点名>`，属主是专门的运行用户（不要用 root 跑应用）。
- 配置和密钥放 `/srv/<站点名>/.env`（权限 600），不要写进仓库。
- 日志走 journald（systemd）或 `/var/log/<站点名>/`，配好轮转。
- 应用只监听 `127.0.0.1:<端口>`，由反向代理对外。

## 静态站

1. 构建产物放 `/srv/<站点名>/public`。
2. nginx：`root /srv/<站点名>/public; try_files $uri $uri/ /index.html;`（单页应用才要最后的回退）。
3. 静态资源加 `expires 30d`，HTML 不缓存。

## Node / Python / Go 应用

1. 用 systemd 守护：`/etc/systemd/system/<站点名>.service`，写 `User=`、`WorkingDirectory=`、`EnvironmentFile=`、`Restart=on-failure`。
2. Node：`npm ci --omit=dev` 后 `ExecStart=/usr/bin/node server.js`；Python：venv + gunicorn / uvicorn；Go：编译好的二进制。
3. `systemctl daemon-reload && systemctl enable --now <站点名>`，再 `systemctl status` 和 `curl -I 127.0.0.1:<端口>` 验证。

## PHP

php-fpm 单独一个 pool（`user=` 站点用户），nginx `fastcgi_pass unix:/run/php/<站点名>.sock;`。

## 反向代理和 HTTPS

1. nginx 站点配置放 `/etc/nginx/conf.d/<站点名>.conf`，改完 `nginx -t` 通过再 reload。
2. 有域名就用 certbot（`certbot --nginx -d 域名`）或 caddy 自动签证书；没有域名只开 HTTP 并告诉用户。
3. 防火墙只放 80 / 443。

## 收尾

- 验证：外部能打开、重启主机后服务能自动起来（`systemctl is-enabled`）。
- 把站点名、端口、目录、服务名记进项目记忆（memory_save，scope=workspace）。

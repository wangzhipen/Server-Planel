# Agent 安全说明

本文写给客户的安全团队，说明面板装在被管服务器上的 Agent 是什么、权限有多大、凭据放在哪里、怎么审计和卸载。适用版本：1.0.0 起。

## 一句话结论

通过面板，Agent 能在服务器上执行管理员级（root）的操作。面板只把这种能力交给面板里有权限的账号，每次操作都写进审计日志。因此，**面板本身的账号安全，就是这些服务器的安全边界**。请像保护 root 密码一样保护面板管理员账号：开启双因素认证，限制登录来源地址，使用 HTTPS。

## 装了什么

Linux 主机上会安装三个系统服务：

| 服务 | 运行身份 | 作用 |
|---|---|---|
| `server-panel-agent-v8` | 专用系统账号 `server-panel-v8-agent`：不能登录，没有家目录 | 连接面板、上报监控、接收任务。自身没有 root 权限。系统加固：`NoNewPrivileges`、`ProtectSystem=full`、`PrivateTmp`；只有自己的配置目录和软件缓存目录可写 |
| `server-panel-software-broker` | root | 替 Agent 执行需要 root 的操作：安装软件、写系统目录里的文件、运行已确认的命令、打开 root 终端。它只通过本机套接字接收 Agent 的请求，套接字只对 Agent 账号所在的组开放 |
| `server-panel-docker-broker` | root，不带任何内核能力（`CapabilityBoundingSet=` 为空） | 管理面板创建的容器。只接受白名单内的操作，不开放 Docker 套接字，也不需要把 Agent 加进 docker 组 |

程序在 `/usr/local/libexec/server-panel-v8/`，配置在 `/etc/server-panel-agent-v8/`。

Windows 主机上只有一个系统服务 `ServerPanelAgent`，以 LocalSystem 身份运行，程序在 `C:\Program Files\ServerPanel\Agent\`。

## 网络

- Agent **不监听任何端口**，只主动连接面板。
- 默认走 HTTPS。面板使用自签名证书时，安装命令里会带上这张证书，Agent 只信任它（证书固定），所以中间人无法冒充面板。
- 如果用明文 HTTP 接入，Agent 第一次心跳时，面板会告诉它 HTTPS 地址和证书，Agent 随后自动切换到 HTTPS。全部切换完成后，可以在「设置 → 系统 → 面板访问与 HTTPS」禁止明文 Agent 连接。
- 心跳间隔 15 到 60 秒，默认 20 秒。

## 凭据

- **接入令牌**：只能用一次，过期作废，只显示给面板管理员。
- **Agent 凭据**：接入成功后由面板签发，保存在 `/etc/server-panel-agent-v8/config.json`。文件属于 Agent 账号，权限 0600，其他普通用户读不到。
- **面板一侧**：面板里保存的 SSH 密码、私钥、DNS 和对象存储密钥，都用面板的加密密钥（`PANEL_CREDENTIAL_ENCRYPTION_KEY`，AES-256-GCM）加密后存进数据库，界面上不再显示明文。
- **怎么作废**：在面板里删除或停用主机，这台主机的 Agent 凭据立即失效。也可以「重新注册 Agent」，换发新的凭据。

## 能做什么，由谁决定

Agent 不会自己做任何事，所有操作都来自面板：

- **页面操作**：要求登录用户对这台主机有权限。面板有四种角色（管理员、运维、普通用户、只读），可以按主机授权。
- **高危操作**：删除数据、改防火墙、执行命令等，需要在界面上二次确认。
- **AI 助手**：读取类操作可以直接执行；会改动系统的操作必须由人确认，确认分两级，L2 和 L3。确认卡片只能由收到它的用户本人确认，只能用一次，过期作废；确认时会按用户当前的角色和主机权限重新检查。用户可以为自己的对话打开「自动执行」，这时 L2 改动不再弹卡片，直接执行，并在对话里标明；L3（删除等破坏性操作）始终要人确认。只读账号不能通过 AI 改动任何东西。
- **防火墙和 SSH 加固**：改动先备份。如果改完后面板连不回这台主机，规则在 2 分钟内自动恢复。

## 审计

- **面板审计日志**：每次操作都记录谁、何时、从哪个地址、对哪台主机、做了什么、结果如何，位置在「更多 → 操作审计」。
- **终端录像**：终端会话可以录像，并在面板里回放。
- **主机上**：可以用 `journalctl -u server-panel-agent-v8` 和 `journalctl -u server-panel-software-broker` 看到 Agent 和辅助服务的日志。

## 卸载

先在面板中删除或停用主机，再在服务器上以 root 执行：

```sh
systemctl disable --now server-panel-agent-v8 server-panel-software-broker server-panel-docker-broker 2>/dev/null
rm -f /etc/systemd/system/server-panel-agent-v8.service /etc/systemd/system/server-panel-software-broker.service /etc/systemd/system/server-panel-docker-broker.service
rm -rf /usr/local/libexec/server-panel-v8 /etc/server-panel-agent-v8
systemctl daemon-reload
```

卸载不会删除网站、数据库、容器等业务数据。Windows 的卸载命令见面板「主机 → Agent 接入指南 → 卸载 Agent」。

## 建议的加固清单

1. 面板管理员开启双因素认证（「设置 → 安全 → 管理员必须使用双因素认证」）。
2. 设置登录地址白名单。可选设置安全入口，未打开入口时登录页返回 404。
3. 使用受信任的 HTTPS 证书（Let's Encrypt 或自有证书），所有 Agent 切换后禁止明文 HTTP。
4. 按主机给同事授权，不共用管理员账号。
5. 定期查看操作审计，把审计日志纳入你们自己的日志平台。

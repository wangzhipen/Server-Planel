# V5 Phase 0：Linux Host Foundation

状态：`feature/v5-linux-product`，开发验收环境 `198.51.100.20`。本阶段不部署生产、不改变 V4.1 数据。

## 架构

```text
Linux Agent（只读 /proc、/etc、net.Interfaces、statfs）
        │ POST /agent/v4/inventory（定时上报，Agent credential）
        ▼
Panel agentInventory → authenticatedAgent + inventory capability → inventory.Service
        │
        ├── host_inventory（泛化 category/key/value）
        ├── Audit：host.inventory.discover / host.inventory.refresh（不含凭据）
        └── GET /api/v4/hosts/{hostId}/inventory（缓存）
            POST /api/v4/hosts/{hostId}/inventory（HostAccessResolver → purpose=inventory tunnel → Agent fresh collection）
                         │
                         └── Linux Host Overview（复用 V4 card/table/stats-grid）
```

监控仍由既有 Agent heartbeat/metrics 链路提供，Overview 同时读取 inventory 与现有监控页面；Panel 不通过 SSH 为 Agent 主机执行发现命令。Direct SSH 的 AES-256-GCM credential 存储与首次密码连接能力保持现有 `credentials.Resolver`，数据库只保存加密密文和 credential 引用。

## 数据模型

`host_inventory` 使用扩展型记录，避免为每个 Linux 指标增加列：

| 字段 | 说明 |
| --- | --- |
| `id` | UUID |
| `host_id` | 已存在的 Host 外键，Host 删除时级联 |
| `category` | `system`、`cpu`、`memory`、`disk`、`network`、`process` 等 |
| `key` | 分类内稳定键；`host_id/category/key` 唯一 |
| `value` | UTF-8 字符串；复杂值使用 JSON |
| `updated_at` | Agent 快照落库时间 |

一次 Agent 快照在事务内替换该 Host 的旧记录，避免页面看到半套数据；单次最多 2000 条、单值最多 1 MiB。

## Agent 协议

- `Identity.capabilities` 宣告 `inventory`、`monitoring`、`files`、`terminal`。
- Agent 使用固定的 `InventoryRequest` envelope 和已注册 credential 调用 `POST /agent/v4/inventory`；也响应 Panel purpose-bound `inventory` tunnel 的 `InventoryCommand{action:collect}`。
- Panel 返回 `InventoryResponse{success, accepted}`；刷新请求通过同一隧道返回新快照后再事务落库。未认证、错误 Host、未声明 `inventory` capability、坏 envelope 或超限数据均拒绝。
- Linux 采集器读取 hostname、发行版、kernel、架构、CPU、load、memory/swap、mount/statfs、网卡地址、路由、DNS、进程摘要、systemd/service 单元计数、Docker socket/安装状态和 rpm/dpkg 包管理器，并以 UTF-8 JSON 上报。
- Agent 没有任意命令参数；采集器不调用 shell，也不接受浏览器输入。

## 安全设计

- 浏览器 GET inventory 首先解析 session，再调用同一个 `HostAccessResolver`；admin 访问全部启用 Host，member 只能访问已授权 Host，越权返回 `403`。
- Agent endpoint 同时验证 envelope、Agent credential、Host ID、Agent connection mode、enabled 状态和已注册 `inventory` capability；旧 Agent/Windows Agent 不得写入 Linux inventory。
- 审计目标仅为 `source=agent`，消息不写入 password、token、credential、secret 或 authorization；credential 仍由 AES-256-GCM 服务端加密保存。
- 刷新数据不改变权限，不绕过 Host resolver，不向生产环境发送请求；页面只在已注册 Linux Agent 且 capability 已确认时显示。

## 验收证据

已真实连接开发 Linux 主机（未部署生产）：

- SSH TCP/密码接入：通过；`hostname=Yunzhiyuan-Ai`、`whoami=dapeng`、`pwd=/home/dapeng`。
- UTF-8 输出：通过；远端输出 `文本测试` 无乱码。
- 交叉编译 Linux Agent：通过；在目标机执行 `server-panel-agent inventory`，真实返回 Alibaba Cloud Linux 4、kernel `6.6.102-5.3.3.alnx4.x86_64`、4 cores、memory、`/` 与 `/opt` mount、eth0/IP、route、DNS、process/service/docker/package inventory。
- Panel/Agent request-response、首次 discovery audit 与 member Host 权限：通过 Go 测试；未部署正式 Agent 注册，因为本阶段测试主机没有指向开发 Panel 的注册环境。
- Overview：通过 Go 渲染测试；仅 Linux Agent Host 显示概览，页面读取 current metrics，并通过既有 history API 显示 1h history 点数；Direct/Windows Host 不显示 Linux inventory 区块。

## 验证范围

已执行：

- 定向 `go test`：`internal/inventory`、`internal/agentclient`、`internal/web`、`internal/migration`、`cmd/agent`、`cmd/panel`。
- Windows 主机上的 Linux 交叉 `go build ./cmd/agent`。

仓库级 `go test ./...`、`go vet ./...`、`go build ./...`、`CGO_ENABLED=1 go test -race ./...` 和全部 `web/static/js/*.js` 的 `node --check` 已通过；浏览器验收使用现有 V4 UI 运行时，不新增 CSS 体系。

浏览器端到端登录和已注册测试 Agent 页面验收仍为环境阻塞项；不把它标记为真实 PASS，也未触碰生产环境。

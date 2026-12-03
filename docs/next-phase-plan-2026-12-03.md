# 下一阶段开发与优化计划（2026-12-03，给 Claude duet）

本文给接手的 Claude duet / 云端会话使用。先读「工作规则」，再按「任务清单」的顺序做。每个任务独立开 PR，合并到 `main` 后由 GitHub Actions 自动部署。

## 一、现状

- **线上版本：** r477（本地 r476/r477 两批功能已合入 main）。
  - 面板地址：`https://113.44.208.126:8443`，自签证书。
  - 公开的 `/health` 只返回状态；版本号要通过 SSH 读取 `/opt/server-panel/releases/*/VERSION`。
- **r477 新增：**
  - 数据库：表浏览、SQL/CSV 导入、DDL 查看；MongoDB 管理（库、集合、用户）。
  - DNS：阿里云、腾讯云记录管理；DDNS。
  - 文件：分享链接、URL 下载到主机。
  - Docker：镜像构建、导出（save）、导入（load），以后台主机任务执行（`internal/hostjob`）。
  - 网络：WireGuard 服务端与客户端管理，可生成二维码（`internal/wgadmin`）。
  - 通知：短信、语音电话（阿里云、腾讯云）；Telegram 告警带「确认」按钮（getUpdates 长轮询）。
  - 修复：外部暴露面扫描（自签站点的路径探测、SPA 误报）；AI 验收探针（禁止访问回环和云元数据地址，404 不再算通过）。
- **远端已合入：**
  - #10、#11：CI 门禁，包括安装验收和升级演练。
  - #12：Agent 分批升级。
  - #13：OIDC/LDAP 单点登录。

## 二、工作规则（必须遵守）

### 1. 分支与发布

- 从最新的 `main` 拉分支，开 PR，squash 合并。
- 不要 force-push main，不要手动执行 `release3.sh`（Actions 会部署，手动执行会重复部署）。
- 每个 PR 在 `changelog.json` 顶部加一条记录，编号取远端最新 tag 的下一个 rN。
  - 格式为每项一行紧凑 JSON：`{"area":..., "zh":..., "en":...}`。
  - 只能用文本插入，不要整文件 `json.dump` 重写。

### 2. 本地检查

```
FULL=1 bash scripts/ci.sh > build/ci.log 2>&1
```

通过的标志：`build/ci-pass` 的内容等于 HEAD。它会依次跑 go vet、go test（含 desktop）、`tsc -b`、UI 规则和前端测试。

### 3. 接口契约

- 修改 `contracts/*.yaml` 后，执行 `go run ./cmd/contractgen` **两次**，再执行 `go test ./internal/contract/`。
- 类型只能用：`string`、`integer`、`boolean`、`object`、`any`、`string[]`、`object[]`，可加 `?` 表示可选。不能写 `array`。
- 新路由要在 `internal/web` 里登记 Route/Policy/Role，否则 web 测试会失败。

### 4. 前端

- 类型检查用 `npx tsc -b`。`tsc --noEmit -p .` 查不出 src 里的错误。
- 新文案通过 `definePageMessages` 放在 `frontend/src/i18n/pages/*.ts`，不要新增行内 `tx()`/`localize()`。
- 改完执行 `node scripts/i18n-catalog.mjs` 和 `go run ./cmd/manifestgen`。
- UI 规则（`frontend/scripts/ui-lint.mjs`）：新文件不允许出现以下写法：
  - 原生 `<input>/<select>/<button>`：改用 `components/ui` 里的 `Input`、`Checkbox`、`Select`、`PlainButton`。
  - 任意字号 `text-[11px]`。
  - hex 颜色。
  - 手写 tablist：改用 `TabBar`。
  - 原生 `<table>`。
  - 自写居中 `Loader2`：改用 `LoadingState`。
  - `window.confirm`：改用 `useConfirm`。

### 5. 后端文案与审计

- 后端的中文错误信息必须在 `frontend/src/errors/server-messages.ts` 里有英文翻译，`TestChineseServerMessagesHaveEnglish` 会检查。
- 新的审计动作要在 `frontend/src/pages/audit-named.ts` 里加标签。

### 6. 数据库

- 生产环境用 PostgreSQL，测试用 SQLite。
- 不要用 `rowid`、`INSERT OR IGNORE` 这类 SQLite 专有写法。
- 新接口上线后，要在线上实际调用一次确认可用。

### 7. 主机脚本

- 只用 POSIX sh。
- Agent 执行的脚本里不能出现字面 Tab，否则补全会卡住。
- 长任务用 `internal/hostjob` 的后台任务模式：setsid + nohup，日志末尾写 `__EXIT__ <code>`。

### 8. 安全

- 生产服务器只能用密钥 SSH，生产库只读。
- 新建密钥、令牌或修改生产配置，需要用户明确同意。
- 删除主机只能由用户来做。

### 9. 测试环境

- 只在自己创建的一次性测试虚拟机里装软件。
- 目标系统只有 Ubuntu 和 Rocky。
- 改了 `install.sh` 或 deploy 时，发布前要先跑 `run-vm.sh` 安装验收。

## 三、任务清单

### A. 线上实测 r477 新功能（优先）

r477 里这些功能只做了单元测试或部分虚拟机测试。请在 Ubuntu 24.04 和 Rocky 9 测试虚拟机上各测一遍，发现问题就修。

| # | 功能 | 测试要点 |
|---|---|---|
| A1 | 数据库 SQL 导入 | `.sql` 和 `.sql.gz`、大文件（>100 MB）、失败时错误信息可读；MySQL 和 PostgreSQL 都要测 |
| A2 | CSV 导入、DDL 查看 | 中文列名、带引号和换行的字段、编码 |
| A3 | MongoDB 管理 | 先安装 Mongo，再测建库、集合、用户、删除；系统库不可删 |
| A4 | DNS（阿里云、腾讯云） | 需要用户提供测试账号，没有就先做模拟服务器测试并标注「待真账号」 |
| A5 | DDNS | 公网 IP 变化后更新记录；IP 查询服务异常时的报错 |
| A6 | 文件分享链接 | 大文件流式下载（不能整文件读入内存）、过期、撤销 |
| A7 | URL 下载到主机 | 内网地址拦截（netguard）、大文件、断点 |
| A8 | Docker 构建、导出、导入 | 已在虚拟机测过 7/7；补测 Rocky 和 podman-docker 环境 |
| A9 | WireGuard | 已在虚拟机测过 18/18；补测客户端二维码导入手机后能连通 |
| A10 | Telegram 确认按钮 | 点击后告警变为已确认；非本聊天点击被拒绝；同一 bot 配了多个通道时不能重复轮询 |
| A11 | 短信、语音 | 需要用户账号；先用模拟服务器校验签名格式 |
| A12 | 站点调优、站点监控、站点迁移 | r476 之前就有的功能，但还没在线上做完整流程测试 |

### B. 待决定或待修复

- **B1 `internal/trial/hostguard.go`：** 目前没有任何调用方。二选一：
  - 删除它；
  - 或者把它接入试运行流程。接入前必须先修两处：
    - 定时器改用 `systemd-run --on-active`，否则 Agent 重启时它会跟着被杀；
    - 网络配置路径要兼容 Rocky：Rocky 没有 `/etc/netplan`，在 `set -e` 下会直接失败。

  **请先问用户再动。**
- **B2 产品定位与 SSO 冲突：** 面板定位是个人轻量版，早先的方向是不做 SSO，但 #13 已经加上了。确认 SSO 是否默认关闭、入口是否收在「高级」里，避免增加普通用户的界面复杂度。
- **B3 本地实验驱动：** 虚拟机测试驱动 `build/tmp/lab-r476/main.go` 不在版本库里。整理成 `scripts/` 下可复用的端到端测试脚本（先选 Docker 和 WireGuard），或接入 CI 的 Install workflow。

### C. 界面复查

以下条目代码已改，但还没在客户端里亲眼确认：U-08、U-09、U-10、U-12、MK-03、S-02（详见 `ops-review/inspection-2026-11/findings.md`）。同时检查 r477 的新页面：

- 数据库工具；
- DNS；
- Mongo；
- 分享与下载；
- Docker 任务对话框；
- WireGuard 卡片；
- 通知通道里的短信、电话、Telegram 字段。

检查项：

- 中英文切换；
- 窄窗口下的布局；
- 暗色主题；
- 空状态、加载、报错三种状态。

### D. 优化

1. **Docker 构建进度：** 现在通过轮询 status 拿最后一段日志，改为增量读取日志（按偏移量），前端实时追加显示。
2. **WireGuard：**
   - 支持导入主机上已有的 `wg0.conf`；
   - 单个 peer 的流量与最近握手时间做成小图；
   - 支持 IPv6 地址段。
3. **DDNS：**
   - 支持 IPv6（AAAA 记录）；
   - 多条记录批量更新；
   - 记录最近一次变更的历史。
4. **短信、电话：**
   - 同一手机号限频，例如 10 分钟内同一告警只打一次；
   - 展示当月发送次数，避免费用失控。
5. **Telegram：**
   - 同一 bot token 只启动一个轮询；
   - bot 已设置 webhook 时给出明确提示（getUpdates 会返回 409）。
6. **数据库导入：**
   - 导入前估算体积并检查磁盘剩余空间；
   - 失败时给出出错的行号或语句片段。
7. **分享链接：** 支持访问次数上限、可选密码，并记录访问日志。
8. **CI 速度：** 全量 CI 约 10 分钟。可以考虑把 desktop 测试（约 90 秒）和前端测试并行，或者 PR 上只跑改动部分。

## 四、交付要求

- 每个任务一个 PR。PR 描述写清楚：改了什么、怎么测的、哪些没测。
- 不要一次提交大量互相无关的改动。
- 合并后确认 Actions 部署成功：读取线上 VERSION，确认是新的 rN，并检查 `/health` 返回 200。
- 需要用户账号、密钥或生产配置变更的地方，停下来问用户。

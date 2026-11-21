# AI 助手升级为长时运行的 AI Agent：设计（2026-11-21）

> 目标：把面板里的 AI 助手从"能调工具的运维问答"升级成**能在绑定主机上长时间独立干活的编程 / 运维 Agent**——建站、写前后端、搭整条链路；读懂主机上已有的大项目；在面板里看改动、改代码、预览；对话可以跑几个小时，不会因为一次模型流中断就前功尽弃。
> 定位不变：个人轻量面板。不引入重组件，不做多人协作 IDE；界面保持安静，所有新东西都长在现有 AI 页面里。

---

## 〇、结论先看

1. **底子已经不差**：已有后台运行的 run（断线可重连、重启可续跑）、todo 清单驱动的长任务（最多 120 轮、2 小时）、对话摘要压缩、循环内工具结果裁剪、面板侧"项目"（多文件、预览、下载、一键部署成网站）、`host_exec` / `host_job_*` / `file_browse` / `config_read|edit` 等 90 多个工具，以及改动记录 + 撤销（A6）。
2. **"AI provider stream failed" 断掉整个任务的根因找到了**：整个 run 只有 **3 次**模型重试预算（`maxProviderRetries = 3`，跨所有轮次共享）；流在中途断开时直接返回 `ErrProviderOutcomeUnknown` 结束；SSE 里带 `error` 事件（如 overloaded）一律当成致命错误。长任务跑到第 60 轮，前面零星用掉 3 次重试，第 4 次抖动就结束了。
3. **缺的主要是四块**：
   - **代码工具**：没有面向代码库的工具（ripgrep、glob、按行读、精确替换、写文件、diff、git、构建 / 测试）。现有 `file_browse grep` 每文件最多 20 条、`config_read` 整文件上限 96 KB，读不了大项目。
   - **工作区**：面板"项目"存在数据库里，上限 5 MiB / 200 个文本文件，做不了真实的前后端项目；也没有"绑定主机上的某个目录让 AI 在里面干活"的概念。
   - **上下文**：预算是写死的字符数（约 10 万字符），和模型窗口无关；看不到"用了多少"。
   - **界面**：预览只能看静态页、不能编辑、没有改动列表和增删行数、没有上下文用量。
4. 设计核心是一个新概念：**工作区（Workspace）= 一台 Agent 主机 + 一个目录**。用户绑定一次，AI 在里面读写代码、跑构建测试、起预览，所有改动自动快照、可看 diff、可整体回滚；出了工作区仍按原来的 L2 / L3 确认规则走。
5. 分 **7 个批次（AG1–AG7）**，约 22–28 个工作日。AG1（流韧性）独立、价值最高，先做。Agent 端**不需要发新版**（全部用 POSIX sh + 现有 root broker / 文件通道实现）。
6. 需要你拍板的有 **9 个决定**（第十节），最关键的是：工作区内改文件是否免确认、构建测试命令的确认方式、是否允许引入 CodeMirror 编辑器依赖、后端预览走面板代理还是临时端口。

---

## 一、现状盘点

| 已有 | 位置 | 能力 | 缺口 |
|---|---|---|---|
| 后台 run | `internal/ai/run.go`、`run_store.go` | run 不依附 HTTP 请求；事件落库（`ai_runs` / `ai_run_steps` / `ai_run_events`）；页面刷新、换设备可接着看；面板重启后只读步骤自动续跑 | `runMaxDuration = 2h`；模型重试预算整 run 只有 3 次；没有"模型暂时不可用 → 暂停 → 自动恢复"的状态 |
| 长任务 | `long_task.go` | `todo_update` 清单；有未完成项时轮次自动加到最多 120 轮；禁止中途问"要不要继续"；瞬时错误 2/4/8/15/30 秒退避 | 120 轮对"建一个前后端项目"不够；`transientTries = 5` 是每轮的，但还要扣全局 3 次预算 |
| 流解析 | `stream.go`（2300 行）、`provider_tools.go`、`anthropic.go` | OpenAI 兼容 + Anthropic；工具调用截断重问、未知工具名重问、只思考不行动重问 | 流中途断开 → `ErrProviderOutcomeUnknown` 直接结束；SSE `error` 事件 → `"AI provider stream failed"` 直接结束；已输出的半段文字丢弃 |
| 上下文 | `context_builder.go`、`context_compress.go`、`summary_llm.go`、`long_task.go: shrinkLoopContext` | 对话级模型摘要（自动每几轮 + 手动"立即压缩"）；最近 4 条全量；循环内超过 16 万字符后裁剪早期工具结果；压缩统计 | 预算写死 `DefaultContextBudget`（system 16K / recent 48K / summary 7.6K … 字符），不随模型窗口变化；token 只是估算（CJK 0.7、其他 /4）；run 内没有"会话检查点"，续跑时靠重放 |
| 工具 | `internal/aitools`（30 个文件） | 主机 exec、后台 job、文件浏览 / 管理、配置读写 + 恢复、站点、证书、数据库、Docker、K8s、市场、备份、web 搜索 / 抓取等 90+ 个 | 没有代码库工具；`file_browse grep` 每文件 20 条且无上下文行；`config_read` 96 KB 上限；没有 git；没有结构化的"读懂主机"一次性盘点（`host_profile` 偏运维指标） |
| 面板项目 | `internal/ai/projects.go`、`aitools/projects.go`、`components/ai-project.tsx` | `project_write`（整写 / 追加 / 精确替换 / 删除）、`project_read`（按行）、`project_deploy`（装 nginx、建站、分块上传、主机内验证）；预览窗口：文件列表 + 沙箱 iframe（`/preview-frame`，无 same-origin）+ 只读代码 | 存在数据库：5 MiB / 200 个文件 / 单文件 1 MiB；只能预览静态页，后端不能跑；**不能编辑**；没有语法高亮；改完不会自动刷新；部署后再改要重新整包部署 |
| 改动记录 | `internal/ai/change.go`（A6）、LA7 恢复点 | 每个改动工具声明 Verify / Undo，记 `ai_changes`，卡片上可撤销 | 粒度是"一次工具调用"，没有按文件聚合的 diff 和 +/− 行数 |
| 主机执行 | `internal/hostexec` | `Run` / `RunRoot` / `RunStoppable`（可中止）、`ReadFile` / `WriteFile`（Agent 原子写、保留属主权限，96 KB）；Agent 走 root broker，Direct 走 SSH | 大文件读写要自己分块（`project_deploy` 已有 90 KB 分块 + sha256 校验的先例） |
| 前端 AI 页 | `pages/ai-assistant-page.tsx`、`pages/ai/*` | 会话列表、工具卡片、压缩按钮、用量 chip、确认弹窗、fan-out 表 | 没有右侧面板；没有改动文件列表；没有上下文用量条 |
| 桌面客户端 | `desktop/` | 内嵌面板 Web UI；客户端工具（CA2，本机单项操作，原生弹窗确认） | AI 页直接继承 Web 改动即可；无额外缺口 |
| 前端依赖 | `frontend/package.json` | 无代码编辑器 / 高亮库 | 编辑器要么自己写（textarea），要么引入 CodeMirror 6（需你同意装包） |

---

## 二、整体架构

```
用户 ──► AI 页（对话 │ 右侧面板：上下文 / 改动文件 / 清单 / 预览）
            │
            ▼
        Run（后台，落库，可暂停 / 恢复）
            │  每轮：上下文装配（按模型窗口）→ 模型流（带续传 / 重试）→ 工具执行
            ▼
        工具层 aitools
          ├─ 工作区工具 ws_* / code_* / git_* / run_*   ← 新增
          ├─ 主机盘点 server_inspect                    ← 新增
          ├─ 链路工具 service_setup / site_proxy / preview_* ← 新增（复用 website 操作）
          └─ 现有 90+ 工具（不变）
            │
            ▼
        hostexec（Agent root broker / 文件通道，POSIX sh）
            │
            ▼
        主机：工作区目录（git 仓库 或 面板快照目录）
```

**工作区（Workspace）**

- 定义：`(hostId, root)`，例如 `(web01, /srv/apps/shop)`。存 `ai_workspaces` 表：id、user_id、host_id、root、owner（目录属主）、git（是否仓库）、detected（语言 / 包管理器 / 构建脚本 JSON）、trusted_commands、created_at。
- 绑定：在 AI 页"选主机 → 选目录 / 新建目录"，或对话里 AI 调 `ws_open`（首次绑定一张 L2 卡片：说明 AI 会在这个目录里自由读写、跑哪些命令）。
- 限制：根目录不能是 `/`、`/etc`、`/usr`、`/var`、`/root`、`/home`（本身）、面板 / Agent 目录；不能跨越符号链接逃出根目录（所有路径先 `realpath` 再比对前缀）。
- 一个会话可以挂一个当前工作区；工作区可被多个会话复用。
- 面板侧"项目"保留：适合小型静态页 / 一次性页面；工作区用于真实项目。`project_deploy` 之外新增"把面板项目转成工作区"（上传到主机目录并绑定）。

**改动快照（工作区内改文件的安全网）**

- git 仓库：首次改动前记下 `HEAD` 和 `git stash create` 的快照提交（不改用户的 stash 栈，只建悬空提交并用 `refs/server-panel/ai/<runId>` 引用保住）。回滚 = 按文件 `git checkout <snap> -- file` 或整体还原。
- 非 git 目录：首次改某文件前，把原文件拷到 `<root>/.server-panel/snapshots/<runId>/`（同时写入 `.git/info/exclude` 或 `.gitignore` 不碰；目录对 web 不可达，见站点配置 deny）。新建文件记"原本不存在"。
- 每次改动写 `ai_ws_changes`：run_id、path、kind（edit / create / delete / move）、before_hash、after_hash、added、removed。右侧面板和 diff 都从这里来。
- 一键"撤销本次运行的全部改动" / 单文件撤销；与 A6 的 `ai_changes` 打通（工作区改动在改动记录里按 run 聚成一条）。

---

## 三、工具目录

约定：

- **L1**：不需确认，直接执行（只读，或工作区内有快照可回滚的改动——取决于决定 D1）。
- **L2**：确认卡片，用户点一次。
- **L3**：高危确认（红色卡片，需输入或二次确认）。
- 所有路径参数相对工作区根（也接受绝对路径，但必须落在根内）；结果统一上限 **32 KB**，超出截断并提示"缩小范围"；所有命令 `LC_ALL=C`、`timeout` 包裹、`nice -n 10`，POSIX sh，**脚本里不出现字面 tab**。
- 主机侧优先用 `rg`（ripgrep）/ `fd`，不存在时回落到 `grep -rIn` / `find`；`ws_open` 时探测并记住可用工具，不主动安装（可在盘点结果里建议安装）。
- 构建 / 运行类命令以**工作区目录属主**执行（`runuser -u <owner> --` 或 `su -s /bin/sh <owner> -c`），不以 root 跑用户代码；属主就是 root 时照常。

### 3.1 工作区

| 工具 | 输入 | 级别 | 主机侧实现 |
|---|---|---|---|
| `ws_open` | hostId, root, create?(bool) | 首次绑定 L2，已绑定 L1 | `realpath` 校验 + 黑名单；`stat -c %U` 取属主；探测 `.git`、`package.json`/`go.mod`/`pyproject.toml`/`requirements.txt`/`Cargo.toml`/`pom.xml`/`composer.json`/`Dockerfile`/`docker-compose.yml`、锁文件判断 npm/pnpm/yarn；读取 `package.json scripts`、`Makefile` 目标；`command -v rg fd git node npm go python3 docker`；文件数与体积（`find | wc`、`du -sh`，带超时） |
| `ws_list` | — | L1 | 面板 DB |
| `ws_summary` | maxFiles? | L1 | 一次性给出：目录树前两层、主要语言占比（按扩展名计数）、入口文件、构建 / 测试 / 运行命令、README 前 80 行、最近 10 条 git log。**读懂大项目的第一步** |

### 3.2 读代码（全部 L1）

| 工具 | 输入 | 主机侧实现 |
|---|---|---|
| `code_tree` | path?, depth(默认 3, ≤8), showHidden? | `rg --files` / `find -maxdepth`，默认忽略 `.git node_modules dist build target vendor .venv __pycache__ .next`，并尊重 `.gitignore`（rg 自带；find 时用 `git ls-files` 若是仓库） |
| `code_glob` | pattern（如 `src/**/*.tsx`）, limit(默认 300) | `rg --files -g`；回落 `find -path`；按修改时间排序 |
| `code_grep` | pattern, regex?, ignoreCase?, glob?, path?, context(0–5), filesOnly?, limit(默认 200) | `rg -n --no-heading -C n -m` / `grep -rIn -C n`；每行截 300 字符；结果按文件分组；默认排除密钥类文件（`*.pem *.key id_* .env*` 中的值打码） |
| `code_read` | path, startLine?, lines?(默认 400, ≤2000) | `awk 'NR>=a && NR<=b {printf "%6d  %s\n", NR, $0}'`，返回总行数；**无 96 KB 整文件上限**；二进制文件拒绝（`file -b --mime`） |
| `code_outline` | path 或 glob | 有 `ctags` 用 `ctags -x`；否则按语言正则抽函数 / 类 / 路由 / 导出（Go `^func`、TS `export (function|const|class)`、Python `^def|^class`、路由 `app\.(get|post)`、`@app.route` 等），只返回行号 + 签名 |
| `code_diff` | path?, against?(snapshot / HEAD / 某提交) | git：`git diff --stat` + `git diff -U3 -- path`；非 git：`diff -u snapshot file` |
| `code_find_def` | symbol | `rg -n "(func|function|class|def|const|let|var|type|interface)\s+symbol\b"`，再给 `code_grep` 引用位置 |

### 3.3 改代码

| 工具 | 输入 | 级别 | 主机侧实现 |
|---|---|---|---|
| `code_edit` | path, old, new, replaceAll?, expectedHash? | 工作区内 L1（D1）/ 外 L2 | 面板侧：分块读文件（`dd bs=64k skip=n | base64`，sha256 校验）→ 精确匹配 old（必须唯一，除非 replaceAll；不唯一时返回所有出现位置的行号）→ 计算新内容与 +/− 行数 → 分块写到同目录临时文件 → `sha256sum` 校验 → 保留属主权限 `chown --reference / chmod --reference` → `mv` 原子替换。首次改动前打快照。单文件上限 4 MiB |
| `code_multi_edit` | path, edits[{old,new,replaceAll}] | 同上 | 同上，所有替换按顺序在内存里做完再写一次；任一失败全部不生效 |
| `code_write` | path, content, append? | 同上 | 新建：`mkdir -p` 父目录（属主同工作区）；覆盖已有文件前要求本次 run 里读过它（防盲写，同 Claude Code 规则） |
| `code_move` | from, to | 工作区内 L1 / 外 L2 | `mv -n`；记录为 move |
| `code_delete` | path, recursive? | L2（递归目录 L3） | 移到 `<root>/.server-panel/trash/<runId>/`，可撤销；与 LA7 恢复点一致 |
| `ws_revert` | path? 或 all, runId | L2 | 从快照 / git 快照还原 |

### 3.4 git

| 工具 | 输入 | 级别 | 主机侧实现 |
|---|---|---|---|
| `git_status` | — | L1 | `git status --porcelain=v1 -b` + `git diff --numstat` |
| `git_log` | path?, limit(默认 20) | L1 | `git log --oneline --decorate -n` |
| `git_show` | rev, path? | L1 | `git show --stat` / `git show rev:path`（截断） |
| `git_blame` | path, startLine, lines | L1 | `git blame -L a,b --porcelain` 精简 |
| `git_commit` | message, paths? | 工作区内 L1（D6）/ L2 | 以属主身份 `git add -- paths && git commit -m`；作者用面板用户名 + `ai@server-panel.local`，消息尾部加 `Co-authored-by: Server Panel AI` |
| `git_branch` | name, from?, checkout? | L2 | `git switch -c`；工作区有未提交改动时拒绝切换 |
| `git_push` / `git_pull` | remote?, branch? | L2 | 对外发布，必须确认；凭据用主机上已有的，不在面板存 |

### 3.5 构建、测试、运行

| 工具 | 输入 | 级别 | 主机侧实现 |
|---|---|---|---|
| `run_command` | command, cwd?(相对根), timeoutSec(默认 300, ≤3600), background? | 见 D2：已信任命令 L1；新命令 L2，卡片上可勾"以后在这个工作区直接运行这条命令" | 以属主身份在工作区执行；短命令走 `RunStoppable`；`background=true` 或预计超过 1 分钟走 `host_job_start` 机制（jobId + 轮询），输出保留最后 64 KB；退出码 + 耗时 + 失败时自动截取首个错误块（`error|Error|FAIL|panic`） |
| `run_build` / `run_test` / `run_lint` | target?(脚本名) | 同上（取 `ws_open` 探测到的脚本，首次 L2） | 映射：`npm run build`、`go build ./...`、`go test ./...`、`pytest -q`、`cargo build` 等；测试输出解析出失败用例列表 |
| `deps_install` | — | L2 | `npm ci` / `pnpm i --frozen-lockfile` / `pip install -r` 进 `.venv` / `go mod download`；国内源问题不处理（主机自身网络） |

### 3.6 读懂服务器（全部 L1）

| 工具 | 输入 | 主机侧实现 |
|---|---|---|
| `server_inspect` | sections?: os, resources, services, ports, processes, web, docker, cron, runtimes, firewall | 一次 sh 脚本按段输出：`/etc/os-release`、`uname -r`、`nproc`、`free -m`、`df -hT`；`systemctl list-units --type=service --state=running`；`ss -ltnp`（端口 → 进程 → 工作目录 `readlink /proc/PID/cwd`）；`ps -eo pid,user,%cpu,%mem,etime,args --sort=-%mem | head`；nginx `nginx -T` 里的 `server_name / listen / root / proxy_pass` 摘要；`docker ps --format`；`crontab -l` + `/etc/cron.d`；`node -v go version python3 -V java -version php -v`；`ufw status / firewall-cmd --list-all`。复用 `host_profile` 已有的部分 |
| `server_app_map` | port? 或 domain? | 从域名 → nginx server → proxy_pass 端口 → 监听进程 → cwd → systemd unit / docker 容器 → 代码目录，一条链给出。**"线上这个站是哪份代码在跑"** |
| `service_status` | unit | `systemctl status` + `journalctl -u -n 80`（复用 `host_service_logs`） |

### 3.7 搭链路

| 工具 | 输入 | 级别 | 主机侧实现 |
|---|---|---|---|
| `service_setup` | name, command, cwd, env{}, user?(默认属主), restart? | L2 | 写 `/etc/systemd/system/sp-app-<name>.service`（`User=`、`WorkingDirectory=`、`EnvironmentFile=` 指向 `<root>/.server-panel/env/<name>`，权限 600），`daemon-reload && enable --now`，等 5 秒看 `is-active` + 监听端口；Undo = disable + 删 unit |
| `site_proxy` | domain, port?, upstream 或 staticDir, websocket? | L2 | 复用 `operations` 的 website create（与 `project_deploy` 同一路径）；验证同 `project_deploy` |
| `preview_start` | command?, port, kind(static / dev) | 首次 L2 | 见第四节；static 直接由面板读文件；dev 以属主身份后台跑 dev server，只监听 127.0.0.1 |
| `preview_stop` | — | L1 | 结束进程组 |
| `ws_deploy` | 目标（service 重启 / 静态目录同步 / docker compose up -d --build） | L2 | 按工作区类型组合上面的工具：构建 → 同步 / 重启 → 健康检查 → 失败自动回滚到上一个版本目录（静态站用 `releases/<ts>` + `current` 软链） |

### 3.8 其他

- `todo_update`（已有）：长任务清单，右侧面板展示。
- `context_note`（新）：AI 主动记"已经弄清楚的事实"（架构、约定、端口、命令），压缩时这些原样保留，不被摘要吃掉。L1，存 run 检查点。
- 现有 `host_exec` 不变：工作区工具覆盖不到的仍走它，确认规则不变。

---

## 四、编辑器与预览

### 4.1 界面

AI 页右侧面板里点"改动文件"中的任意文件，或工具卡片上的文件名，打开**工作区窗口**（大弹窗，桌面端可独立窗口）：

```
┌ 工作区：shop @ web01  /srv/apps/shop        [预览] [代码] [对比]   ⟳ 重建  ⤓ 下载  🚀 部署 ┐
├──────────────┬───────────────────────────────────────────────────────────┤
│ 文件树        │  标签页：src/App.tsx ● │ server/main.go                    │
│ ▸ src         │  ┌────────────────────────────────────────────────────┐ │
│   App.tsx  M  │  │ 1  import ...                                       │ │
│   api.ts   A  │  │ 2                                                   │ │
│ ▸ server      │  └────────────────────────────────────────────────────┘ │
│ 搜索（rg）    │  Ctrl+S 保存 · 冲突提示 · 未保存圆点                     │
└──────────────┴───────────────────────────────────────────────────────────┘
```

- **文件树**：懒加载（`code_tree` 同一后端接口），标记 M / A / D（本次 run 的改动）；顶部搜索框走 `code_grep`。
- **编辑器**：多标签；保存 = `PUT /ai/workspaces/{id}/files`（带 `expectedHash`，主机上文件被别人改过就提示"重新载入 / 覆盖"）；用户手改也记入改动列表（作者标"你"），AI 下一轮会被告知"用户改了这些文件"并在需要时重读。
- **对比**：选中文件看 run 开始前 vs 现在的并排 / 统一 diff。
- **预览**：见 4.2。保存后预览自动刷新；后端项目在保存后按"重建策略"自动执行（D2 的已信任构建命令）再刷新，失败在预览上方显示错误摘要和"让 AI 修复"按钮。
- 编辑器实现见 D3：CodeMirror 6（语法高亮、搜索、多光标、大文件流畅）或自写 textarea + 行号 + 轻量高亮。
- 面板侧"项目"共用这个窗口（数据源换成 `/ai/projects/{id}`），补上编辑和保存。

### 4.2 预览

| 类型 | 做法 | 安全 |
|---|---|---|
| 面板项目（静态） | 现有 `/preview-frame` 沙箱 iframe（无 allow-same-origin），HTML 内联 CSS / JS / 图片（已有 `buildPreview`） | 不变 |
| 工作区静态站 / 构建产物 | 面板新增 `/ai-preview/{token}/...`：按路径从主机读文件返回（经 Agent 文件通道，带缓存），`dist/` 或 `publicDir` 为根 | 见下 |
| 工作区后端 / dev server | `preview_start` 在主机上以属主身份起 dev server（只监听 127.0.0.1:端口）；面板 `/ai-preview/{token}/...` 通过 **Agent 隧道（agenttunnel 已有 TCP relay）反向代理**到该端口，支持 WebSocket（热更新） | 见下 |

预览安全（D4 推荐方案）：

- 预览 URL 带一次性 token（绑定用户 + 工作区，2 小时过期），**不带面板会话 cookie 也能访问**，面板会话 cookie 设置了 `Path` 限制且预览响应剥离 `Set-Cookie` 到面板路径。
- iframe 继续 `sandbox="allow-scripts allow-forms allow-modals allow-popups"`，**不给 allow-same-origin**，被预览应用无法读面板页面和 API。
- 预览响应加独立 CSP（`frame-ancestors` 只允许面板自身），并在新标签打开时也能用（token URL）。
- 代价：被预览应用自身的 cookie / localStorage 在无 same-origin 沙箱里不可用。需要登录态的应用可以"在新标签打开"（同样带 token，走独立子路径；面板是 IP + 端口访问、没有子域名，这是唯一的折中，见 D4）。

---

## 五、上下文管理

### 5.1 按模型定预算

- 新增 `model_window.go`：按模型族给出上下文窗口与输出上限（Claude 系列 200K，GPT-4o / 4.1 128K–1M，DeepSeek 64K / 128K，Qwen 32K–128K，GLM 128K，Kimi 128K–256K，未知 32K）；**服务商设置里可按模型手填覆盖**（管理员）。
- 预算 = 窗口 × 0.75 − 本轮输出上限 − 工具 schema 估算；按比例分给 system / 摘要 / 记忆 / 证据 / 最近消息（代替写死的 `DefaultContextBudget`；小模型仍不低于现在的值，大模型可放宽）。
- token 计数：继续用估算，但用服务商每轮返回的 `usage.prompt_tokens` **校准**（记住每个模型"估算 / 实际"的比值），右侧面板显示的是校准后的数字。

### 5.2 自动压缩（分三层）

1. **run 内工具结果折叠**（每轮）：超过预算 50% 时，较早轮次的工具结果替换为一行摘要（工具名、参数要点、结论、是否失败；文件读取只保留"读过 path:a–b"），代替现在按 16 万字符的固定阈值。已经替换的不再展开。
2. **run 内滚动摘要**（超过 75%）：把最早的若干轮（保留最近 6 轮全量）交给模型写"工作摘要"：目标、已完成、关键发现、改过的文件、未决问题、下一步。摘要 + `todo` + `context_note` 事实 + 改动文件列表组成**检查点**，存 `ai_run_checkpoints`。
3. **对话级摘要**（已有，跨 run）：沿用 `summary_llm`，触发条件改为按 token 比例。

压缩时在对话里插一条安静的提示（"已整理上下文：约 142K → 38K tokens"），右侧面板的用量条同步回落。手动"立即压缩"保留。

### 5.3 检查点与续跑

- 每次滚动摘要、每 10 轮、每次 todo 状态变化都写检查点（摘要、todo、事实、改动列表、最后一轮的模型消息尾部）。
- run 因任何原因中断后续跑（重启、暂停恢复、用户点"继续"），从**最新检查点 + 之后的事件**重建上下文，不再从头重放。
- 写给模型的提示里明确：检查点里列出的文件内容可能已过期，改之前先 `code_read`。

---

## 六、流韧性（长时间运行不中断）

### 6.1 重试预算重做

| 现在 | 改为 |
|---|---|
| 整 run 共享 3 次重试 | **每轮** 6 次（成功一轮即重置）；整 run 上限 60 次，防止死循环烧钱 |
| 流中途断开 → `ErrProviderOutcomeUnknown` 结束 | 见 6.2 续传 |
| SSE `error` 事件 → 结束 | 解析错误类型：`overloaded` / `rate_limit` / `server_error` / `timeout` 视为瞬时，退避后重试；`invalid_request`（上下文过长）触发一次强制压缩后重试；鉴权 / 余额不足才结束 |
| HTTP 429/5xx 每轮 5 次 | 保留，退避 2→4→8→15→30→60 秒，遵守 `Retry-After`（上限 2 分钟） |

### 6.2 断流续传

- 已收到的文字 / 思考增量按轮缓存。断流时：
  - **还没开始工具调用**：重发请求，并把已收到的文字作为 assistant 前缀（Anthropic 支持 assistant 预填；OpenAI 兼容接口用"上一段回答在此中断，请从'……末尾 200 字'之后继续，不要重复"），前端不重复显示已有文字。
  - **工具调用 JSON 只收到一半**：丢弃这一半（尚未执行任何工具，安全），整轮重问。
  - **工具调用已完整收到**：直接执行（断开发生在 `[DONE]` 前但调用已完整，视为成功）。
- 这三种情况都不再计为"失败"，只计入重试次数。

### 6.3 暂停与自动恢复

- 一轮的重试用完后，run 不结束，进入新状态 **`paused_provider`**：右侧面板和对话里显示"模型服务暂时不可用，1 分钟后自动重试（第 2/8 次）· 立即重试 · 换用备用模型 · 停止"。
- 自动恢复间隔 1、2、5、10、15、30 分钟……最多累计 **2 小时**；面板重启后由 run_store 的续跑逻辑接管（`paused_provider` 视为可自动续跑，因为暂停时没有执行中的改动）。
- 配了备用服务商（已有 `reserveProviderFallback`）时，第 2 次暂停起自动切换，切换在对话里明示。

### 6.4 上限调整

| 项 | 现在 | 建议（D7） |
|---|---|---|
| `runMaxDuration` | 2 小时 | 8 小时（工作区任务）；普通问答仍 2 小时 |
| `maxTaskRounds` | 120 | 400（工作区任务） |
| 单轮工具并发 | 不变 | 不变 |
| 月预算 | 不变 | 不变，run 内显示"本次已用 ≈ X tokens / ≈ ¥Y" |

### 6.5 测试

- 用 `httptest` 假服务商注入：第 N 轮中途断流、SSE `error: overloaded`、半个工具调用、连续 429、上下文过长 400；断言 run 继续、文字不重复、工具不重复执行。
- 面板重启模拟：`paused_provider` 状态的 run 重启后自动续跑。

---

## 七、右侧面板

AI 页宽屏（≥1280px）时对话右侧出现可收起的窄栏（320px），窄屏时变成顶部按钮打开的抽屉。只在会话有工作区或有长任务时默认展开，普通问答默认收起——保持安静。

```
┌ 上下文 ───────────────────────┐
│ ████████░░░░  96K / 200K (48%) │
│ 已压缩 2 次 · 下次约在 150K     │
│ [立即压缩]                     │
├ 任务清单 ─────────────────────┤
│ ✓ 读懂现有结构                 │
│ ● 写后端接口                   │
│ ○ 前端页面  ○ 部署和验证        │
├ 改动的文件（7）   +412 −58 ───┤
│ M src/App.tsx        +120 −14  │
│ A server/api.go      +210      │
│ D old/legacy.js           −44  │
│  …点击打开编辑器 / 对比         │
│ [全部撤销] [提交到 git]         │
├ 运行状态 ─────────────────────┤
│ 运行中 · 第 63 轮 · 47 分钟     │
│ 本次 ≈ 1.2M tokens             │
│ 预览：运行中 :5173  [打开]      │
└───────────────────────────────┘
```

- 数据来源：run 事件流新增 `context` 事件（每轮发：估算 / 校准 tokens、窗口、压缩次数）、`ws_change` 事件（每次改动：path、kind、+/−），前端增量更新；刷新页面时从 `GET /ai/runs/{id}/panel` 一次取齐。
- 改动列表按文件聚合（同一文件多次改动合并成一行，+/− 为相对 run 开始前的净值）。
- 桌面客户端：内嵌 Web UI 自动获得；额外提供"在本机编辑器打开"（已有 `localedit.go` 的远程文件本地编辑能力可复用，作为可选入口）。
- 所有新文案走 i18n 目录。

---

## 八、建站 / 复杂项目的完整链路（AI 的工作方式）

系统提示新增"工作区模式"段落（仅当会话挂了工作区时加入，不增加普通问答的上下文）：

1. **先读懂**：`ws_summary` → `server_inspect`（端口、已有站点、运行时）→ 必要时 `code_tree` / `code_grep` / `code_outline`。
2. **先写计划**：`todo_update` 列步骤；涉及新端口、新服务、新域名的，在计划里写明。
3. **小步改、马上验证**：每改一块就 `run_build` / `run_test`；失败读错误块再改，不盲目重试同一改法（同一错误连续 3 次 → 停下来在对话里说明并给出选项）。
4. **预览**：前端改完 `preview_start`，用户可在右侧面板直接打开。
5. **搭链路**：`deps_install` → `service_setup`（后端）→ `site_proxy`（nginx 反代 / 静态目录）→ 从主机内 `curl` 验证 → 给出外网访问提示（安全组 / 防火墙 / DNS）。
6. **收尾**：`git_commit`（若仓库）、汇总改动文件和访问地址、说明如何回滚。

新建项目时提供几个**内置起手模板**（写在提示里由 AI 生成，不是打包文件）：静态站、Vite + React 前端、Node（Express）API、Go（net/http）API、Python（FastAPI）API、前后端一体（前端构建产物由后端或 nginx 托管）。

---

## 九、批次

| 批次 | 内容 | 主要文件 | 估时 | 依赖 |
|---|---|---|---|---|
| **AG1 流韧性** | 每轮重试预算、SSE error 分类、断流续传、`paused_provider` 状态 + 自动恢复 + 重启续跑、上限调整、假服务商测试 | `ai/provider_retry.go`、`stream.go`、`provider_tools.go`、`anthropic.go`、`long_task.go`、`run.go`、`run_store.go` | 3–4 天 | 无 |
| **AG2 上下文** | 模型窗口表 + 管理员覆盖、按比例预算、usage 校准、三层压缩、检查点表与续跑、`context` 事件、`context_note` | `ai/model_window.go`（新）、`context_builder.go`、`context_compress.go`、`long_task.go`、`run_store.go`、contracts | 4 天 | AG1（检查点与续跑共用） |
| **AG3 工作区 + 读代码 + 读服务器** | `ai_workspaces`、`ws_open/list/summary`、`code_tree/glob/grep/read/outline/find_def/diff`、`git_status/log/show/blame`、`server_inspect`、`server_app_map`；工作区 API（树、读文件）；路径安全 | `aitools/workspace*.go`（新）、`aitools/code*.go`（新）、`aitools/server_inspect.go`（新）、`api/ai_workspace_handler.go`（新）、contracts | 4–5 天 | 无（可与 AG1/AG2 并行） |
| **AG4 改代码 + 构建测试** | 分块读写、快照、`code_edit/multi_edit/write/move/delete`、`ws_revert`、`ai_ws_changes` 与 +/−、`git_commit/branch/push/pull`、`run_command/build/test/lint`、`deps_install`、命令信任 | `aitools/code_edit.go`、`aitools/run_cmd.go`、`hostexec/chunked.go`（新） | 4–5 天 | AG3 |
| **AG5 右侧面板** | 上下文条、任务清单、改动文件列表（+/−、撤销、提交）、运行状态、暂停恢复操作；`/ai/runs/{id}/panel` | `pages/ai/side-panel.tsx`（新）、`ai-assistant-page.tsx`、`use-ai-state.tsx` | 2–3 天 | AG1、AG2、AG4 |
| **AG6 编辑器 + 预览** | 工作区窗口（树、标签、编辑、保存冲突、对比）、面板项目可编辑、`/ai-preview/{token}` 静态与隧道反代（含 WebSocket）、`preview_start/stop`、保存后重建 + 刷新 | `components/ai-workspace/*`（新）、`web/ai_preview.go`（新）、`aitools/preview.go`（新） | 4–5 天 | AG3、AG4 |
| **AG7 建站链路 + 验收** | `service_setup`、`site_proxy`、`ws_deploy`（含 releases 回滚）、工作区模式提示词与模板、面板项目转工作区；测试 VM 上端到端：新建 Vite+React+Go API 站、读懂一个现有大项目（如面板自身仓库的一份拷贝）并改一个功能、长任务断网 / 断流演练 | `aitools/app_chain.go`（新）、`aiprompts` | 3–4 天 | 全部 |

每批：定向测试（`go test ./internal/ai/... ./internal/aitools/...`、vitest）→ 改动的界面渲染检查；全部完成后一次 `scripts/ci.sh` + `release3.sh rN` + 线上检查（见 D8）。

---

## 十、需要你拍板的决定

| # | 问题 | 选项 | 推荐 |
|---|---|---|---|
| **D1** | 工作区内改文件（编辑 / 新建 / 移动）要不要每次确认？ | A. 不确认（L1），全部自动快照、可整体或单文件撤销，右侧面板实时可见；B. 每次一张 L2 卡片；C. 每个 run 第一次改动确认一次，之后免确认 | **A**。长任务改几十上百个文件，逐个确认等于不能用；绑定工作区那一下已经是明确授权。删除仍是 L2 |
| **D2** | 构建 / 测试 / 运行命令的确认 | A. 新命令首次 L2，卡片上可勾"以后直接运行"，按工作区记住；B. 每次 L2；C. 探测到的 build/test/lint 脚本直接 L1，其他 L2 | **A + C**：探测到的标准脚本直接跑，其余首次确认后可信任 |
| **D3** | 编辑器 | A. 引入 CodeMirror 6（`@codemirror/state view commands language search` + 5–6 个语言包，gzip 约 150–200 KB，按需懒加载，只在打开工作区窗口时下载）；B. 自写 textarea + 行号 + 轻量高亮，零依赖 | **A**（需要你同意装 npm 包）。B 能用，但大文件和体验差一截 |
| **D4** | 后端 / dev server 预览方式 | A. 面板通过 Agent 隧道反代 `/ai-preview/{token}`，沙箱 iframe，不开新端口；B. 临时在主机开一个公网端口（复用端口映射）直接访问；C. 两者都有，默认 A | **A**。不碰防火墙和安全组，最安全；需要完整登录态的应用可在新标签打开 |
| **D5** | 复杂项目放哪 | A. 放主机工作区（真实目录，最好是 git 仓库），面板"项目"只做小型静态页；B. 扩大面板项目上限，全部存数据库 | **A** |
| **D6** | git 提交 | A. 工作区内 `git_commit` 为 L1，push / pull / 切分支为 L2；B. 提交也 L2；C. AI 不提交，只由用户在右侧面板点"提交" | **A** |
| **D7** | 运行上限 | 工作区任务 8 小时 / 400 轮；模型不可用时自动恢复最多 2 小时；整 run 重试上限 60 次 | 按此 |
| **D8** | 发布节奏 | A. 7 批全部完成后一次 CI + 发布；B. AG1（流韧性）先单独发布，其余最后一次发布；C. 每批发布 | **B**。AG1 改动集中、风险低、马上缓解"stream failed" |
| **D9** | 构建 / 运行用户代码以谁的身份 | A. 工作区目录属主（不是 root 时用 `runuser`）；B. 一律 root | **A** |

---

## 十一、不做的事

- 不做多人同时编辑、不做在线 IDE 的调试器 / 断点、不做 LSP 语言服务（`code_outline` + `code_grep` 足够让模型和人定位）。
- 不在面板上装本地模型；不改 Agent 二进制。
- 不在主机上自动安装 ripgrep 等工具（只建议）；不修改用户的 git stash 栈、全局 git 配置和远端。
- Windows 主机：工作区工具首版只支持 Linux（与 `project_deploy` 一致）；Windows 主机仍可用现有 `host_exec` / `file_*`。

# V4 UI Visual Parity Checklist

唯一视觉基准：原正式 CSS+JS Server Panel 页面（`index.html` + `css/styles.css` + `css/v3.css` + `js/`）。
V4 页面经 Go 模板（`internal/web/*_templates*.go` / `production_*.go`）注入统一外壳 `productionLayout` 渲染，CSS 复用原版两份样式表（`/legacy/css/`）。

每页检查项：DOM 结构、Container 宽度、Header 高度、Navigation 高度、Card、Padding、Margin、Gap、Font、Font-size、Line-height、Border、Radius、Shadow、Background、Button、Input、Select、Tabs、Badge、Table、Icon、Responsive。

状态：MATCH（与原版一致）/ FIXED（本轮已修复）/ DIFF（待处理）/ N/A（该页在原版无此元素）。

## 全局（外壳 productionLayout）

| 检查项 | 状态 | 说明 |
| --- | --- | --- |
| 顶栏 DOM（app-brand / global-host-context / conn-indicator / theme-toggle） | MATCH | 与 index.html:18-46 逐元素一致 |
| 顶栏「退出」按钮 | FIXED | 移除（原版无；退出入口在设置页管理后台卡） |
| 锚点导航下划线 | FIXED | 外壳补 `.tab,.btn{text-decoration:none}`（V4 用 `<a>`，原版为 `<button>`） |
| 九项导航（服务器/终端/监控/文件/上传/软件/主机操作/审计日志/设置） | MATCH | 与 js/core/panel-modules.js primaryNavigation 顺序、图标一致 |
| Footer | FIXED | 恢复「版本 <span id=panelVersion>」，runtime 从 meta panel-app-version 填充 |
| AI 浮窗整体（launcher/侧栏/建议/上下文条/工具条/输入区） | FIXED | 恢复原版完整 markup：深度思考按钮、3 个建议按钮（data-ai-prompt）、上下文预览按钮、会话工具条（新建/选择/重命名/删除/今日用量）、模型选择、清空、发送 |
| Toast 容器 | MATCH | id/class 一致 |
| CSS 加载顺序 | MATCH | /legacy/css/styles.css → v3.css → xterm.css（xterm 自带作用域前缀，无污染） |

## Login

| 检查项 | 状态 | 说明 |
| --- | --- | --- |
| auth-overlay/auth-card 结构与文案 | MATCH | 与 index.html:1701-1735 一致（brand/标题/label/placeholder/按钮/auth-note） |
| 登录失败错误提示 | FIXED | 补 `.auth-card .error` 作用域样式（原 CSS 无裸 .error 规则） |

## Servers（服务器）

| 检查项 | 状态 | 说明 |
| --- | --- | --- |
| 连接卡结构（h2/section-icon/connection-mode） | MATCH | 与 index.html:52-90 一致 |
| 表单字段文案/选项 | FIXED | 恢复原版：Windows Server、云服务器虚拟机、监控后端四选项、密码 placeholder、RDP 端口默认 hidden |
| Direct/Agent 切换 | FIXED | 恢复 `.direct-connection-field` 逐字段隐藏 + RDP 端口随 OS 联动 + 按钮/提示文案随模式切换（照 js/connection.js） |
| Agent 区块（状态网格/指标网格/凭据/Token/安装命令） | FIXED | 恢复第 7 项「监控数据」、原版占位文案（--）、凭据说明 <p>、Linux 安装命令标题、复制/重新生成按钮 icon-label 图标 |
| 按钮文案 | FIXED | 「解锁密码」（原版）、「测试连接/检查 Agent 状态」动态切换 |
| connection-note | FIXED | 恢复原版说明文案 |
| 主机列表 | FIXED | 恢复原版 `#hostList` + `article.host-list-item` 卡片（六操作按钮：载入/测试/WebShell/监控/远程桌面/删除，Agent 在线状态、测试状态），删除裸 `.table` 表格 |
| ops-overview 占位 | FIXED | 恢复 `section.ops-overview#opsOverview` |

## Monitoring（监控）

| 检查项 | 状态 | 说明 |
| --- | --- | --- |
| 全局污染样式（:root/body/nav/.card/.tabs/.tab 覆盖） | FIXED | 内联浅色设计系统整体删除，恢复原版深色主题 |
| 面板头（panel-heading/h2/monitorStatus/刷新按钮/ui-host-context） | FIXED | 对齐 index.html:792-816 |
| 视图 tabs（ui-subtabs.monitor-workspace-tabs） | FIXED | 恢复 3 按钮（实时监控/历史/告警），原版胶囊样式 |
| 时间范围（monitor-range-bar 5 按钮） | FIXED | 恢复原版按钮组（实时/1h/6h/24h/7d），替换 select |
| Summary 卡（monitor-summary-grid 4 卡） | FIXED | CPU/内存/入站/出站 + 均值/峰值 |
| 实时指标（monitor-card-gauge 仪表环×6） | FIXED | CPU/内存/磁盘/负载/运行时间/进程数，SVG 环 + 原版配色 |
| 趋势图（monitor-trend-grid 4 卡） | FIXED | 原版 chart-heading/720x205 viewBox/tooltip/legend + 贝塞尔折线，配色 cpu #f97316 / memory #6366f1 / disk #22c55e / rx #0ea5e9 / tx #14b8a6 |
| 运行时间格式化 | FIXED | 「X天X小时X分钟」 |

## Terminal（终端）

| 检查项 | 状态 | 说明 |
| --- | --- | --- |
| 全局污染样式 | FIXED | 内联设计系统整体删除 |
| 统一卡片外壳（card.terminal-card） | FIXED | 恢复原版单卡结构（原为两段拼合） |
| 工具栏（terminal-header/title/status 胶囊/actions） | FIXED | 恢复状态胶囊（connected/connecting/error/disconnected 变色）+ 断开/清屏/复制/重连/全屏按钮（原版 icon-label） |
| 上下文条（terminal-context） | FIXED | 主机/地址/就绪态 |
| xterm 容器（terminal-container/session-pane） | FIXED | 高度交给原版 clamp(380px, calc(100vh-275px), 660px)，无双滚动条 |
| 空态（terminal-placeholder） | FIXED | 原版图标+标题+提示结构 |

## Files（文件）

| 检查项 | 状态 | 说明 |
| --- | --- | --- |
| 全局污染样式（:root/body/.card/.btn/.name/nav/main） | FIXED | 调试风格设计系统整体删除 |
| 面板头 + 面包屑（panel-heading/#filePath） | FIXED | 恢复原版 breadcrumb `.file-path-link` 按钮链 |
| file-workspace-note | FIXED | shield 提示照原版 |
| 工具栏（file-toolbar：搜索/排序/多选操作） | FIXED | 恢复原版结构 |
| 文件表（file-table 8 列） | FIXED | 勾选/名称/类型/大小/时间/权限/UID:GID/操作，行内 28px 图标按钮 |
| 空态（file-empty-state 四态） | FIXED | 加载中/空目录/无匹配/失败重试 |

## Transfer / Upload（上传）

| 检查项 | 状态 | 说明 |
| --- | --- | --- |
| 上传模式按钮（mode-btn×3） | FIXED | 恢复面板服务器/当前 SSH 主机/OSS（server/oss 渲染 disabled，安全语义保留） |
| 目录预设/历史（dir-presets/dir-history） | FIXED | runtime 渲染 `.dir-preset-btn`/`.dir-history-item`（含 localStorage 历史） |
| 上传列表项（upload-item） | FIXED | 📄 + .name + .size + .remove 移除按钮（原版 markup） |
| 上传进度条可见性 | FIXED | 上传时移除 hidden，结束后复位 |
| 传输中心 | FIXED | 恢复原版 transfer-center：transfer-heading（h3+说明+状态筛选+刷新）、transfer-task-list 任务卡（中文状态徽章/百分比/双行信息）、transfer-task-detail（进度条+明细网格+取消/恢复），删除裸 debug 表单 |
| 不可用态 | FIXED | ui-state 提示 + 传输中心（可用功能保留） |

## Software（软件）

| 检查项 | 状态 | 说明 |
| --- | --- | --- |
| 目录卡（panel-heading/software-top-actions/software-toolbar/software-grid/software-pagination） | FIXED | 恢复原版结构，软件卡目录由 runtime 渲染（icon/title/description/versions） |
| 安装卡（software-install-card + workspace-tabs 部署配置/部署任务） | FIXED | 恢复原版双 tab 结构 |
| 任务中心（software-task-list/software-task-row/状态徽章/software-output） | FIXED | 恢复原版任务卡 + 彩色状态徽章 + 深色输出区，删除裸 `.table` 表格 |
| 裸 class（.table/.table-wrap/.software-installed/.software-plan） | FIXED | 全部替换为原版 class |

## Host Operations（主机操作）

| 检查项 | 状态 | 说明 |
| --- | --- | --- |
| 面板头（panel-heading + ui-host-context + host-operations-state） | FIXED | 恢复原版结构 |
| 分类 tabs（host-operations-tabs） | FIXED | 恢复原版 button tab（客户端切换，服务端仍按 area 标 active），替换无样式 `<a>` |
| 三张表（host-operations-table：服务/进程/端口） | FIXED | 恢复原版表头与表格样式（数据接口 V4 仅有执行 API，先渲染骨架+空态） |
| 工具栏/分页（toolbar/pagination） | FIXED | 恢复原版结构（搜索/筛选/刷新/分页 UI） |
| 操作执行 | FIXED | 融入对应 pane 工具栏，输出用 software-output 深色容器 |

## Audit（审计日志）

| 检查项 | 状态 | 说明 |
| --- | --- | --- |
| 表格（log-table 5 列） | FIXED | 时间/IP/操作/目标/结果，删除裸 `.table` |
| 结果徽章（log-result success/failed 中文） | FIXED | 成功/失败彩色徽章 |
| 筛选（log-filters） | FIXED | 操作类型 input + 结果 select + 重置（+V4 主机筛选） |
| 分页（log-pagination 单页隐藏） | FIXED | 恢复原版分页 + 页码信息 |
| 汇总（共 X 条 · 成功 Y · 失败 Z） | FIXED | panel-subtitle 动态汇总 |
| 时间本地化 | FIXED | toLocaleString |
| 导出/刷新按钮 | MATCH | 绑定现有 runtime 动作 |

## Settings（设置）

| 检查项 | 状态 | 说明 |
| --- | --- | --- |
| 布局（card.settings-workspace 居中窄栏 + ui-page-head + ui-save-state） | FIXED | 恢复原版 |
| 分类 tabs（settings-tabs：通用/凭据/AI/安全） | FIXED | 恢复原版 4 tab 客户端切换 |
| 凭据 pane（ui-state-info + 跳转） | FIXED | 恢复 |
| AI pane | FIXED | 照原版结构渲染（V4 AI API 只读，表单展示+禁用态） |
| 安全 pane | FIXED | 恢复 |
| 管理后台卡（admin-console 全套） | FIXED | 恢复：admin-console-heading/admin-console-grid/admin-readiness/admin-console-actions + 退出登录按钮（唯一登出入口，btn-danger） |

## Remote Desktop（远程桌面）

| 检查项 | 状态 | 说明 |
| --- | --- | --- |
| 工具栏按钮集合 | FIXED | 补「原始大小」按钮，顺序照原版：连接/适应窗口/原始大小/全屏/重连/断开 |
| 按钮观感 | FIXED | btn btn-primary/secondary btn-sm + data-ui-icon 图标 |
| 高级选项 | FIXED | 去掉 details 折叠三角，改为常显内联控件 |
| 画布容器 | FIXED | 高度 clamp(340px, calc(100vh-260px), 960px)，1366x768 无双滚动条 |
| 状态徽章 | FIXED | 带边框徽章，success/warning/error token 着色 |
| noVNC 样式作用域 | MATCH | vendored rfb.js 全内联 style，无全局选择器污染 |

## AI 浮窗

| 检查项 | 状态 | 说明 |
| --- | --- | --- |
| 右下角位置/圆形按钮/尺寸/边框/阴影/弹窗宽高 | MATCH | 沿用原版 .ai-launcher/.ai-assistant CSS |
| 头部（拖动/深度思考/关闭） | FIXED | 恢复 data-ai-drag-handle + 深度思考按钮 |
| 建议区（3 按钮 data-ai-prompt） | FIXED | 状态分析/监控建议/功能说明 |
| 上下文条（摘要+预览按钮） | FIXED | 恢复 |
| 会话工具条 | FIXED | 新建/选择/重命名/删除/今日用量（绑定 /api/v4/ai/conversations CRUD + usage/summary） |
| 模型选择/清空/发送 | FIXED | 恢复原版 composer 按钮组（图片上传为 V4 未启用能力，暂不渲染） |

## CSS 作用域 / Design System

| 检查项 | 状态 | 说明 |
| --- | --- | --- |
| 模板内联全局污染（:root/body/nav/select/main/.card/.btn/.tabs） | FIXED | monitor/terminal/files 等激活模板全部删除；新增样式仅限页面专属前缀 |
| !important 硬压 | MATCH | 未使用（原 CSS 自带的 7 处为原版既有） |
| 第二套 Design System（v4-*/production-card 等） | MATCH | 未发现 |
| 第三方 CSS 作用域 | MATCH | xterm.css 全部 .xterm 前缀；novnc 无 CSS 文件 |
| 临时 debug 样式（debug/temporary/v4-test/probe） | FIXED | 删除 /tmp/server-panel-v4-test/ 测试路径文案 |
| 死模板常量 | FIXED | 未接线模板（shellTemplate/loginTemplate/legacyLayout/monitoringTemplate 等）与未注册路由处理器已删除 |

## Responsive / Smoke

- 1920x1080：无布局溢出、无横向滚动条
- 1440x900：导航单行、Card 间距正常
- 1366x768：终端/远程桌面容器无双滚动条（clamp 修复）
- Browser：无 JS Error、无 404/500、xterm/noVNC 不撑破布局

## 验证记录

- `go build ./...` 通过
- `go vet ./...` 通过
- `go test ./...` 通过（含 `CGO_ENABLED=1 go test -race ./...`）
- `node --check` 全部修改 JS 通过
- `git diff --check` 干净

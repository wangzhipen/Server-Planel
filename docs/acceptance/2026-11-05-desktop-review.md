# Windows 桌面端深度审查

后续修复记录：docs/acceptance/2026-11-05-desktop-repair.md。下文为修复前审查基线与证据。

日期：2026-11-05（SGT）。源码基线：3fa64367；实际客户端取自生产 r296 发布包，为 2.0.296。

本轮没有修改产品代码、UI 或部署。审查产物在项目 build/desktop-audit；HTML 报告在 build/reports/desktop-review-20261105.html。独立客户端配置、WebView2 缓存、测试临时文件均在项目 D 盘目录，未使用用户现有客户端配置。

## 结论

确认 9 项问题：3 项 P1、5 项 P2、1 项 P3。优先处理本机编辑的程序执行边界、并发下载完整性及自动保存丢失；再处理文本校验、窗口状态交接及抽屉与桌面标题栏的冲突。修复应沿用现有 UI 框架与共享样式。

| 编号 | 优先级 | 问题与影响 | 代码入口 | 证据 |
|---|---|---|---|---|
| D01 | P1 | “本机编辑”保留远端文件扩展名并通过 ShellExecute 的 open verb 打开；没有文本扩展名限制。编辑 .cmd/.bat 等文件可能执行脚本，偏离“编辑”的操作语义。 | frontend/src/pages/file-manager-page.tsx:1546；desktop/localedit.go:74、118、124 | 源码路径已确认；本机 cmdfile 的 open 关联为 `"%1" %*`。没有实际执行脚本。 |
| D02 | P1 | 同一路径的两个下载共享 `dest+.part`，互相截断和覆盖。计算的是接收流哈希，不能发现另一写入者改了磁盘文件；可返回成功却落下错误内容。 | desktop/transfer.go:94、142、167 | 真 Windows 文件系统与本地 HTTP 隔离复现：第一个响应 AAA111、返回成功，实际文件 BBB111；第二个任务遭共享冲突。download-race.log。 |
| D03 | P1 | 本机编辑正在回传时，下一次保存被 `if(edit.busy)return` 丢弃，没有保存队列或重试。原生 watcher 已消费该次变更，也不会因上次写入完成而重发。 | frontend/src/desktop/local-edits.tsx:50；desktop/localedit.go:159 | 原实现转译后配合隔离文件通道：连续 first save/latest save，最终只写入 first save。probe-results.json。 |
| D04 | P2 | 桌面本机编辑的 readText 只校验字符串与 EOF，未复用普通编辑器的 NUL/替换字符校验；二进制或已发生编码替换的文本能进入编辑流程，保存后可能破坏原始内容。 | frontend/src/desktop/local-edits.tsx:44；frontend/src/lib/file-experience.ts:11 | 隔离通道输入 NUL 与 U+FFFD，被当前 readText 接受。未操作生产文件。 |
| D05 | P2 | 声明最多 12 个标签，但全部为终端/文件等 sticky 页面时找不到可淘汰项，仍返回第 13 个。页面持续挂载、资源边界失效；重启只恢复前 12 个，又会丢掉超额标签。 | frontend/src/lib/desktop.ts:56、83、124；frontend/src/app/app.tsx:449 | 原函数隔离执行，12 个 sticky 标签后新增得到 13 个。 |
| D06 | P2 | 独立窗口达到 8 个后，原生层改用新的 w 开头窗口 ID 回退打开；前端已经把终端交接交给原先 d 开头 ID 并关闭源页，新窗口无法取回会话。宽限到期后原 relay 会关闭。 | frontend/src/desktop/tab-strip.tsx:19；desktop/main.go:506；frontend/src/lib/terminal-handoff.ts:50；frontend/src/pages/terminal-page.tsx:691 | 源码两端 ID 路径确认；隔离交接数据证明新 ID 收到 0 个会话，原目标仍保留 1 个。没有在生产打开 8 个窗口做压力验证。 |
| D07 | P3 | 关闭全局快捷键后，帮助仍宣称 Ctrl+Alt+K 可以在任何程序里快速搜索；原生 applyHotkeys 实际停止注册两个快捷键。 | frontend/src/desktop/shortcut-sheet.tsx:12；desktop/hotkeys.go:81 | 独立配置 hotkey=false，真实 F1 帮助仍出现该快捷键；结合注册逻辑确认。 |
| D08 | P2 | 迷你窗口重新认证丢失原路由：入口未登录统一跳 /login，登录成功 enter 固定进入 /app/，不恢复 /app/__mini。因此迷你窗口能误加载完整工作台。 | frontend/src/desktop/main.tsx:45；frontend/src/desktop/login-view.tsx:53；desktop/lock.go:195 | 真实客户端退出、重启和认证流程后，m 开头窗口进入 /app/ 并出现完整侧栏；配置原路径仍为 /__mini。layout-followup.json 与 mini-restored-wrong-frame.png。 |
| D09 | P2 | 审计详情抽屉的标题与桌面搜索框、窗口控件重叠。共享抽屉与遮罩为 z=50，桌面标题栏为 z=75；抽屉 top=0、占满窗口高度，未预留46px标题栏。 | frontend/src/components/ui/drawer.tsx:13；frontend/src/desktop/desktop.css:39、618；frontend/src/pages/audit-page.tsx:288 | 用户截图＋真实AuditDetail/Drawer组件和桌面编译CSS的隔离复现。标题在y=24–46、标题栏在y=0–46，搜索框与标题字形相交；预留46px后标题移至y=70–92、冲突消失。drawer/baseline.json、comparison.json及截图。 |

## 修复方向（未实施）

1. D01：让“编辑”只调用明确的编辑器；保留原文件名展示，避免通过系统 open 关联执行脚本。与文件类型校验一起修，不扩大原生桥能力。
2. D02：每个下载使用同目录独立临时文件，按规范化目标路径协调并发；重复目标需明确拒绝或排队确认。保留完整接收、SHA256 和失败保留原文件的约束。
3. D03：保留最新待保存内容，上一轮完成后继续；按内容版本确认原生 watcher，继续使用 expectedRevision 和读回校验。
4. D04：复用共享文本校验，不静默转换或覆盖无法确认编码的文件。
5. D05：在导航入口检查资源上限，满额且均为 live work 时提示用户；不能靠默默关闭终端让长度合规。
6. D06：交接应使用实际创建的窗口 ID；原生确认接收后再关闭源标签，失败时保留源会话。
7. D07：帮助与实际启用/注册状态一致。
8. D08：密码、扫码、MFA 和过期重登都保留窗口角色与返回路径；迷你窗口继续使用 MiniMonitor。
9. D09：统一桌面内容视口和层级约定，抽屉与遮罩一起避开标题栏；普通Web默认偏移仍为0，全屏时取消桌面标题栏偏移。继续使用现有Drawer、主题和排版。Portal挂在body，偏移变量不能只放在其无法继承的dt-shell子树；同时核对窗口控件可用性、Modal焦点隔离、抽屉关闭按钮和底部滚动。

## D09：用户补充截图的定位记录

用户提供的操作审计截图中，“登录面板”标题被顶部搜索/窗口控件遮挡，抽屉关闭按钮与窗口关闭按钮挤在同一顶部区域。它是桌面壳与共享浮层之间的布局冲突，和这条审计记录的登录结果、IP值无关。

本次没有操作用户正在运行的客户端。复现使用本地Chrome隔离页面，载入真实AuditDetail、Drawer、WindowControls和现有桌面编译CSS；审计记录为合成样本。为暴露私有组件只在构建副本中追加export，没有编辑产品源码。窗口逻辑视口1307×718、设备比例1.25，浏览器缩放100%即可复现，因此缩放不是必要条件。

| 隔离试验 | 结果 | 含义 |
|---|---|---|
| 原样：标题栏z75，抽屉z50/top0 | 标题y24–46与标题栏y0–46重叠；标题字形与搜索框相交 | 与用户图中现象一致 |
| 只临时降低标题栏到z49 | 抽屉能够盖过标题栏，但没有解决顶部区域归属，会遮住窗口控件 | 不能只靠整体抬高抽屉或压低标题栏收尾 |
| 恢复标题栏z75，仅在隔离页面预留46px内容区域 | 抽屉top46、高672，标题y70–92；标题与顶部控件不再相交 | 支持桌面内容视口缺少标题栏预留这一根因 |

这些是诊断试验，**产品尚未修复、未部署**。单命令 `node build/desktop-audit/drawer-repro.mjs` 可重现并以exit1报告碰撞；加`--compare`保存对照截图，原始缺陷仍保持exit1。证据在build/desktop-audit/drawer，包括用户原图、baseline.png、z-only.png、reserved-titlebar.png、baseline.json和comparison.json。Radix会禁用浮层外部指针事件，所以不能仅凭elementFromPoint命中抽屉就认定没有视觉遮挡，需结合字形矩形、层级和截图。

静态关联检查发现，相同DrawerContent还用于Docker、Kubernetes资源/Helm、安全中心、服务管理、用户管理。它们是联动回归范围，未逐个实测并确认同样重叠。共享Dialog还有z70与桌面z75的关系，应检查长弹窗顶部，但不将未复现的弹窗直接列为缺陷。

## 架构和功能边界

Windows Win32 主程序与托盘 → WebView2 内置 React 桌面构建 → 每面板独立回环 Gateway → 面板 v8 API/WebSocket → 现有主机访问与任务链。

| 功能 | 主要文件 | 本轮审查/验证 |
|---|---|---|
| 启动、安装、单实例、深链 | desktop/main.go、install.go、config.go、app.manifest | 源码、现有测试；使用 portable+独立 data-dir 启动，不执行安装/卸载或开机启动注册 |
| 多面板、名称/图标、备用地址、代理、证书 | desktop/bridge.go、proxy.go、gateway.go；desktop/connect-view、panel-identity、panel-address | 实际连接现有 HTTP 面板；代理/证书/地址切换源码和隔离测试，不切换系统代理 |
| 密码、扫码、MFA、会话与缓存 | desktop/gateway.go；desktop/login-view、native；use-shell-session | 真实密码登录/退出；扫码/MFA 仅查代码，不替用户确认身份 |
| 导航、36业务入口、资源树、工具条 | desktop/shell-layout；app/app.tsx、app/routes.ts、共享 pages | 真实 WebView2 SPA 路由逐项查看并截图；不是全部业务 CRUD 验收 |
| 标签、分屏、独立窗口、恢复 | desktop/tab-strip、shell-layout；lib/desktop；desktop/window.go、main.go | 源码与隔离函数；窗口恢复实际发现 D08；8窗口上限交接未做实际压力复现 |
| 终端保活、输出回放、交接 | desktop/termrelay.go；terminal-page、terminal-handoff | 现有 relay 测试通过，实际浏览终端；未在业务终端执行命令 |
| 下载、上传拖放、本机编辑 | desktop/transfer.go、localedit.go；desktop/local-edits、shell-extras；lib/file-channel | 下载隔离真文件复现；编辑使用 mock 通道，未改远端文件；拖放上传仅源码 |
| 迷你监控、锁定、通知、托盘 | desktop/mini.go、lock.go、card.go、tray.go；mini-monitor、notification-card、shell-extras | 实际迷你窗口和主/迷你双窗口锁屏；通知/托盘源码与测试；Windows Hello 验证未执行 |
| 本机设置、快捷键、缩放、主题 | desktop/client-dialogs、shortcut-sheet、desktop.css；hotkeys.go | 真实设置/F1/100%和150%缩放、深浅色及逻辑视口；不更改系统全局快捷键 |
| 自更新、回滚、诊断 | desktop/update.go、diagnostics.go、tools/signupdate；internal/web/desktop_client.go | 源码与原有签名、脱敏等测试；未替换安装程序或实际回滚 |

第三方 WebView2 本地分支按调用与桥接入口检查，不等同所有依赖代码的逐行安全审计。

## UI、字体与排版

- 设计来源：共享 styles/index.css、ThemeProvider、i18n、ui/Button/Dialog 等组件；vite.desktop.config.ts 只替换 main-layout，为桌面专有 dt-* 壳。业务页面没有另建一套框架。
- 当前生产与实际桌面是 Sakura 樱粉，不是默认 stone：浅色背景 HSL(350 30% 96%)、主色 HSL(345 48% 50%)、基础圆角 1.25rem。深色也是同一 palette 的暗色令牌。
- 字体栈：PingFang SC → Microsoft YaHei → Hiragino Sans GB → Inter → system-ui 等；实际标题字形通过 WebView2 CSS 检查为 Microsoft YaHei Bold。字号与主题统一由 CSS 决定，没有另造字体框架。
- 标题栏 46px、标签 39px、页工具栏 46px、状态栏 30px；标签 13.5px、页标题 14.5px、正文 14px、状态栏 12.5px。侧栏默认196px、收起56px；资源树默认264px。
- 主窗口最小1024×640 DIP。实际查看浅/深色1024×640和1440×900逻辑视口。150%时有效逻辑视口缩小；设置弹窗会进入共享 Dialog 的移动底部面板分支。等待动画结束再测量后仍处视口内，未将动画中间态记为UI缺陷。
- 原生窗口周围、业务表格/按钮和弹窗保持共享令牌；后续修复应沿用现有布局和组件，不需要改动设计体系。

## 验证结果与边界

- 桌面 Go 原有测试通过（native-tests.log），桌面前端相关6文件50测试通过（frontend-tests.log）。
- 真实 WebView2 2.0.296：36入口有内容渲染，观察期间 pageerror=0；这些不等于所有后台读写、远程控制和故障恢复通过。
- 隔离审查下载用 Go overlay 追加测试，不改桌面源码；测试故意因复现 D02 而失败，应视为问题证据。
- probe-results.json 来自原函数转译和 mock 文件传输，不能写成生产文件损坏已发生。
- 本轮两窗口和36入口浏览后的进程树私有内存约505MiB（8个进程）。这是点测，不是单窗口启动基线或长时间压力结论；共享内存未重复相加。
- 生物识别、Windows安装/卸载、原地更新/回滚、真实证书更换、真实上传/覆盖业务文件、远程桌面控制均未执行。现有生效业务配置保持。
- 本次独立客户端已退出，退出请求返回200并跳转登录；测试登录与浏览器缓存不作为后续工作凭据使用。

## 审查工具注意事项

- 生产包的客户端为2.0.296；仓库 desktop/release/ServerPanel.exe 元数据2.0.0，不能混作当前生产客户端。
- 多窗口时必须按实际 __SP_DESKTOP__.windowId 绑定 main/mini；不能选第一个 CDP page。
- 非100%缩放的WebView2截图可能裁切；同时看逻辑视口、目标可见弹窗的DOM矩形和动画状态。第一次短等待测得弹窗在视口外，等待并结束动画后已确认 fits=true，不作为产品缺陷。
- body 不一定有直接文字，平台字体查询应针对具体有字形的节点；本轮标题查到微软雅黑。
- 删除独立审查用 WebView2 缓存的收尾操作被自动审批拒绝，仅返回 blocked by policy；不改用其他删除手段，缓存保留在 D 盘 build/desktop-audit/runtime/webview。该缓存不是产品源码。

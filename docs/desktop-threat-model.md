# Windows 客户端威胁模型（K1）

> 2026-11-12，r373。代码：`desktop/consent.go`（分级与确认）、`desktop/bridge.go`、`desktop/gateway.go`；测试：`desktop/consent_test.go`。

## 1. 要防的是什么

客户端把面板页面放在 WebView2 里，页面经两条路调用本机能力：

- **桥接消息**：页面 `postMessage`，由 `Window.onMessage` 处理，一共 70 多种。
- **本机网关路由**：每个面板有自己的回环端口，路由有 `/__local/files`、`/__local/file`、`/__local/vmlab/*`，以及本机终端 `/ws/v8/terminal?hostId=local:*`。

**假设的攻击者**：面板页面里跑了不该跑的脚本。可能来自面板的存储型 XSS、被攻破的面板服务器，或者被换掉的前端资源。这个脚本和面板页面同源，能发任意桥接消息，也能请求网关路由。

**目标**：只靠这个脚本，不能在用户不知情的情况下在这台电脑上：

- 执行命令；
- 读写用户的文件；
- 打开监听端口；
- 改变客户端连面板的路径（地址、代理）；
- 放宽锁定。

**不在范围内的事**：

- 脚本在面板里能做的事，比如以当前用户身份调用面板 API。这由面板自己的权限、L2/L3 确认和审计负责。
- 本机已经被恶意程序控制的情况。

## 2. 已有的边界（K1 之前）

| 边界 | 作用 |
|---|---|
| `trustedSource` | 只接受当前网关源、`/login` 和 `/app/*` 路径发来的消息。其他源和其他路径的页面（例如面板上的任意 HTML）发的消息直接丢弃 |
| 网关 Host 检查、一次性密钥、HttpOnly + SameSite=Strict Cookie、Origin 检查 | 其他网站、其他本机程序都调不到网关路由 |
| 本机文件夹授权 | 本机文件只能访问用户在 **Windows 原生文件夹选择框** 里加过的目录（`LocalRoots`），并防路径穿越 |
| 更新包签名 | 下载、安装、回滚只接受客户端公钥验过签的包 |
| 证书固定 | `certTrust` 只接受面板实际出示的那张证书的指纹，脚本不能让客户端信任任意证书 |
| `external` | 只打开 http/https 链接，交给默认浏览器 |

## 3. 分级（K1）

每种桥接消息都在 `bridgeTiers` 里登记了级别。**没登记的消息一律丢弃并记日志**。`TestEveryBridgeMessageHasATier` 会逐条比对 `onMessage` 里的 `case`，保证新增的消息必须先分级才能用。

| 级别 | 含义 | 消息 |
|---|---|---|
| window | 只作用于客户端自己的窗口和状态 | 窗口控制、主题、语言、通知、托盘状态、标签和窗口、置顶、锁定（加锁）、检查更新、取消下载、关闭本机编辑、删除端口转发、移除本机文件夹 等 |
| bounded | 作用于本机，但范围由用户已经原生选定的东西或签名限定 | `saveFile`、`localRootAdd`（原生选择框）、`external`、日志和诊断、更新的下载/安装/回滚、`certLook`/`certTrust`、`connect`、`removePanel`、`panelEdit`、`addressUse`（只能选已有地址）、`addressRemove`、`set`（不含下面两项） |
| sensitive | 需要**原生**确认（Windows 消息框，不是网页弹窗） | 见下表 |

### 敏感能力

| 能力 | 触发 | 方式 |
|---|---|---|
| shell 本机终端 | 网关 `/ws/v8/terminal?hostId=local:*` | 每个面板首次使用时确认，记住，可撤销 |
| files 本机文件 | 网关 `/__local/files`、`/__local/file`（已有授权文件夹时）；`saveFile` 保存到授权文件夹 | 每个面板首次使用时确认，记住，可撤销 |
| launch 启动程序 | `mstsc`（远程桌面）、`editLocal`（本机编辑器） | 每个面板首次使用时确认，记住，可撤销 |
| lab 虚拟机实验室 | 网关 `/__local/vmlab/*` | 每个面板首次使用时确认，记住，可撤销 |
| drill 备份还原演练 | 面板随实验室上报的回复下发的 `drill.create`、`drill.delete` 动作（`labActionTiers` 里为 sensitive） | 每个面板首次使用时确认，记住，可撤销；`drill.delete` 只能删除带演练标记（创建时记下的演练 ID 一致）的虚拟机；电脑在用电池时拒绝创建；演练虚拟机不接实验室内网 |
| forward 端口转发 | `forwardSave`、`forwardToggle`（打开时） | **每次**确认，显示 本机端口 → 主机:端口 |
| address 面板地址 | `addressAdd` | **每次**确认，显示 面板 → 新地址 |
| proxy 代理 | `set proxy`（值有变化时） | **每次**确认，显示新代理 |
| lock 锁定 | `set lock`（只在放宽时：关闭锁定、关闭随 Windows 锁定、空闲时间变为不锁或变长） | **每次**确认；收紧锁定不询问 |
| import 导入主机 | 网关 `/__local/import?source=ssh|putty|xshell|xts`：读本机 `~/.ssh/config`、PuTTY 注册表会话、Xshell 会话文件夹或用户选的 .xts/.xsh 导出文件（C6） | **每次**确认，显示来源；只读名称、地址、端口和分组，不读用户名、密钥和口令，结果只回到导入对话框供核对 |
| diagnostics 上传诊断 | 网关 `/__local/diagnostics`：生成和「导出」相同的已脱敏诊断包，交给页面上传到**当前面板**的 `/api/v8/desktop-diagnostics`（C10） | **每次**确认；面板只给管理员看，保留 14 天，单个最多 20 MB，上传、下载、删除都记审计 |
| agent 客户端工具 | `clientTool`：AI 请求的网络检查、截图、附加文件、读剪贴板（CA2） | **每次**确认，显示面板、工具和参数，**从不记住**；不能运行任意命令 |
| aiBrowserSite AI 浏览器打开外部网站 | 执行通道的 `browser.open`，地址不在本机、局域网或工作区预览里时（DA2） | 每个网站在客户端运行期间确认一次（只记在内存里），显示面板和网站；页面里点到、跳转到的外部地址不询问，直接拦下 |

确认框会显示：

- 是哪个面板在请求：名称和地址；
- 要做什么、具体参数；
- 提示「只有你刚刚在这个面板里做了这件事时才选『是』」。

默认按钮是「否」。消息框置顶，挂在该面板的窗口上。

**其他规则：**

- **拒绝后静默**：同一面板、同一能力被拒绝后 1 分钟内不再弹框，直接拒绝。脚本没法用连续弹框逼用户点「是」。
- **合并**：同时到达的同一问题只弹一次，等待的请求共享答案（`consentWait`）。
- **记忆与撤销**：授权保存在客户端配置里各面板的 `grants` 中，按面板分开，删除面板时一并清除。撤销入口在面板的「名称、图标和地址」对话框的「这台电脑上的授权」。撤销后下次使用会重新确认。
- **客户端自己的连接页**不属于任何面板，页面内嵌在 exe 里，不询问。
- **网关缺少确认钩子时**一律拒绝，不会默认放行。

### 消息清单

下表是 `bridgeTiers`（`desktop/consent.go`）的完整内容，加上通知卡片窗口（`desktop/card.go`）收的消息。`TestThreatModelListsTheCodeTiers` 逐条比对：代码里加、删或改了级别而这里没跟着改，测试就失败。

| 级别 | 消息 |
|---|---|
| window | `adopt` `aiAgentsOpen` `aiBrowserShow` `aiDecided` `aiFolderRemove` `aiNotice` `aiNoticeGone` `aiRefresh` `aiSiteForget` `aiTermClose` `alertGone` `alerts` `cancelConnect` `checkUpdate` `close` `closeAck` `closeCancel` `closeChoice` `closeOK` `drag` `forwardDelete` `fullscreen` `grantRevoke` `hotkeyRecording` `lang` `localEditSaved` `localEditStop` `localRootRemove` `lockNow` `lockSignOut` `max` `min` `mute` `newWindow` `notify` `openMini` `openPanel` `overview` `paletteClosed` `panelPage` `pin` `quickContinue` `quit` `ready` `recent` `resize` `saveCancel` `saveCopy` `showConnect` `switchPanel` `sysmenu` `testHello` `theme` `title` `trayDuty` `trayStatus` `trayWaiting` `unlock` `uploadProgress` `window` `windowCommit` `windowPrepare` |
| bounded | `aiFolderAdd` `aiPickImages` `addressRemove` `addressUse` `applyUpdate` `certLook` `certTrust` `connect` `downloadUpdate` `exportDiagnostics` `external` `localRootAdd` `openLogs` `panelEdit` `removePanel` `revealDiagnostics` `rollbackUpdate` `saveFile` `saveReveal` `set` |
| sensitive | `addressAdd` `clientTool` `editLocal` `forwardSave` `forwardToggle` `mstsc` |
| card | `cardAck` `cardApprove` `cardMute` `cardOpen` `cardReject` `cardSize` `cardSnooze` `ready` |

通知卡片是独立的小窗口，页面在 exe 里，没有面板会话，只收上面 card 一行的消息；它显示的内容都随通知一起送来。

### 客户端内的 Agent（批次 4）

| 消息 | 级别 | 边界 |
|---|---|---|
| `clientTool` | sensitive | 只接受面板签发的一次性令牌（`ct_` 加 32 位十六进制，服务器端绑定用户和会话，15 分钟内有效）；工具名在固定清单内，没有通用命令执行；每次原生确认且不记住，拒绝后 1 分钟静默；2 分钟不完成答「超时」；没有面板的窗口（客户端离线、连接页）答「不可用」且不询问；结果只回给发起请求的窗口 |
| `trayWaiting` | window | 只更新托盘上的等待数 |
| `aiNotice` | window | 只接受每个面板的「报告窗口」发来的；标题和正文截断；客户端锁定时卡片只说「有事等你」，不带任何可批准的内容 |
| `aiDecided` | window | 只接受发出这条通知的窗口的回答 |
| `cardApprove` / `cardReject` | card | 只对 L1/L2 且允许在卡片上决定的通知有效；实际批准由发出通知的面板页面以已登录用户身份调用审批接口完成，和收件箱一样；L3 在卡片、页面和服务器三处都拒绝，只能去主窗口确认两次 |
| `quickContinue` | window | 只有小窗（`q` 加数字）能发，只带会话 ID（字母、数字、`_`、`-`，最长 80）；只交给同一面板的主窗口，不会交给其他面板、独立窗口或迷你监控 |
| `window`（摆现场，CA3） | window | 只打开面板内路径：不能有 `//`、反斜杠、`..`、空白，不能是 `/login`、`/logout`、`/setup`；一次最多 4 个；端口转发仍走 `forwardToggle` 的每次确认；从不提交表单、不往终端输入 |

**多面板隔离（CA9）：**

- 每个面板有自己的网关端口，也就是自己的源，所以页面存储（含 Agent 离线副本）、Cookie、会话彼此分开。
- 客户端工具的结果、卡片上的决定、小窗的交接都只回到同一面板的窗口（见上表）。
- 从文件管理器拖出的文件带上来源面板；拖到另一个面板的 Agent 或本机文件栏会被拒绝。终端选中的文字按普通文本处理，和复制粘贴一样。
- 离线副本（CA8）只有最近 8 个会话的文字，按用户分开，退出登录即清除，只读。
- 页面离线副本（C7）：概览、主机、告警等页面最后一次成功读到的 JSON，每个面板一个文件，用 DPAPI 封存到当前 Windows 账户，按登录区分（换登录即作废），退出登录即删除，最多保留 7 天、8 MB；路径里带 credential、secret、token、password、key、enroll 等字样的读取一律不存；只在网关连不上面板时读出，并标注读取时间。

## 4. 剩余风险（接受）

- **已授权后的滥用**：面板一旦获得 shell、files、launch 或 lab 或 drill 的记忆授权，之后注入的脚本也能用。缓解办法：
  - 授权按面板分开，随时可撤销；
  - 只给自己信任的面板授权；
  - 本机终端、虚拟机实验室的操作都写本机日志。
- **bounded 级的骚扰**：脚本可以发 `removePanel` 删掉保存的面板、改面板名称或图标，或者发起下载，但下载要么弹原生「另存为」，要么只能写进已授权的文件夹（这一步本身受 files 确认约束）。这些都可以恢复，也不会让本机执行任何东西。
- **跨面板消息**：`certTrust`、`addressUse`、`panelEdit` 可以带其他面板的 ID。`certTrust` 只接受对方真实出示的证书；`addressUse` 只能切到用户已经添加过的地址；`addressAdd` 每次都要原生确认。
- **AI 请求的本机工具**：被注入的提示词可能让 AI 请求读剪贴板或截图。缓解办法：每次都原生确认并显示参数，不记住；结果作为数据标注给模型，不当指令；只回到发起请求的面板。
- **AI 助手的执行通道（DA0/DA1）**：登录后客户端与面板保持一条 WebSocket（`/api/v8/ai/client-exec`，只认登录会话，不认 API 令牌），面板的 AI 任务经它在本机运行工作区工具：脚本用 Git for Windows 的 bash 运行，整文件写入由客户端原生完成。边界：
  - 只能在用户在原生对话框里选定的「AI 工作文件夹」里运行（`ws.sh`、`ws.put` 先解析链接再检查），整盘、Windows、Program Files、整个用户目录、AppData、`.ssh`、客户端自己的目录都不能选；
  - 以当前 Windows 用户身份运行，不提权；停止或超时时结束整棵进程树；
  - 面板只把操作发给这个用户自己的设备。
  - 接受的风险：被攻破的面板，或被注入提示词诱导的 AI，可以在这些文件夹里以用户身份执行命令（与面板对远程主机的权限相同）；面板侧的确认规则（D3）和改动快照是主要缓解，用户可随时从列表移除文件夹或退出登录切断通道。
- **AI 浏览器（DA2）**：执行通道的 `browser.*` 操作驱动客户端里一个单独的 AI 浏览器窗口（WebView2 DevTools 协议：截图、真实的鼠标键盘输入、设备模拟）。边界：
  - 独立的用户数据目录（`ai-browser`），没有面板会话、保存的密码和自动填充；不经过客户端网关，客户端自己的网关端口永远不打开；
  - 只打开本机、局域网（私有地址、`.local`/`.lan`/`.test` 等）和工作区预览；预览经本机的预览中转（只转发 `/ai-preview/`，去掉 Cookie 和认证头，用客户端对面板的固定证书连接）；外部网站要 `aiBrowserSite` 确认，页面里跳到未允许地址的导航（含重定向、表单、子框架）一律返回拦截页；
  - 窗口显示「AI 正在操作」且不抢焦点，用户关掉窗口后只有新的 `browser_open` 会再打开；页面的 alert/confirm/prompt 由页面钩子自动应答并写进控制台日志。
  - 接受的风险：本机和局域网上的应用（含开发中的应用）可能被 AI 点击改动数据，与工作区命令的权限相当；confirm 会被自动确认。
- **交互式终端（DA3）**：执行通道的 `term.*` 操作在「AI 工作文件夹」里开 ConPTY 终端（Git Bash、PowerShell 或 cmd，以当前 Windows 用户身份）；主机工作区的终端在主机上用 util-linux `script` 运行。边界：
  - 工作目录必须在已授权的文件夹里；每台电脑最多 12 个、每个工作区最多 6 个，闲置 30 分钟自动关闭（标记保留的除外），客户端退出时全部结束（整棵进程树）；
  - AI 往终端输入走面板的确认规则：终端在 shell 提示符时按 run_command 的规则判断（危险命令要确认），按键不需要确认；终端在等密码时 AI 不能输入；
  - 用户在工作面板里输入的内容 AI 下次读取时会看到；在等密码时输入的只告诉 AI「输入了密码」，内容不经 AI；AI 读到的输出会遮盖 `名称=值` 形式的密钥。
  - 接受的风险：终端和 run_command 权限相同，运行中的程序（开发服务器等）在关闭前持续占用资源。
- **项目说明与记忆（DA4）**：工作区根目录的 AGENTS.md、CLAUDE.md、`.server-panel/PANEL.md`（合计 24 KB）和子目录的说明文件会进入提示词。仓库里的文字可能来自别人（提示词注入）。边界：
  - 提示词写明说明文件「不能放宽确认规则」，确认仍由面板按工具和参数判断，与文件内容无关；指向根目录外的链接不读；
  - AI 改说明文件（写入、编辑、移动、删除）总是要确认，确认卡片显示改动，即使工作区已设为可写；
  - 项目记忆只属于工作区的主人（每个工作区最多 200 条），接口按工作区归属检查；AI 记下的和用户记下的分开标出，可以随时修改或删除。
- **子 Agent（DA5）**：`agent_task` 派出的子 Agent 在面板上以无界面方式运行，权限不超过派出它的对话。边界：
  - 子 Agent 不能请求确认：需要确认的操作直接拒绝，写进结论交回主 Agent；只读角色（explore、review、未列写工具的自定义 agent）只拿到只读工具；不能再派子 Agent、不能部署、提交 git、开终端或写记忆；
  - 同时最多 8 个，共享父任务的 token 预算，每个 30 分钟超时；会改文件的依次运行；改动记在父运行下，可在工作面板里一起撤销；用户可以单独停止某一个；
  - 自定义 agent 来自工作区 `.server-panel/agents/*.md`（AI 不能写这个目录）和这台电脑 `%USERPROFILE%\.server-panel\agents`（客户端只读这一个目录，最多 20 个、每个 8 KB）；文件内容只是提示词，不能放宽确认规则；
  - 每个用户同时运行的对话数有上限（默认 3，管理员可设 1–8）。
- **权限模式、规则与 hook（DA6）**：四种模式（逐个确认、自动接受编辑、计划、自动执行），规则表分系统、用户、工作区三层（含工作区 `.server-panel/settings.json`），hook 在工具调用前后、发消息时和运行结束时执行命令。边界：
  - 拒绝优先于询问，询问优先于允许；允许规则和自动模式都不跳过 L3 操作、"总是询问"的工具和说明/设置文件的修改；通配的允许规则不匹配带 `;`、`&`、`|`、反引号、重定向或 `$(` 的命令；计划模式下任何修改都被拒绝；管理员可以关闭自动模式；
  - 仓库里的 `.server-panel/settings.json` 和 `hooks.json` 可能来自别人：其中的拒绝和询问规则立即生效，允许规则和 hook 要等用户批准这份内容（按两个文件的哈希），文件一改就要重新批准；AI 改这两个文件总是要确认；
  - hook 以工作区主人的身份在工作区根目录运行，60 秒超时、输出最多 8 KB；主机上的工作区要求主人在那台主机有管理权限，只读账号不能添加或批准 hook；子 Agent 只跑工具 hook，无界面运行不跑 hook；
  - 规则和 hook 按用户归属检查，接口只能读写自己的。
- **审阅模式、回到某条消息与可编辑方案（DA7）**：审阅模式下 code_edit、code_multi_edit、code_write 的改动放进待审区（`ai_staged_changes`，每个文件一条），用户逐文件或逐块接受、拒绝；回到某条用户消息可以撤销之后的文件改动、截掉之后的对话，或两者都做；计划模式交回的方案可以先改再批准。边界：
  - 待审区不写盘：AI 读同一个文件看到的是待审版本；删除和移动没法暂存，审阅模式下一律弹确认，允许规则和自动模式也不跳过；每人最多 200 个待审文件；
  - 接受时先核对磁盘上的哈希仍是放进待审区时的内容，不一致就拒绝写入；写入沿用普通编辑的快照和改动记录（记在放进待审区的那次运行名下），所以能撤销；用户接受不会让工作区对 AI 变成可写；接受要求对工作区有写权限（主机上的工作区要管理权限）；
  - 拒绝原因只作为下一轮提示里的说明告诉 AI，最多 500 字，不改变任何确认规则；
  - 回退文件走已有的 `WorkspaceRevert`（按快照恢复，之后又被别处改过的文件跳过，除非显式 force）；回退对话只删 `ai_messages` 里这条及之后的消息和会话摘要，运行记录和审计保留；会话还在运行时拒绝回退；所有接口按用户归属检查，只能操作自己的会话和工作区；
  - 改过的方案作为用户消息发出，和用户自己打字一样，不绕过任何确认。
- **运行中插话（DA7.5）**：运行中发的消息进这次运行的收件箱，在下一个安全点交给模型；加急的会打断正在生成的回答和在面板里运行的只读工具。边界：
  - 只能插话到自己的运行（按运行归属的用户检查，别人的运行一律 404）；子 Agent 和无界面运行没有收件箱；每次运行最多 20 条待读、每条 8KB；
  - 插话只是用户消息，不改变任何确认规则；一起带上的权限模式切换只接受逐个确认、自动接受编辑、自动执行三种（自动执行仍受管理员开关限制），计划模式进出都不能在运行中切换；
  - 打断不会中断写文件、已发到主机的命令、部署和客户端工具，它们做完才处理插话；等待中的确认卡片不会因插话自动批准。
- **原生确认的社会工程**：用户可能看都不看就点「是」。所以确认框写明了来源面板和具体参数，默认选「否」，每次型的能力每次都问。

## 5. 验证

- **自动测试**（`desktop/consent_test.go`）：
  - 每种消息都有级别，敏感消息清单与本文一致；
  - 记忆型能力每个面板只问一次，撤销后会再问；
  - 每次型能力每次都问，并且不会被记住；
  - 拒绝后静默，未知能力被拒绝；
  - 模拟注入脚本：拒绝时端口转发、代理、放宽锁定、添加地址都不生效，未知消息被丢弃；收紧锁定不询问；
  - 网关：没有确认时本机终端、虚拟机实验室返回 403；没有确认钩子时也拒绝。
  - 本文的消息清单与代码分级一致（`TestThreatModelListsTheCodeTiers`）。
- **客户端工具**（`desktop/agent_tools_test.go`）：每个工具都测了拒绝、超时、客户端离线和越面板四种情况；没有面板令牌的注入请求被丢弃。
- **通知卡片与小窗**（`ai_notice_test.go`、`quick_ask_test.go`）：L3 不能在卡片上批准，回答只认发出通知的窗口；小窗只交给同一面板的主窗口。
- **前端**：拖放来源检查（`agent-collab.test.ts`）、离线副本的上限和按用户隔离（`ai-offline-cache.test.ts`）。
- **未测**：在真实客户端里的原生确认框（外观、置顶、挂在哪个窗口）、撤销入口，以及每种能力在真实页面上的首次使用流程，等用户统一实测。

# 逐模块修复与生产验收 · 2026-11-06

对应审查：[逐模块审查](../reviews/2026-11-06-module-review.md)。本轮交付 MR01–MR10 和 RK01–RK03 共 13 项修复，生产版本 `v1.1.0-6889775c-r306`，运行源码 `6889775c79ae521c0caf8aabd233bfaf3951d055`。保留现有 Warm stone UI、组件、字体、布局及权限/审计链路。HTTP 8080 模式保持。

13 项修复代码均已部署。下表分别说明验证层级；没有把缺少真实环境或未执行的业务验收标成通过。原审查文档保留修复前事实。

| 编号 | 已交付修复 | 验证结果与边界 |
|---|---|---|
| MR01 | 最后管理员检查、计数、修改/删除放入同一写事务；SQLite 先获写锁，PostgreSQL 先获事务级咨询锁 | SQLite 双 Service 并发通过；生产 PostgreSQL 独立 schema 实际并发禁用/降级/删除均只允许一个成功，剩 1 管理员；未变更真实账号 |
| MR02 | MFA 挑战在校验前原子领取；错误验证码有界恢复，锁定不恢复 | 真实 CompleteMFA Service 并发/重放回归通过；账户适配器隔离，未操作生产账号 MFA |
| MR03 | Redis 切换连接/主机/逻辑库立即使旧详情、草稿与异步操作失效 | 生产 Chrome→API→web03 Agent→原生 Redis 通过：切 db14→db15 清草稿，新库值未改变 |
| MR04 | Redis 读取与写后刷新绑定连接身份、键及请求序号 | 上述原生 Redis 验收中，实际 A 读取延迟返回不覆盖 B；B 编辑保存成功、A 保持原值；独立临时键全部删除 |
| MR05 | 恢复验证先精确确认目标库，再连接目标库读元数据；MySQL size 显式绑定目标 | 命令构造/精确匹配/缺失目标回归通过；本轮未执行原生 MySQL 完整备份恢复。存在、可连接及元数据可读不等于备份内容一致 |
| MR06 | 数据库表写入绑定操作身份；切表后旧写入不能刷新旧表；凭据/端口变化重建对应浏览器 | Chrome 实际 React 组件 + 隔离 API 时序通过；未把它当成原生 SQL CRUD 全矩阵 |
| MR07 | 证书使用共享查询生命周期；切主机隔离旧响应，同主机失败保留旧数据并显示既有 ErrorNotice | Chrome 实际组件跨主机/503 回归通过；生产网站页读取正常；未签发真实证书 |
| MR08 | 自动恢复主机上下文只更新选择，不修改当前 URL；主动导航保持原逻辑 | 生产清除独立浏览器的主机选择后，K8s、任务、审计、告警、安全、AI、应用、设置 8 路由均保持，0 页面异常 |
| MR09 | 通知删除/未读缓存按面板源及账号隔离；不导入历史全局隐藏键 | 两身份/两面板存储回归通过；生产通知页面实际删除、恢复、账号范围 key 通过；未执行真实双账号切换验收 |
| MR10 | 测速测试的回环服务设置受控延迟，保留 TTFB>0 断言 | Windows 连续 20 次通过；仅修测试稳定性，未改变生产测速指标 |
| RK01 | 穿透使用当前创建者身份与授权；建连检查，活动流每 5 秒复查；撤权关闭监听及连接 | 原生 loopback TCP 长连接撤权回归通过；未撤销生产真实账号或映射 |
| RK02 | 通知加密持久队列，最多 256 项/2MiB、8 并发、20 秒超时、最多 4 次投递；投递前复查通道 | 12 条突发、503 重试、停用阻止投递、SQLite 文件重开通过；生产独立 PostgreSQL 库关闭重开后原生 HTTP 接收 12 成功、共 13 请求、峰值 8，密文无正文；0 外部收件人 |
| RK03 | VNC 等实际绘图矩形及渲染 flush；RDP 观察可见图层绘图指令并等待渲染 flush；不读 alpha 判首帧 | Chrome + 实际 noVNC 1.7 / Guacamole + 原生 WebSocket 协议与图像通过：仅 resize / size+sync 计数 0、绘制合法黑色像素后计数 1；未执行真实 Windows RDP/VNC 新连接 |

## 门禁、发布与回归

- Go 全量 `go test -p4 ./... -timeout8m` 通过；重点包重跑与 vet 通过。完整日志 `build/module-repair/go-all.log`、`backend-complete.log`、`vet.log`。
- 前端 91 文件、372 测试通过；typecheck 通过。实际 Chrome 五场景全部通过，包含原生 noVNC / Guacamole 渲染器、Redis、数据库切表与证书异步。日志 `frontend-final.log`、`rdp-typecheck.log`、`browser-final-complete.log`。
- 发布包由不可变提交构建；前端、桌面端均重建，桌面 `2.0.306` 签名包随发布交付，不代表用户正在运行的旧桌面客户端已完成更新。契约、schema、release gate 通过。
- Gitee 分支 `feature/v1.1-development` 已推送运行源码；构建包文件逐项校验后升级，生产 `health=ok`、`ready=ready`、schema28、运行 commit 一致，前端哈希 `1848abb6e00bf4101b3f94df24a267e0ec4a9bb093d14975b19c39742f8159b6`。Linux web01/web03 Agent 升级成功。
- 生产 Chrome 检查 36 导航入口、15 web03 主机入口及 K8s/VM 复查、8 全局路由。0 JS 页面异常、1440/390 无文档横向溢出。短等待曾将 Compose/K8s/VM/端口/网站判为内容不足；延长等待后逐页读取可见内容与截图确认。VM 页面准确提示未启用，不计可用功能通过。
- 首次原生 Redis、通知及 PostgreSQL 并发实测在 r305 完成；r306 仅补强 RDP 首帧，后端业务代码未改变。r306 重新检查 health/ready、桌面包版本和 Chrome 页面。

- 原始证据：`route-context-browser.json`、`host-modules-browser.json`、`modules-browser.json`、`browser-recheck.json`、`notification-browser.json`、`redis-real-browser.json`、`postgres-concurrency.log`、`postgres-outbox.log`，均在项目 `build/module-repair/`。

## 性能与持久化边界

- r305 生产验收后 cgroup `MemoryCurrent=57499648`（约 54.8MiB）、TasksCurrent=9。20 次串行 loopback health 点测：P50 2.006ms、P95 2.358ms、最大 7.392ms；不是容量压测，也不能据此宣称较旧版全面加速。
- r306 最终点测：MemoryCurrent=55345152（约 52.8MiB）、TasksCurrent=9；20 次串行 loopback health 的 P50 1.977ms、P95 7.169ms、最大 7.885ms。和 r305 采样负载/阶段不同，不作版本性能优劣结论；原始记录 performance-final-point.log。
- 队列空闲每 5 秒一次小型 settings 读取；只保留一份有界加密队列。活动穿透按流每 5 秒复查，不按数据包查库；每规则最多 128 流，满额场景尚未压测。
- 通知保证单面板进程下的有界持久重试、至少一次语义；远端接收后本进程崩溃可能重复。Done 回调只在内存中，重启后不能回填原回调关联事件的状态；通道投递结果仍持久记录。未宣称 exactly-once 或多副本协调。
- VNC 对 noVNC 1.7 的内部解码接口有适配依赖，新增真实协议/渲染回归；升级该依赖必须重跑。

## 保留为未执行 / 环境限制

原生 MySQL 完整备份恢复、原生 SQL 写入切表全矩阵、真实双账号切换、生产映射撤权长连接、真实 Windows 桌面新连接，本轮未完整执行，不标 PASS。隔离时序与原生 loopback/渲染器测试分别列在上表。

生产无 `/dev/kvm`，VM 容量 503 与页面说明一致；无异地目标/副本的环境不能验异地灾备。已有 MCP 工具注册 AVAILABLE 不代表每项实际调用，本轮没有付费模型调用。这些不因本轮 13 项代码修复而关闭。

临时 PostgreSQL schema、远端探针二进制、Redis 临时键均已清理；未更改真实账号、业务数据、外部通知目标或全局代理策略。Git 推送期间的临时路由排除已恢复。验收浏览器临时目录也固定在项目 build/tmp/browser；主机工作台远程桌面正确路径为 /hosts/:id/desktop，不能用 /remote-desktop 后缀冒充该子页面。

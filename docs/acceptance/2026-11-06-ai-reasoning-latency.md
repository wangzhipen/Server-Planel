# AI推理程度与等待优化生产记录

2026-11-06。生产版本v1.1.0-c14f1192-r302，应用源码c14f1192，schema28。代码已推送Gitee feature/v1.1-development。保持现有配色、字体和UI框架。

## 如何使用

AI助手输入框下方点击“推理：默认”，选择低、中、高或极高。默认沿用回答模式，手动选择覆盖推理强度；按服务商和模型分别记住选择。管理员在同一菜单点击“检测推理能力”，未通过的档位保持禁用。刷新后保留选择，其他模型不沿用此模型的能力结果。

## 实际检测结果

| 模型 | 已验证接口接受及校验的档位 | 未确定档位 |
|---|---|---|
| gpt-6.1-terra | low,medium,high,xhigh | 无 |
| gpt-6.1-sol | low | medium,high,xhigh |

Terra的低和极高另外完成真实页面发送、后端追踪、回复持久化；最终样本分别6.456秒和8.485秒。Sol其余档位未通过本次有界检测，未强行开放，也不声称其永久不支持。此检测证明网关接口接受及校验参数，无法证明网关后端的模型身份或内部推理量。

## 完成的优化与保护

- GPT-6.1支持reasoning_effort和max_completion_tokens，默认快速/标准/深度分别采用低/中/高；手动档位覆盖三种聊天路径。未验证、过期或不支持的手动值由后端拒绝，不能仅绕过前端发送。
- 强制最后总结轮移除禁用的工具定义；提示模型合并互不依赖的只读调用、复用已有证据。不减少长任务轮数，不移除MCP、权限、审批或验证。
- 等待提示按当前模型轮次计时，工具执行时不再错误地提示“模型响应慢”；保留既有停止功能与样式。
- 追踪补齐连接池/连接复用、DNS/TCP/TLS结束、请求发送、底层重试及请求/schema字节量；工具耗时包含prefetch，汇总重复运行不累计错误。只记录元数据，不记录提示、密钥或工具正文。
- 推理检测最多5次短请求（4档+非法值对照），每次20秒、总110秒、输出上限128tokens；全局单并发、一分钟内复用、七天过期，接入地址/密钥/模型变化使缓存失效。受预算限制，计入用量并记录管理员审计。页面刷新不会自动计费探测。

## 速度证据与限制

短提示单次有效对照：Terra2.110秒→低档1.644秒，Sol6.990秒→低档2.759秒；不能当作稳定提速比例。

相同只读工具任务（读取主机数量，两轮模型请求、一次panel_overview）结果：

| 模型 | r300升级前 | r301升级后独立样本 |
|---|---|---|
| Terra | 13.205秒 | 17.712秒 |
| Sol | 8.133秒 | 10.768秒 |

**完整工具任务未证明稳定提速，不能报告“慢连接已彻底解决”。** r301另有与能力检测并发的样本12.661/11.503秒，保留但不作为隔离对照。r302仅修复能力判定，未把r301性能样本改称r302性能结果。

新追踪表明这些工具请求已复用连接，获取连接/发出请求通常为毫秒级；主要仍在等待上游响应。实际native tools定义约24858字节，请求约37.8–44.4KB，已量化但本轮没有进一步裁剪普通轮次目录，以免增加发现工具的往返或影响功能。强制总结轮减载不等于所有回答都已减载。

## 生产验收

| 检查 | 结果 |
|---|---|
| 生产版本与登录 | 通过（生产真实） |
| 清理上次脚本产生的独立验收会话 | 通过（生产真实） |
| gpt-6.1-terra真实检测结果与可选档位 | 通过（生产真实） |
| gpt-6.1-sol真实检测结果与可选档位 | 通过（生产真实） |
| 选择低推理并真实请求、追踪与刷新保留 | 通过（生产真实） |
| 极高推理真实请求 | 通过（生产真实） |
| 拒绝未验证档位且不发送上游 | 通过（生产真实） |
| 桌面与窄屏菜单布局 | 通过（生产真实） |
| 主机列表读取与页面错误 | 通过（生产真实） |

共9项（含验收会话清理），失败0，页面脚本错误0，残留验收会话0。1440及390宽度菜单均在视口内，截图已查看。主机列表真实读取正常。

- 前端88文件369测试、类型检查、文案门禁通过；AI/service/api/server整包通过。web首次在资源生成期间因manifest与资源不一致失败，最终资源下web/api整包重跑通过，不把失败记成通过。
- 新增回归覆盖参数覆盖、能力正负对照、泛化错误、未知状态、密钥变化与过期、并发与管理员权限、工具区间、重试、复用及最后轮schema。最终补丁定向回归通过。
- 构建与发布门禁、包校验、r302生产健康/就绪检查通过；就绪检查包含数据库/MCP/监控/桌面/Agent等。不是这些模块全部业务CRUD回归。
- 生产内存点测约43.4MiB，NRestarts=0，机器可用约529MiB。无新增后台模型轮询；这些点测不代替长时负载或容量证明。
- 原生Windows客户端交互、全部模型、长时压力未执行；不标通过。中高档完成参数探测，未逐档执行完整业务任务。

## 本轮踩坑与纠正

r301真实验收发现非法档位返回HTTP400，但网关将错误统一为中文message/type=invalid_request_error，不含reasoning_effort字段名；初版保守判为未知，未开放档位，不能算该功能已通过。r302仅对“同一payload合法值成功、只改为非法值返回该JSON400”的负对照接受泛化错误，普通档位的泛化400仍未知；同时兼容空格/dot等错误格式，旧缓存版本失效。未部署的94b1e9e8候选不算生产版本。

第一次页面脚本未等待会话选中和模型终态，就断言消息不存在；对应生产trace实际成功。后一次用Playwright response.finished等待fetch SSE发生挂起，服务端实际3.663秒成功。最终脚本改为等会话选中、服务端trace终态和UI停止状态，实测通过；只退出该验收进程及子进程，确认内容为本脚本固定提示后清理遗留会话。失败证据保留，未放宽模型成功/回复持久化断言。

新路由首次contractgen进程仍嵌入旧generated注册表，再编译运行生成器、更新manifest后contractgate通过；文案标签使用双语二元素对，未添加白名单。相关注意事项已写入HANDOFF.MD。

## 代码与证据

核心：internal/ai/reasoning_capability.go、model_traits.go、stream.go、provider_http.go、service.go、trace_store.go；业务/接口：internal/service/ai/service.go、internal/api/ai_handler.go、contracts/ai.yaml；UI：frontend/src/components/reasoning-effort-picker.tsx、frontend/src/pages/ai-assistant-page.tsx、frontend/src/components/ai-ops-center.tsx。

证据在build/ai-speed：browser-r302-accepted/result.json、chat-low.json、chat-xhigh.json、menu-1440.png、menu-390.png；native-before.json、native-after.json、native-after-concurrent.json；provider-valid-ab.log、provider-error-classification.log；frontend-final-fixed.log、backend-final.log、web-api-final-assets.log、reasoning-generic-fixed.log、release-r302-final.log、deploy-r302.log、performance-final.log。只保存脱敏元数据与脚本自己的验收内容。

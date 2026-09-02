# V8.9 Release Gate Closure

## Scope

本次变更针对生产验收期间发现的真实问题，闭合 React V8.9 的 AI 普通对话发送门槛、直连主机凭据配置链路、凭据接口契约、凭据引用保护、前端敏感字段清理和 Agent 离线服务错误映射。没有修改生产数据库中的业务数据，也没有把任何生产密钥写入代码、测试、日志或文档。

## Fixed defects

- AI 助手不再把“必须先选择且能力已就绪的主机”错误地作为所有对话的发送条件。普通对话只要求输入内容和可用 Provider；需要主机上下文的诊断仍由后端主机授权和能力检查保护。
- AI 助手不再自动选择列表中的第一台主机，未选择主机时不会把空的 `hostId` 发送给对话创建和聊天接口，避免离线主机隐式阻断通用对话。
- Hosts 页面新增服务端凭据创建对话框。用户名与密码/私钥通过 V8 管理员接口提交，服务端使用既有加密 Resolver 保存，响应只返回 ID、展示名和 configured，不返回秘密材料。
- 补齐 `credentials.create/update/delete` V8 路由、生成客户端和 Gateway 权限表，并增加管理员、普通成员、秘密脱敏、生命周期和网关穿透测试。
- 编辑已有直连主机时允许保留当前凭据引用，不再因为前端不回显凭据而无法保存；新建直连主机仍强制选择凭据。
- Agent 主机离线时，服务列表在打开底层操作前返回明确的 Service Unavailable 语义，避免把离线状态伪装成通用 500。
- 凭据 PATCH 已与 POST 分离：未知凭据返回 404，不再通过 SQLite upsert 意外创建或覆盖记录；删除前检查所有主机引用，被引用时返回 `CREDENTIAL_IN_USE` 和 `usageCount`，保护 V8 与兼容 V4 路径的业务关系。
- 主机凭据弹窗在成功、取消、Esc、遮罩关闭和重新打开时清空密码/私钥 React state，失败重试期间才保留输入，避免关闭后秘密继续停留在前端状态。
- 重新生成静态契约和前端清单，保证契约变化后嵌入资源哈希仍与运行时一致。

## Verification status

已真实执行：

- React TypeScript 类型检查、Vite 生产构建。
- React Vitest：67 个测试全部通过。
- `go test ./... -count=1` 全量通过。
- `CGO_ENABLED=1 go test -race ./... -count=1` 全量通过。
- `go vet ./...`、`go build ./...`、契约门禁和嵌入静态资源检查通过。
- V8 credential lifecycle HTTP 测试覆盖 create/update/delete、管理员边界、秘密不回显、未知 PATCH 404 和被主机引用时禁止删除；主机引用计数也有单元测试。

尚未宣称通过：

- 生产环境登录后的每一个破坏性按钮、真实 Agent 主机操作和真实 Provider 对话仍需在最终候选包部署后按授权范围执行。
- 内置 Browser 控制通道此前因本机 kernel assets 路径初始化失败而阻塞；若重试仍失败，报告中保留环境阻塞，不以 HTTP 或单元测试替代浏览器验收。
- React Core 仍通过受保护的 V8 compatibility adapter 调用既有服务，尚未完成 Legacy-free 的全原生重构；这属于架构收口项，不伪造为已完成。

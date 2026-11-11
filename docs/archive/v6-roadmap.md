# Server Panel V6 Roadmap

当前开发分支：`feature/v6-product`

V6 以 V5 的 Go Service / Executor / Agent-SSH 边界为基础，目标是个人和小团队服务器管理面板。V6 不引入 Node/Python 后端，不引入 CMDB、审批流或复杂组织权限。

## 已开始的垂直切片

- 前端共享 API client：`web/static/js/v6-api.js`，统一 JSON 错误处理和同源凭据。
- App Template 元数据：JSON 数据驱动，包含版本、镜像、端口、环境变量、Volume、依赖，不把模板清单散落在 Go 逻辑中。
- Host 分组与标签：SQLite 持久化、HostAccessResolver 读取边界、管理员写入审计。
- Plugin Manager：插件注册、版本、启停和内置插件保护；插件没有 Shell、凭据或数据库执行能力。

## 后续垂直切片

1. App Marketplace 的受控安装/升级/卸载/日志 Task Center 闭环。
2. Website SSL 证书生命周期和配置回滚验收。
3. Dashboard 多服务器分组聚合与健康摘要。
4. AI 只读 Context 扩展到 Logs、Tasks、Website、Database、Backup。
5. install/upgrade/rollback 的环境预检和失败回滚证据。
6. Community/Professional License 功能矩阵的服务端校验。

每个切片必须补 API、权限、Task、Audit 测试，再进行真实 Linux 和浏览器验收。

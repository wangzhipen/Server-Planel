# Server Panel V7 Ecosystem Roadmap

开发分支：`feature/v7-ecosystem`

V7 建立在 V6 的 Go Service / Executor / Agent-SSH 边界上，不重写核心架构，也不引入企业级 CMDB、审批流或复杂组织权限。

## 当前切片

- Plugin Marketplace：插件作者、依赖、来源、安装、卸载、升级、启停和内置保护；插件仍没有 Shell、凭据或数据库执行句柄。
- Application Template Marketplace：应用模板分类、作者、评分、仓库来源和安全搜索过滤；部署仍复用受控 Docker Compose/Task Center。
- Automation Center：持久化 Trigger → Task → Action 配方；当前仅允许 health check、backup 类型，禁止自由 Shell 文本。
- License 商业边界：Community/Professional edition 和服务端 feature matrix。

## 后续切片

1. 在线插件/应用仓库同步与签名校验。
2. 应用完整生命周期 Task（安装、升级、卸载、日志）和版本回滚。
3. 自动化定时调度、Webhook、任务中心统一审计。
4. Agent 自动发现、升级和版本状态中心。
5. 自定义监控指标、阈值策略和 Webhook 通知。
6. 备份策略模板与备份任务市场。
7. 云资源只读统一视图、AI 健康报告和跨模块 Context。

真实 Linux、浏览器 Smoke 和在线仓库验收必须在对应环境具备后逐阶段执行。

# V7 Release Notes

当前状态：`feature/v7-ecosystem` 的首个生态切片，尚未合并 `main`，不能标记为最终 `SERVER PANEL V7 ECOSYSTEM COMPLETE`。

## 本次变更

- 插件市场元数据和生命周期 API：安装、卸载、升级、启停、依赖保护。
- 应用模板目录增加分类、作者、评分、仓库来源和安全搜索过滤。
- 自动化中心持久化 Trigger → Action 配方，支持手动执行健康检查和备份动作。
- License 增加 Community/Professional edition 与服务端 feature matrix。
- 新增 V7 页面、共享 API Client 复用和迁移表。

## 验收状态

- 已执行：`go test ./...`、`go vet ./...`、`go build ./...`、Linux/amd64 构建、`CGO_ENABLED=1 go test -race ./...`，以及当前仓库 31 个 JS 文件的 `node --check`。
- 环境限制：真实浏览器 Smoke、真实 Linux Agent/SSH、在线仓库同步、Webhook 和云厂商 API 尚未执行。
- 未完成：完整应用生命周期、定时调度器、Agent 升级中心、自定义指标、备份策略市场、AI 主动健康报告。

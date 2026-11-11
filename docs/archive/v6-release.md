# V6 Release Notes

## 当前状态

当前为 `feature/v6-product` 开发分支的首个产品成熟度切片，不是 V6 最终发布，也未合并 `main`。

## 本次变更

- 新增插件注册/启停 API 和管理页；内置插件保护。
- 新增服务器分组、标签和 Host 元数据 API/管理页；member 越权返回 403。
- App Center 模板元数据扩展为 JSON 数据驱动：版本、镜像、端口、环境变量、Volume、依赖。
- 新增共享前端 `v6-api.js`，供 V6 页面统一请求和错误处理。
- 新增 migration schema 与文档。

## 验收状态

- 已执行：`go test ./...`、`go vet ./...`、`go build ./...`、`CGO_ENABLED=1 go test -race ./...`、Linux/amd64 交叉构建，以及 87 个 JS 文件的 `node --check`。
- 待执行：全部浏览器 Smoke、真实 Linux Agent/Direct SSH、应用模板真实 Compose 部署。
- 环境限制：未提供可安全验证的当前 Linux Host Key 指纹时，不会绕过 Host Key。

## 已知未完成项

Website SSL、完整 App 生命周期 Task、Dashboard 健康摘要、AI 多模块 Context、部署预检/回滚和 Community/Professional 功能矩阵仍需独立阶段实现，不在本次文档中虚报完成。

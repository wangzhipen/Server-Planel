# V6 Architecture

```text
Browser
  |
  v
HTTP API / shared v6-api client
  |
  v
Service Layer (auth, HostAccessResolver, groups/tags, plugins, app templates)
  |
  v
Task / Audit boundaries
  |
  v
Executor Layer
  |
  +--> authenticated Agent Tunnel
  +--> Direct SSH + mandatory Host Key callback
  |
  v
Linux host
```

## Security boundaries

- 所有 Host 读取和写入先经过 `HostAccessResolver`；admin 自动拥有启用 Host，member 只读取授权 Host。
- Plugin 只保存元数据和启用状态；内置 Docker/Website/Database 插件不能被停用，插件不获得任意命令、Credential 或数据库句柄。
- App Template 只提供受控 Compose 路径和元数据。浏览器不上传 Compose、Shell 或明文 Secret；实际模板/环境文件由部署管理员预置在 Compose roots。
- Audit 记录用户、Host、模块和结果；敏感字段继续沿用统一脱敏规则。
- Direct SSH 必须使用 known_hosts 或显式指纹回调，不允许跳过 Host Key。

## Persistence

V6 新增 `host_groups`、`host_tags`、绑定表和 `plugins`，由 migration schema 创建；旧用户、Host、权限、任务和审计表保持不变。

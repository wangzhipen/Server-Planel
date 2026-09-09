# V8 real remote acceptance and release readiness (2026-09-09)

项目：`D:\\1\\qoder-main-finalization`
分支：`feature/v8-final-hardening`
基线：`b2edbc145cfcb23a5858175b33cfb20f6e82263d`

## 本轮真实执行

- SSH 到 `192.168.64.125` 的只读连通性、主机标识、进程和磁盘检查成功。
- 该主机返回 `web01-64.125`，运行旧 Node `server.js`、`server-panel-v4-agent`、Redis、Docker 和 MySQL。
- `/opt/server-panel/acceptance/v8/DISPOSABLE` 不存在，未发现可重建/可销毁标记。
- 使用已配置的真实 Provider 地址和模型进行最小无写入请求，返回 HTTP 403（认证失败分类）；没有触发软件工具、远端写操作或不可逆动作。

## 验收矩阵

| 项目 | 状态 | 证据 |
|---|---|---|
| V8 Runtime Only / React Only | PASS | `v8onlygate`、React 构建、生成合同和资源检查 |
| Nginx 1.20.1 Remote | NOT EXECUTED | 当前目标不是可丢弃主机 |
| Redis / Database / Node.js / Docker / Monitoring Remote | NOT EXECUTED | 当前目标包含历史业务服务，未执行写操作 |
| Multi Software AI Plan | LOCAL FIXTURE PASS | Catalog/依赖排序/Task/Verification fixture |
| AI Real Provider Write | NOT EXECUTED | Provider 最小请求返回 403；无真实写入 |
| AI Failure Matrix / Strong Confirm | CODE + FIXTURE PASS | 服务端确认、权限、失败保留和取消测试 |
| React / AI State Consistency | CODE + FRONTEND TEST PASS | React typecheck、65 项测试、生产构建 |
| Remote Destructive Matrix | NOT EXECUTED | 没有安全隔离目标 |
| WS Long Disconnect | CODE + RACE PASS | WS guard、断线清理、背压测试和全量 race |
| Browser Full Acceptance | NOT EXECUTED | 本轮未启动可用 Panel 浏览器实例 |
| P0 / P1 | 代码门禁 PASS | Go test/vet/build/race、前端门禁、合同和 V8-only 门禁通过 |

## 发布结论

V8-only 源码、构建和本地可丢弃 fixture 已通过；真实远端软件生命周期、真实 Provider AI 写操作和完整浏览器验收不能在当前条件下安全执行。不能输出 `V8 REAL REMOTE ACCEPTANCE PASS`、`V8 AI SOFTWARE AUTOMATION REAL ACCEPTANCE PASS`、`V8 FINAL SYSTEM ACCEPTANCE PASS` 或 `V8 RELEASE READY`。

继续验收需要用户提供明确标记为 `test01` 的可重建主机（SSH/Agent 可用、允许安装/删除、结束后可销毁）以及可用的 Provider 凭据/模型权限。当前 `192.168.64.125` 不满足该前置条件。

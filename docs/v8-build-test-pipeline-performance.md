# V8 Build/Test Pipeline Performance

日期：2026-09-10
分支：`feature/v8-secure-remote-connectivity`

本轮只优化验证流水线和生成/资源流程，没有删除测试、降低断言、跳过安全门禁或改变业务行为。Full Gate 在收到性能优化要求前已经启动并完成；按要求优化后不重复运行 Full race。

## 基线与当前验证

| 指标 | 优化前 Integration（正常串行） | 优化后诊断 Integration（本轮脏工作树） | 说明 |
|---|---:|---:|---|
| Go test `./...` | 90.49s | 60.88s | 两次均实际执行，后者使用正常 cache |
| Go vet `./...` | 52.61s | 55.84s | 实际执行 |
| Go build | 68.07s（`./...`） | 52.04s（3 个 release cmd） | 去除 library 重复构建 |
| Frontend typecheck | 18.94s | 19.32s | TypeScript incremental |
| Frontend tests | 11.48s | 11.50s | 23 files / 69 tests |
| Frontend production build | 36.37s | 36.07s | 每轮一次 Vite |
| Panel staging | 37.37s | 1.85s | `build:panel` 不再二次运行 Vite |
| Assets check | 1.69s | 1.74s | 当前引用资源 0 缺失、0 未引用 |
| Contract generation | 22.89s | 34.72s | 本轮修改 generator，触发 dirty generation |
| Manifest/gates/security | 50.97s | 46.04s | Integration security tests 后续由总 Go test 覆盖，静态 gate 保留 |
| Integration 总计 | 389.99s | 320.98s | 诊断轮约 17.7% 下降；优化后仍受脏 generator 和首次编译影响 |

提交后正常缓存工作树（无 contract 输入修改）已实测跳过 contract generation，且 Tunnel/Relay Integration Gate 只做静态隔离检查；完整测试由同轮 `go test ./...` 覆盖。最终脚本输出的 `TOTAL INTEGRATION TIME` 作为本轮实测值，未用估算替代。

## 提交后缓存 Integration 实测

提交 `76db344` 后，在跟踪文件干净、保留既有未跟踪验收产物的工作树上执行：
`powershell -NoProfile -ExecutionPolicy Bypass -File .\scripts\v8-gates.ps1 -Gate integration`

| 步骤 | 实测耗时 | 结果 |
|---|---:|---|
| Go test `./...` | 59.00s | PASS，正常 cache |
| Go vet `./...` | 55.65s | PASS，正常 cache |
| Release targets（panel/agent/panelctl） | 47.75s | PASS，正常 cache |
| Frontend typecheck | 18.14s | PASS，incremental |
| Frontend tests | 11.45s | PASS，23 files / 69 tests |
| Frontend production build | 36.21s | PASS |
| Panel staging | 1.76s | PASS，消费既有 dist |
| Assets / Manifest / Contract / V8-only / Security | 9.61s | PASS |
| Contract generation | 0s | SKIP，输入未变化 |
| Integration 总计 | **240.46s** | **PASS** |

最终 FAST 复核输出 `TOTAL FAST TIME: 77.00s`；其受影响包为 `cmd/panel`、`internal/api`、`internal/web`，前端类型检查、Contract dirty check 和 V8-only changed-surface gate 均通过。

Full Gate（优化前启动、优化前脚本）实际结果：Go test 59.10s、vet 55.45s、release 前的全包 build 57.18s、未缓存 test 69.75s、`CGO_ENABLED=1 go test -race -p 1 ./... -count=1` 778.01s，全部 PASS。该 race 结果保留为本轮 Full 证据；优化后未重复执行 Full。

## 流水线变更

| 级别 | 当前行为 | 覆盖保证 |
|---|---|---|
| FAST | `resolve-go-packages.ps1` 从 Go import 图计算变更包及反向依赖；无 Go 变更则跳过 Go test；前端 typecheck，前端有变更才跑测试，Contract dirty check、V8-only changed-surface gate | 不按目录字符串猜测依赖；共享 contract/runtime 包变更自动扩大为 `./...` |
| INTEGRATION | 全包 Go test/vet；只构建 `cmd/panel`、`cmd/agent`、`cmd/panelctl`；一次 frontend build，`build:panel` 只消费 `frontend/dist`；资产、Contract、Manifest、V8-only、Tunnel/Relay gate | Library correctness 由 test/vet，发布产物由真实 cmd build；不执行全包 uncached/race |
| FULL | Integration 全部内容 + uncached test + `CGO_ENABLED=1 go test -race -p 1 ./... -count=1` + sensitive scan | race 和完整安全扫描仍保留 |

所有 Gate 使用正常 Go/npm cache，不调用 `go clean -cache` 或 `go clean -testcache`。每个步骤输出 wall time、cache mode 和结果；脚本末尾输出 `TOTAL FAST TIME`、`TOTAL INTEGRATION TIME` 或 `TOTAL FULL TIME`。

## 重复工作消除

- `frontend/scripts/build-panel.mjs` 不再调用 `npm run build`；它要求已有、且使用 `/static/react/` base 的 `dist`，只清理 panel staging 的生成资产并复制当前引用文件。
- `frontend/vite.config.ts` 在 production 默认使用 `/static/react/`，避免 staging 后浏览器请求 `/assets/*` 的错误路径。
- `cmd/contractgen` 和 `cmd/manifestgen` 在内容相同的情况下不重写文件；本轮重复运行的生成输出 SHA-256 保持一致，`NOOP_CONTENT_IDENTICAL=True`。
- V8-only 扫描从每个 root 多次 WalkDir 改为仓库单次遍历，并在非 runtime 分支尽早 `SkipDir`；CURRENT_RUNTIME roots 未缩减。
- Tunnel/Relay Integration Gate 不重复运行四个 Go 包测试（它们已在同轮 `go test ./...` 中覆盖）；Full/单独运行时仍执行完整受影响包测试。

## 安全与覆盖

`tunnel-security-gate.ps1` 仍检查运行时 TLS bypass、防火墙命令隔离和显式桌面 provisioning 入口；`sensitive-scan.ps1` 在 Full 中扫描高置信度私钥、API key 和凭据字面量。Contract Gate、Manifest Gate、V8-only Gate 和当前资源检查均保留。测试覆盖未减少：前端 69 项，Go 全包测试、uncached test 和 Full race 均保留。

## 慢点与后续基准

当前最慢的稳定阶段是 Windows 上 `go vet`、release linking 和 Full race；Full race 的 778.01s 是真实执行值，不能用 cache 结果替代。未改变 `-p 1`，因为本轮没有在不重复 Full 的前提下完成 `-p 2/-p 4` 的独立稳定性、峰值内存和失败率对比；这项基准应在专门的发布窗口执行，并记录 wall time、CPU、peak memory、flaky/failure。

没有把 10/100/500 Agent 压测伪装成单元测试结果；该项仍需隔离 Relay、Linux/Windows Agent 和可丢弃网络环境。

## 最终状态

- Test Coverage Not Reduced：PASS
- Security Gates Not Reduced：PASS
- Contract Gate / V8-only Gate：PASS
- Production Build：PASS
- Duplicate Frontend Build：0（`build:panel` 不再运行 Vite）
- Unnecessary `go build ./...`：0（Integration 使用 release targets）
- Full race：PASS（优化前本轮唯一一次）
- 真实跨 NAT/企业代理/RDP/10-100-500 Agent：NOT_EXECUTED / ENV_LIMITATION，详见 [Secure Remote Connectivity 验收报告](v8-secure-remote-connectivity-acceptance.md)。

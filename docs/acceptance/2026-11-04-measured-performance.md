# R11 实测门禁与验收边界

执行：仓库 frontend 目录 `npm run performance:gate`。Integration/Full 门禁也执行该入口。

保留原固定请求计划检查，但单独标为 synthetic。新增隔离浏览器实际挂载 HostsPage、共享查询 hook、现有主题和组件；接口使用测试数据，不连接真实主机。后台通过 loopback HTTP 执行实际 Gin handler、HostService、授权适配器和临时 SQLite 文件查询。

## 本轮实测（Windows，开发机）

| 主机数 / 页面宽度 | 页面接口数 | React 提交 | 累计渲染 | JS 堆 | 后端 20 请求 P95 | 后端 RSS |
|---|---:|---:|---:|---:|---:|---:|
| 10 / 390 | 8 | 12 | 53 ms | 34.4 MiB | 约 3 ms | 约 27 MiB |
| 100 / 768 | 8 | 12 | 187 ms | 40.2 MiB | 约 4 ms | 约 32 MiB |
| 500 / 1440 | 8 | 12 | 591 ms | 73.1 MiB | 约 8 ms | 约 36 MiB |

浏览器各规模均验证：两订阅者共用一个请求；切换身份取消旧 transport；故意迟到的旧响应不能覆盖新身份；同一身份刷新返回 503 后保留全部主机记录且显示错误。截图随 Playwright JSON 报告保存于 build/performance。

后端实际同时执行上限为四个客户端，每规模 20 次请求；记录实际 handler 峰值并发、P95、分配字节、进程 RSS 及进程 I/O。Windows 使用原生进程计数；Linux 使用 /proc/self/status 和 /proc/self/io 的 rchar/wchar（包含命中页缓存的读写）。跨操作系统 I/O 原始值不能直接比较。

## 可失败约束

- 浏览器接口数 ≤14、React 提交 ≤40、累计渲染 ≤5s、冷启动页面可用 ≤15s、JS 堆 ≤256 MiB、旧身份渲染为 0。
- 后端 P95 ≤2s、该段总分配 ≤128 MiB、段末 RSS ≤512 MiB、进程读取 ≤128 MiB、写入 ≤8 MiB、测试的四客户端并发峰值 ≤4、结束后活动 handler 为 0。
- 每项前端预算有超限、缺失、NaN/Infinity/负值的反例检查；浏览器缺失、资源计数失败或执行超时均导致门禁失败。
- 普通 go test 不启用资源基准；专用入口设置 PANEL_PERFORMANCE_GATE=1，避免与其他测试争用资源。页面探针只在 fixture 入口，生产不挂 Profiler，不增加遥测或定时请求。

## 尚未证明的内容

这是开发机浏览器与后端实际执行，远端接口仍为隔离数据，不是 500 台真实 Agent 压测或生产容量承诺。Vite 开发构建的首屏含模块冷编译，不等同生产构建性能。此基线采于修复之后，不能追溯成修复前基线。未覆盖所有工作区/终端/文件页的性能、真实大镜像 I/O、长时间内存趋势和 Linux 门禁实际运行结果。

生产 r290 已读回版本和 schema27；账号登录后插件真实安装、启用、停用、详情读回及仅本次资源删除通过。生产资源点测 panel cgroup MemoryCurrent 约 50 MiB，可用内存 541 MiB、磁盘余量 39 GiB；这只是点测，不是负载容量证明。

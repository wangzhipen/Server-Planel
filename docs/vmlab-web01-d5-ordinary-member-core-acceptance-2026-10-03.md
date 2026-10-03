# web01 VMLab 普通用户核心链验收

- 验收入口：`http://192.168.64.125:3000`
- 运行候选：`v1.1-web01-d5cdf5d-appcenter-rc3`
- 运行源码：`d5cdf5dc32a43fae01034c4d4cd455a870f4fe49`；Schema：26

当前开发分支 HEAD `36d454a` 相对该运行源码仅包含部署脚本和文档改动；VMLab 运行代码没有变化。

本轮使用 Playwright 和系统 Chrome，以普通成员正常登录，通过产品页面和 V8 API 验证既有成员 VM `d7743e5b-aa21-5eac-946f-da4a60e51f9e`。该实例处于 ready，普通成员创建任务 `9b39e10e-ab41-5fa2-ae08-3e7445bf21cc` 为 success，任务归属与成员一致；自动注册 Host `host-vm-d7743e5b-aa21-5eac-946f-da4a60e51f9e` 启用且为 Direct SSH，地址 `10.253.0.100`。此处复用了已有产品创建/初始化结果，没有在本轮重新创建实例。

已真实通过：

- Terminal 页面建立目标 Host 的 `/ws/v8/terminal` 会话；客户机身份为 `ubuntu`。DNS 能解析 `archive.ubuntu.com`，该客户机访问官方 Ubuntu Release 文件的 HTTPS 返回 200；`sudo -n apt-get update -qq` 退出码为 0。
- Files 页面上传测试文件、编辑并重新打开校验、下载后逐字节比对；下载文件与客户机读取时 SHA-256 均为 `d9cf778ee09088f119f37c63bfcb9a7eeda72cc850983c19270baed9ba20d5e9`。为后续重启持久性核验，再将该专用文件更新为 `power-cycle-ready`，最终 SHA-256 为 `2a8ae726b28321fe6b678d4d4890956e3315a3fd8e7dbdc42bf9ff0a0c9a9747`；该文件保留在 `/home/ubuntu/`。
- Software 页面由该普通成员安装低风险 `acl`。Software Task `07f6ed29-41af-4c0d-8f79-eb73c31916e5` 和 Task Center 均为 success；产品库存为 `2.3.2-1build1.1 / installed`，客户机 `dpkg-query` 与 `getfacl` 均确认已安装。
- 产品正常关机 Task `89bda5de-9349-5bc6-b7ab-9c12a3392f55`、开机 Task `26c81d5e-3602-5f42-9e10-32d4eb1e9d39`、独立重启 Task `e0adad59-4bc4-52a7-9adb-b0c8be0f9f7d` 均成功。开机和重启后 VM 均回到 ready；Host ID、IP `10.253.0.100`、SSH ED25519 指纹 `SHA256:KF7UhpRxrtXGNZARz8BggjZl+V6xvY+kUt7HplfYgUE` 及最终文件 SHA-256 保持一致。
- 重启后 Monitoring 产品页显示实时样本，API 状态为 `AVAILABLE`，来源 `direct_ssh`：CPU、内存、3 个磁盘挂载点、5 个网络接口均有数据；页面显示 CPU 97%、内存约 15.8%、根盘使用率 14.0%。
- 本轮使用另一普通成员复核 VMLab、Host、Task、Credentials 的跨用户隔离，未授权读取被拒绝或返回空列表；临时交叉测试成员已通过 Users 页面停用。临时验收管理员在确认另有活动管理员后也已通过 Users 页面停用。

删除回收未验收。web01 当前只有这台 VM，且它是保留中的测试实例，不能视为获准销毁的 disposable VM。最新容量 API 为 4 vCPU 总量、2 vCPU 宿主预留、2 vCPU 已承诺，可分配 CPU 为 0；内存可分配约 2.43 GiB，磁盘可分配 `10,721,689,600` 字节，Executor ready。没有可安全新建的独立销毁对象；本轮没有删除 VM、文件或其他持久数据。要完成删除回收验收，需要额外资源使一台新 disposable VM 的正式容量预检通过，或由用户明确决定现有保留 VM 可永久销毁。

本轮没有修改运行时代码，没有切换 Release，也没有重跑完整发布门禁。AI、Agent、多发行版、数据盘、桌面等项目未包含在本次验收范围内。

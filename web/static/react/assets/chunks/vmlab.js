const n=`# 虚拟机实验室与 Windows 客户端

## 虚拟机实验室 {#vmlab}

在你自己的电脑上开 Linux 虚拟机，自动接入面板，用来练习、测试脚本或搭建 Kubernetes 集群。虚拟机运行在本机，所以这个页面要在 **Windows 客户端**里打开。

- **创建**：选官方云镜像（Ubuntu Server、Ubuntu Minimal、Rocky Linux，也可以导入自己的镜像），设 CPU、内存、磁盘；创建后自动装好 Agent 并出现在「主机」里。
- **模板与克隆**：把配置好的虚拟机存为模板，从模板快速克隆。
- **快照**：随时保存和回到某个状态。
- **场景**：一键搭出常见环境（如多节点 Kubernetes）。
- **存储位置**：可以把虚拟机移到空间更大的磁盘。

第一次使用时客户端会准备 QEMU（离线安装包里自带，不用下载）。

## Windows 客户端 {#desktop-client}

从右上角用户菜单下载 \`ServerPanel.exe\`，双击运行，选择安装（按用户安装，不需要管理员权限）。

- 面板的所有页面，加上本机能力：远程桌面直接调用 Windows 远程桌面、本机端口转发、本地文件、虚拟机实验室、托盘告警。
- 自动更新：版本与面板保持一致，更新包有签名校验。
- 静默安装（批量部署）：\`ServerPanel.exe --install --quiet\`，加 \`--autostart\` 开机启动到托盘；退出码 0 表示成功。
- 卸载：Windows「设置 → 应用」，或 \`ServerPanel.exe --uninstall\`。卸载时分别询问是否删除客户端设置和**虚拟机数据**，虚拟机默认保留，重装后可以继续使用。静默卸载 \`--uninstall --quiet\` 保留一切，加 \`--remove-lab-data\` 才删除虚拟机。

目前客户端用自签名证书签名，Windows 可能提示"未知发布者"，选择"仍要运行"。
`;export{n as default};

// "Describe what you want" on creation wizards (plan I9).
import { definePageMessages } from "@/i18n";

const zh = {
  label: "描述你要什么，AI 帮你填好",
  fill: "填写",
  filled: "已填入 {n} 项：{fields}。请逐步检查后再提交。",
  nothing: "AI 没有给出能用的内容，换个说法试试。",
  placeholders: {
    site: "例如：给 blog.example.com 建一个反向代理，转发到本机 3000 端口，每天备份",
    database: "例如：给博客建一个 blog 库，再建一个只能用它的用户",
    vm: "例如：3 台 Ubuntu 机器做 K8s 节点，每台 2 核 4G",
    deploy: "例如：从 github.com/team/web 的 main 分支部署，npm 构建后用 pm2 重启",
  },
  fields: {
    domain: "域名", mode: "类型", root: "根目录", proxy: "代理地址", port: "端口", backup: "备份",
    name: "名称", user: "用户", permission: "权限",
    image: "系统", count: "数量", cpus: "CPU", memoryMb: "内存", diskGb: "硬盘", username: "登录用户", labNetwork: "实验室网络", start: "创建后启动", script: "首次启动脚本",
    repo: "仓库", branch: "分支", dir: "目录", build: "构建命令", deploy: "部署命令", healthUrl: "健康检查", healthSeconds: "等待秒数", keep: "保留版本",
  },
};

const en = {
  label: "Describe what you want and the AI fills it in",
  fill: "Fill in",
  filled: "Filled {n}: {fields}. Go through the steps before you submit.",
  nothing: "The AI gave nothing usable; try putting it differently.",
  placeholders: {
    site: "e.g. a reverse proxy for blog.example.com to local port 3000, backed up daily",
    database: "e.g. a blog database and a user that can use only it",
    vm: "e.g. 3 Ubuntu machines as K8s nodes, 2 cores and 4 GB each",
    deploy: "e.g. deploy github.com/team/web main, build with npm and restart with pm2",
  },
  fields: {
    domain: "domain", mode: "kind", root: "root", proxy: "proxy target", port: "port", backup: "backup",
    name: "name", user: "user", permission: "privileges",
    image: "system", count: "count", cpus: "CPUs", memoryMb: "memory", diskGb: "disk", username: "login user", labNetwork: "lab network", start: "start when created", script: "first-boot script",
    repo: "repository", branch: "branch", dir: "directory", build: "build command", deploy: "deploy command", healthUrl: "health check", healthSeconds: "wait seconds", keep: "releases kept",
  },
};

definePageMessages("wizardAssist", zh, en);

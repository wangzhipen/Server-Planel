// Bringing hosts over from other SSH tools in the desktop client (plan C6).
import { definePageMessages } from "@/i18n";

definePageMessages(
  "hostImportSources",
  {
    label: "从本机导入",
    ssh: "SSH 配置",
    putty: "PuTTY",
    xshell: "Xshell",
    xts: "Xshell 导出文件",
    found: "从「{source}」找到 {count} 台，核对后导入。",
    none: "「{source}」里没有找到 SSH 会话。",
    refused: "已在这台电脑上拒绝读取。",
    refusedRecently: "刚才在这台电脑上拒绝过，{seconds} 秒内不会再询问，之后可以再试。",
    failed: "读取失败：{error}",
    privacy: "只读取名称、地址、端口和分组，不读用户名、密钥和口令。",
  },
  {
    label: "From this computer",
    ssh: "SSH config",
    putty: "PuTTY",
    xshell: "Xshell",
    xts: "Xshell export",
    found: "Found {count} in {source}; review them, then import.",
    none: "No SSH sessions found in {source}.",
    refused: "Reading was refused on this computer.",
    refusedRecently: "Refused on this computer moments ago; it won't ask again for {seconds} seconds, then you can try again.",
    failed: "Could not read it: {error}",
    privacy: "Only names, addresses, ports and folders are read: no user names, keys or passwords.",
  },
);

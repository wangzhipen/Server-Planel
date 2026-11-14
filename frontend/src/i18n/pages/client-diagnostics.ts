// Client diagnostics uploaded to the panel (plan C10): the client's button
// and the administrators' card in System settings.
import { definePageMessages } from "@/i18n";

definePageMessages(
  "clientDiagnostics",
  {
    upload: "上传到面板",
    uploading: "正在打包并上传…",
    uploaded: "已上传到这个面板，管理员可以在「设置 → 系统 → 客户端诊断」查看，14 天后自动删除。",
    refused: "已在这台电脑上拒绝上传。",
    failed: "上传失败：{error}",
    title: "客户端诊断",
    description: "用户从 Windows 客户端上传的诊断包（日志和连接检查，已在用户电脑上去掉地址、账号和密钥）。保留 {days} 天，单个最多 {mb} MB，上传、下载和删除都记入审计。",
    empty: "还没有用户上传过诊断信息。",
    who: "{user}，{time}",
    files: "{count} 个文件，{size}",
    version: "客户端 {version}",
    expires: "{time} 删除",
    download: "下载",
    delete: "删除",
    confirmDelete: "删除 {user} 在 {time} 上传的诊断信息？",
    loadFailed: "读取失败：{error}",
  },
  {
    upload: "Upload to the panel",
    uploading: "Packing and uploading…",
    uploaded: "Uploaded to this panel. Administrators find it under Settings → System → Client diagnostics; it is deleted after 14 days.",
    refused: "Uploading was refused on this computer.",
    failed: "Upload failed: {error}",
    title: "Client diagnostics",
    description: "Diagnostics users uploaded from the Windows client (logs and connection checks, with addresses, accounts and secrets removed on their computer). Kept {days} days, at most {mb} MB each; uploads, downloads and deletions are audited.",
    empty: "No one has uploaded diagnostics yet.",
    who: "{user}, {time}",
    files: "{count} files, {size}",
    version: "client {version}",
    expires: "deleted {time}",
    download: "Download",
    delete: "Delete",
    confirmDelete: "Delete the diagnostics {user} uploaded at {time}?",
    loadFailed: "Could not load them: {error}",
  },
);

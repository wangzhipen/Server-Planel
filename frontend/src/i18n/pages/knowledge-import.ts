import { definePageMessages } from "@/i18n";

definePageMessages(
  "knowledgeImport",
  {
    button: "导入文档",
    title: "导入团队 SOP / 架构文档",
    hint: "支持 Markdown (.md) 或纯文本 (.txt)，按 ## 标题自动拆分为已确认知识条目（单次最多 30 条，含密钥片段自动跳过）。",
    docTitlePlaceholder: "文档名称（如：生产 Nginx 排障手册，留空自动提取标题）",
    contentPlaceholder: "粘贴 Markdown 内容，或点击上方「选择本地文件」导入...",
    pickFile: "选择 .md / .txt 文件",
    submit: "开始导入",
    importing: "导入中...",
    success: "已导入 {imported} 条知识",
    successSkipped: "已导入 {imported} 条知识（跳过 {skipped} 条敏感或无效片段）",
    failed: "导入失败",
    fileTooLarge: "文件超过 512 KB 上限",
  },
  {
    button: "Import SOP",
    title: "Import Team SOP / Architecture Doc",
    hint: "Supports Markdown (.md) or plain text (.txt). Splits by ## headings into confirmed knowledge entries (up to 30 chunks; sensitive snippets are skipped automatically).",
    docTitlePlaceholder: "Document title (e.g. Prod Nginx Runbook; optional)",
    contentPlaceholder: "Paste Markdown content here, or choose a local file above...",
    pickFile: "Choose .md / .txt file",
    submit: "Import",
    importing: "Importing...",
    success: "Imported {imported} knowledge entries",
    successSkipped: "Imported {imported} entries ({skipped} sensitive or invalid skipped)",
    failed: "Import failed",
    fileTooLarge: "File exceeds the 512 KB limit",
  },
);

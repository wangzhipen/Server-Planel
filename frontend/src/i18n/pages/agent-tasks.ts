// Agent tasks (plan A7): what starts a task, what it may do, its budget and
// its webhook.
import { definePageMessages } from "@/i18n";

const zh = {
  trigger: "触发方式",
  triggers: {
    schedule: "按计划",
    manual: "只手动运行",
    task_failed: "任务失败时",
    deploy_done: "部署完成时",
    backup_failed: "备份失败时",
    cert_expiring: "证书即将到期时",
    host_added: "新主机接入时",
    alert: "出现告警时",
    webhook: "Webhook",
  },
  autonomy: "允许做什么",
  autonomies: {
    readonly: "只读",
    confirm: "修改需我确认",
    auto: "自动执行 L2 修改",
  },
  autonomyHint: "「修改需我确认」：修改进入「待我确认」；「自动执行」：L2 修改直接执行并记入审计，L3 仍需你确认。Webhook 任务最多「修改需我确认」。",
  maxTokens: "单次最多 Token",
  maxTokensHint: "0 = 只受月度预算限制",
  knowledge: "成功结果存入知识库",
  webhookCreate: "生成 Webhook 密钥",
  webhookRotate: "重新生成密钥",
  webhookRotateConfirm: "重新生成后旧密钥立即失效，继续？",
  webhookSaveFirst: "先保存任务，再生成密钥",
  webhookOnce: "密钥只显示这一次，请现在保存：",
  webhookHow: "POST {url}，请求头 X-Panel-Timestamp: <Unix 秒>，X-Panel-Signature: sha256=<用密钥对「时间戳.请求体」做 HMAC-SHA256 的十六进制>。时间相差超过 5 分钟或重复的签名会被拒绝；请求体只作为数据交给 AI。",
  webhookReady: "已有密钥",
  copied: "已复制",
  copy: "复制",
  close: "关闭",
};

const en = {
  trigger: "Starts",
  triggers: {
    schedule: "On schedule",
    manual: "Only when run by hand",
    task_failed: "When a task fails",
    deploy_done: "When a deployment finishes",
    backup_failed: "When a backup fails",
    cert_expiring: "When a certificate is expiring",
    host_added: "When a host is added",
    alert: "When an alert fires",
    webhook: "Webhook",
  },
  autonomy: "May",
  autonomies: {
    readonly: "Read only",
    confirm: "Propose changes for me to confirm",
    auto: "Run L2 changes itself",
  },
  autonomyHint: "\"Propose\": changes wait in \"Waiting for me\". \"Run\": L2 changes run and are audited; L3 changes still wait for you. Webhook tasks can at most propose.",
  maxTokens: "Tokens per run, at most",
  maxTokensHint: "0 = monthly budget only",
  knowledge: "Save successful results to the knowledge base",
  webhookCreate: "Create webhook secret",
  webhookRotate: "New secret",
  webhookRotateConfirm: "The old secret stops working at once. Continue?",
  webhookSaveFirst: "Save the task first, then create the secret",
  webhookOnce: "The secret is shown only this once; save it now:",
  webhookHow: "POST {url} with headers X-Panel-Timestamp: <Unix seconds> and X-Panel-Signature: sha256=<hex HMAC-SHA256 of \"timestamp.body\" with the secret>. Requests more than 5 minutes off or with a repeated signature are refused; the body reaches the AI only as data.",
  webhookReady: "Secret set",
  copied: "Copied",
  copy: "Copy",
  close: "Close",
};

definePageMessages("agentTasks", zh, en);

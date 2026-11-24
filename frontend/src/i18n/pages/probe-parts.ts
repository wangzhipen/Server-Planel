// Copy for pages/probe-parts.tsx.
import { definePageMessages } from "@/i18n";

const zh = {
  domainRdap: "域名到期",
  heartbeat: "心跳监控",
  handshake: "握手 {v}",
  reply: "回复：{v}",
  rtt: "延迟 {v}",
  lastBeatSAgo: "距上次上报 {n}s",
  hostEGDns: "主机，例如 dns.example.com",
  jobLabelEG: "任务标识（如 nightly-backup）",
  queriesRdapForDomain: "通过 RDAP 查询域名注册到期时间，到期前自动告警。",
  issuesAUniquePush: "保存后生成专属 Push URL，由定时任务/备份脚本定期请求；超过「频率 + 宽限期」未收到上报即告警。",
  graceSec60: "宽限期(秒,默认60)",
  optionalProbePayloadTo: "可选：连接后发送的探针消息",
  optionalExpectedReplyKeyword: "可选：期望响应包含的关键字",
  skipSelfSignedTls: "跳过自签名 TLS 证书校验",
  advancedHeadersBodyOrigin: "高级选项：请求头、Body、回源 IP、TLS、跳转",
  pinOriginIpOptional: "指定源站 IP（可选，绕过 CDN 直连并保留原域名 Host 与 SNI）",
  requestBodySentAs: "请求体内容（默认按 JSON 发送，可在请求头里改 Content-Type）",
  skipSelfSignedTls2: "跳过自签名 TLS 证书校验（用于内网 HTTPS 测试）",
  snapshot: "故障快照",
};

const en = {
  domainRdap: "Domain RDAP",
  heartbeat: "Heartbeat",
  handshake: "handshake {v}",
  reply: "reply: {v}",
  rtt: "rtt {v}",
  lastBeatSAgo: "last beat {n}s ago",
  hostEGDns: "Host, e.g. dns.example.com",
  jobLabelEG: "Job label (e.g. nightly-backup)",
  queriesRdapForDomain: "Queries RDAP for domain registration expiry and alerts before renewal.",
  issuesAUniquePush: "Issues a unique Push URL for cron/backup jobs to ping; alerts if missed past interval + grace.",
  graceSec60: "Grace (sec, 60)",
  optionalProbePayloadTo: "Optional probe payload to send",
  optionalExpectedReplyKeyword: "Optional expected reply keyword",
  skipSelfSignedTls: "Skip self-signed TLS certificate verification",
  advancedHeadersBodyOrigin: "Advanced: headers, body, origin IP, TLS, redirects",
  pinOriginIpOptional: "Pin origin IP (optional; bypasses CDN while keeping Host & SNI)",
  requestBodySentAs: "Request body (sent as JSON unless Content-Type header specifies otherwise)",
  skipSelfSignedTls2: "Skip self-signed TLS certificate verification",
  snapshot: "Snapshot",
};

definePageMessages("probe-parts", zh, en);

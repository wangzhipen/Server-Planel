// Copy for pages/panel-selfcheck.tsx, moved out of inline tx() calls (scripts/i18n-move.mjs).
import { definePageMessages } from "@/i18n";

definePageMessages(
  "panelSelfcheck",
  {
    diagnosticsBundleDownloaded: "诊断包已下载",
    publicIpsAndE: "公网 IP 和邮箱名已隐藏",
    addressesAreIncluded: "包含完整地址",
    couldNotDownloadThe: "诊断包下载失败",
    panelSelfCheckAnd: "面板自检与诊断包",
    checksThePanelItself: "检查面板自身：数据库、Prometheus、磁盘、内存、Agent 连接和证书，只读不改。诊断包含自检结果、面板最近日志、主机与 Agent 状态、版本和最近失败的任务，密码、Token、密钥会被替换成 ***，可以放心发给帮你排查的人。",
    checkAgain: "重新自检",
    runSelfCheck: "立即自检",
    downloadDiagnostics: "下载诊断包",
    hidePublicIpsAnd: "隐藏公网 IP 和邮箱名",
    allChecksPassed: "全部正常",
    someChecksNeedAttention: "有需要注意的项",
    someChecksFailed: "有异常项",
    okWarningsFailed: "{ok} 正常 / {warn} 注意 / {fail} 异常",
  },
  {
    diagnosticsBundleDownloaded: "Diagnostics bundle downloaded",
    publicIpsAndE: "Public IPs and e-mail names are hidden",
    addressesAreIncluded: "Addresses are included",
    couldNotDownloadThe: "Could not download the bundle",
    panelSelfCheckAnd: "Panel self-check and diagnostics",
    checksThePanelItself: "Checks the panel itself, read-only: database, Prometheus, disks, memory, Agent connections and certificate. The diagnostics bundle holds the self-check, the panel's recent log, hosts and Agents, releases and recent failed tasks, with passwords, tokens and keys replaced by ***, so it is safe to send to whoever helps you.",
    checkAgain: "Check again",
    runSelfCheck: "Run self-check",
    downloadDiagnostics: "Download diagnostics",
    hidePublicIpsAnd: "Hide public IPs and e-mail names",
    allChecksPassed: "All checks passed",
    someChecksNeedAttention: "Some checks need attention",
    someChecksFailed: "Some checks failed",
    okWarningsFailed: "{ok} OK / {warn} warnings / {fail} failed",
  },
);

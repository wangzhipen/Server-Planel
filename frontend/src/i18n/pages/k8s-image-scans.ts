// Copy for pages/k8s/k8s-image-scans.tsx.
import { definePageMessages } from "@/i18n";

const zh = {
  startedImageScanFor: "已启动镜像扫描：{img}",
  updatedVulnerabilityWarningSettings: "已更新漏洞告警设置",
  imageVulnerabilityScanningTrivy: "镜像漏洞扫描（Trivy）",
  scanned: "已扫描 {s}/{t}",
  refresh: "刷新",
  warnDuringDeployPlan: "部署预演时对含 Critical 漏洞的镜像发出告警（不阻断紧急发布）",
  scanAnyImageRef: "输入任意镜像地址立即扫描，如 nginx:1.27-alpine",
  scanImage: "立即扫描",
  loadingClusterImageScan: "正在加载集群镜像扫描记录…",
  noRunningContainerImages: "集群中暂无正在运行的容器镜像。",
  image: "镜像",
  status: "状态",
  cves: "漏洞分布",
  workloads: "关联工作负载",
  action: "操作",
  done: "已完成",
  scanning: "扫描中",
  failed: "失败",
  unscanned: "未扫描",
  scan: "扫描",
  criticalCount: "严重 {n}",
  highCount: "高危 {n}",
};

const en = {
  startedImageScanFor: "Started image scan for {img}",
  updatedVulnerabilityWarningSettings: "Updated vulnerability warning settings",
  imageVulnerabilityScanningTrivy: "Image vulnerability scanning (Trivy)",
  scanned: "Scanned {s}/{t}",
  refresh: "Refresh",
  warnDuringDeployPlan: "Warn during deploy Plan when an image has Critical CVEs (non-blocking)",
  scanAnyImageRef: "Scan any image ref, e.g. nginx:1.27-alpine",
  scanImage: "Scan image",
  loadingClusterImageScan: "Loading cluster image scan records…",
  noRunningContainerImages: "No running container images detected in this cluster.",
  image: "Image",
  status: "Status",
  cves: "CVEs",
  workloads: "Workloads",
  action: "Action",
  done: "Done",
  scanning: "Scanning",
  failed: "Failed",
  unscanned: "Unscanned",
  scan: "Scan",
  criticalCount: "Critical {n}",
  highCount: "High {n}",
};

definePageMessages("k8s-image-scans", zh, en);

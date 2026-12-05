// Copy for push messages on this device (plan P-12).
import { definePageMessages } from "@/i18n";

const zh = {
  title: "本机推送",
  intro: "在这台手机或电脑上直接收到告警、任务失败和等你确认的 AI / MCP 修改，点开消息就到面板里对应的页面去确认或拒绝。在手机上建议先把面板「添加到主屏幕」。",
  enable: "在这台设备上开启推送",
  disable: "关闭这台设备的推送",
  test: "发送测试",
  on: "这台设备已开启推送",
  off: "这台设备还没有开启推送",
  insecure: "现在还用不了：浏览器只在受信任的 HTTPS 地址上提供推送，这个面板用的是自签名证书。给面板配一个域名，在「设置 → 系统 → 面板访问与 HTTPS」里一键申请 Let's Encrypt 证书或上传证书后，这里就能开启。",
  fixCertificate: "去配置受信任证书",
  unsupported: "这个浏览器不支持网页推送。iPhone 需要 iOS 16.4 以上，并先把面板添加到主屏幕再从主屏幕打开。",
  denied: "这台设备已拒绝通知权限，请在浏览器或系统设置里允许本站通知后再试。",
  enabled: "已开启推送",
  enabledDetail: "这台设备已加入通知渠道，可在下方渠道列表里改名、选择推送哪些事件。",
  disabled: "已关闭这台设备的推送",
  failed: "开启推送失败",
  testSent: "测试消息已发出，请看这台设备的通知。",
  deviceName: "{browser}（{date} 添加）",
  channelType: "本机浏览器推送",
  channelHint: "这是某台设备上开启的推送，地址和密钥由浏览器生成；要换设备请在那台设备上重新开启。",
};

const en = {
  title: "Push on this device",
  intro: "Get alerts, failed tasks and AI or MCP changes waiting for you straight on this phone or computer; tap a message to open the page where you approve or reject it. On a phone, add the panel to the home screen first.",
  enable: "Turn on push for this device",
  disable: "Turn off push for this device",
  test: "Send a test",
  on: "Push is on for this device",
  off: "Push is not on for this device yet",
  insecure: "Not available yet: browsers only offer push on a trusted HTTPS address, and this panel uses a self-signed certificate. Point a domain at the panel and get a Let's Encrypt certificate (or upload one) under Settings → System → Panel access and HTTPS, then turn it on here.",
  fixCertificate: "Set up a trusted certificate",
  unsupported: "This browser does not support web push. iPhones need iOS 16.4 or later, with the panel added to the home screen and opened from there.",
  denied: "Notifications are blocked for this site on this device; allow them in the browser or system settings and try again.",
  enabled: "Push turned on",
  enabledDetail: "This device is now a notification channel; rename it or choose its events in the channel list below.",
  disabled: "Push turned off for this device",
  failed: "Could not turn on push",
  testSent: "Test message sent; check this device's notifications.",
  deviceName: "{browser} (added {date})",
  channelType: "Browser push on a device",
  channelHint: "Push turned on from a device; the browser made its address and keys. To move it to another device, turn push on there.",
};

definePageMessages("webPush", zh, en);

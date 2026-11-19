// Why the client could not use an address someone typed, worded for what
// they can do about it.
import { definePageMessages, type Translator } from "@/i18n";

definePageMessages(
  "desktopConnect",
  {
    dns: "找不到 {url}：这个域名查不到，请检查拼写，或改用 IP 地址。",
    refused: "{url} 拒绝了连接：这个端口上没有程序在监听。请确认端口号，以及面板正在运行。",
    timeout: "{url} 一直没有回应：可能地址不对，或者服务器的防火墙、安全组没有放行这个端口。",
    httpsOnly: "{url} 只接受 HTTPS。请改用 https:// 开头的地址，或者直接输入 IP:端口。",
  },
  {
    dns: "Cannot find {url}: the name does not resolve. Check the spelling, or use the IP address.",
    refused: "{url} refused the connection: nothing is listening on that port. Check the port, and that the panel is running.",
    timeout: "{url} never answered: the address may be wrong, or the server's firewall or security group does not allow the port.",
    httpsOnly: "{url} only speaks HTTPS. Use an address starting with https://, or just IP:port.",
  },
);

/** The specific reason, or "" to fall back to the general wording. */
export function connectFailure(result: { code?: string; url?: string; why?: string }, t: Translator) {
  const url = result.url || "";
  if (result.code === "httpsOnly") return t("desktopConnect.httpsOnly", { url });
  if (result.code !== "unreachable") return "";
  if (result.why === "dns") return t("desktopConnect.dns", { url });
  if (result.why === "refused") return t("desktopConnect.refused", { url });
  if (result.why === "timeout") return t("desktopConnect.timeout", { url });
  return "";
}

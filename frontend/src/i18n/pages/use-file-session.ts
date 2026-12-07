// Copy for pages/file-manager/use-file-session.ts, moved out of inline tx() calls (scripts/i18n-move.mjs).
import { definePageMessages } from "@/i18n";

definePageMessages(
  "useFileSession",
  {
    hostSwitched: "主机已切换",
    connectionChanged: "连接已变更",
    requestTimedOutAnd: "请求超时，结果尚未核验；请重新连接并查询后再决定是否重试",
    afterReconnectingTheRemote: "重连后远端文件已变化或无法完整读取；草稿已保留，请复制草稿并重新核对，未执行覆盖",
    theFileExceedsThe: "文件超过页面内存下载上限，请刷新大小后使用浏览器原生下载",
    downloadChunksArrivedOut: "下载块顺序不一致，未确认结果",
    receiving: "正在接收",
  },
  {
    hostSwitched: "Host switched",
    connectionChanged: "Connection changed",
    requestTimedOutAnd: "Request timed out and the result is unverified; reconnect and check before retrying",
    afterReconnectingTheRemote: "After reconnecting, the remote file changed or could not be fully read. Your draft is kept; copy it and re-check. Nothing was overwritten",
    theFileExceedsThe: "The file exceeds the in-page download limit; refresh its size and use the browser download",
    downloadChunksArrivedOut: "Download chunks arrived out of order; result not confirmed",
    receiving: "Receiving",
  },
);

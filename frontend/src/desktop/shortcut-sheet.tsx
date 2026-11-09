import { Dialog, DialogContent, DialogDescription, DialogHeader, DialogTitle } from "@/components/ui/dialog";
import { useI18n } from "@/i18n";
import { useNativeState } from "@/desktop/native";
import { ShortcutGroups } from "@/components/keyboard-shortcuts";

/** Every key the client answers to. F1 or Ctrl+/ opens it. */
export function ShortcutSheet({ open, onOpenChange }: { open: boolean; onOpenChange: (open: boolean) => void }) {
  const { tx } = useI18n();
  const { settings } = useNativeState();
  const groups: Array<{ title: string; keys: Array<[string, string]> }> = [
    {
      title: tx("在任何程序里", "From any program"),
      keys: settings.hotkey
        ? [[settings.hotkeyShow, tx("显示或隐藏客户端", "Show or hide the client")], [settings.hotkeyPalette, tx("快速连接与搜索", "Quick connect and search")], [settings.hotkeyDrop, tx("下拉终端", "Drop-down terminal")]]
        : [],
    },
    {
      title: tx("标签", "Tabs"),
      keys: [
        ["Ctrl+T", tx("新建标签", "New tab")],
        ["Ctrl+W", tx("关闭标签", "Close tab")],
        ["Ctrl+Shift+T", tx("恢复刚关闭的标签", "Reopen closed tab")],
        ["Ctrl+Tab", tx("下一个标签（加 Shift 为上一个）", "Next tab (with Shift, previous)")],
        ["Ctrl+1…9", tx("跳到第几个标签", "Go to a tab by position")],
        ["Ctrl+Shift+D", tx("移到独立窗口", "Move to its own window")],
      ],
    },
    {
      title: tx("窗口", "Window"),
      keys: [
        ["Ctrl+K", tx("搜索主机和页面", "Search hosts and pages")],
        ["F12", tx("下拉终端", "Drop-down terminal")],
        [tx("回车 / Shift+回车 / Alt+回车", "Enter / Shift+Enter / Alt+Enter"), tx("在搜索里选中主机：终端 / 文件 / 远程桌面", "On a host in search: terminal / files / remote desktop")],
        ["Ctrl+Shift+N", tx("新建窗口", "New window")],
        ["Ctrl+B", tx("收起或展开侧栏", "Collapse or expand the sidebar")],
        ["F11", tx("全屏", "Full screen")],
        ["F5 / Ctrl+R", tx("重新载入", "Reload")],
        ["Ctrl+= / Ctrl+- / Ctrl+0", tx("放大、缩小、还原", "Zoom in, out, reset")],
        ["Ctrl+,", tx("客户端设置", "Client settings")],
      ],
    },
  ];
  return (
    <Dialog open={open} onOpenChange={onOpenChange}>
      <DialogContent className="max-w-xl">
        <DialogHeader>
          <DialogTitle>{tx("键盘快捷键", "Keyboard shortcuts")}</DialogTitle>
          <DialogDescription>{tx("光标在终端里时，Ctrl+T、Ctrl+W、Ctrl+B、Ctrl+R 交给终端；关闭标签用 Ctrl+Shift+W。", "While the cursor is in a terminal, Ctrl+T, Ctrl+W, Ctrl+B and Ctrl+R belong to it; close the tab with Ctrl+Shift+W.")}</DialogDescription>
        </DialogHeader>
        <div className="mt-2 min-h-0 flex-1 space-y-4 overflow-y-auto pr-1">
          {groups.filter((group) => group.keys.length > 0).map((group) => (
            <section key={group.title}>
              <h3 className="dt-section-title">{group.title}</h3>
              <dl className="divide-y rounded-lg border">
                {group.keys.map(([keys, action]) => (
                  <div key={keys} className="flex items-center justify-between gap-4 px-3 py-1.5 text-[13px]">
                    <dt>{action}</dt>
                    <dd><kbd className="rounded border bg-muted px-1.5 py-0.5 font-mono text-[11px]">{keys}</kbd></dd>
                  </div>
                ))}
              </dl>
            </section>
          ))}
          <ShortcutGroups />
        </div>
      </DialogContent>
    </Dialog>
  );
}

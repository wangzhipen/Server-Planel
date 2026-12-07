import { Dialog, DialogContent, DialogDescription, DialogHeader, DialogTitle } from "@/components/ui/dialog";
import { useI18n } from "@/i18n";
import { useNativeState } from "@/desktop/native";
import { ShortcutGroups } from "@/components/keyboard-shortcuts";
import "@/i18n/pages/shortcut-sheet";

/** Every key the client answers to. F1 or Ctrl+/ opens it. */
export function ShortcutSheet({ open, onOpenChange }: { open: boolean; onOpenChange: (open: boolean) => void }) {
  const { t } = useI18n();
  const { settings } = useNativeState();
  const groups: Array<{ title: string; keys: Array<[string, string]> }> = [
    {
      title: t("shortcutSheet.fromAnyProgram"),
      keys: settings.hotkey
        ? [[settings.hotkeyShow, t("shortcutSheet.showOrHideThe")], [settings.hotkeyPalette, t("shortcutSheet.quickConnectAndSearch")], [settings.hotkeyDrop, t("shortcutSheet.dropDownTerminal")]]
        : [],
    },
    {
      title: t("shortcutSheet.tabs"),
      keys: [
        ["Ctrl+T", t("shortcutSheet.newTab")],
        ["Ctrl+W", t("shortcutSheet.closeTab")],
        ["Ctrl+Shift+T", t("shortcutSheet.reopenClosedTab")],
        ["Ctrl+Tab", t("shortcutSheet.nextTabWithShift")],
        ["Ctrl+1…9", t("shortcutSheet.goToATab")],
        ["Ctrl+Shift+D", t("shortcutSheet.moveToItsOwn")],
      ],
    },
    {
      title: t("shortcutSheet.window"),
      keys: [
        ["Ctrl+K", t("shortcutSheet.searchHostsAndPages")],
        ["F12", t("shortcutSheet.dropDownTerminal")],
        [t("shortcutSheet.enterShiftEnterAlt"), t("shortcutSheet.onAHostIn")],
        ["Ctrl+Shift+N", t("shortcutSheet.newWindow")],
        ["Ctrl+B", t("shortcutSheet.collapseOrExpandThe")],
        ["F11", t("shortcutSheet.fullScreen")],
        ["F5 / Ctrl+R", t("shortcutSheet.reload")],
        ["Ctrl+= / Ctrl+- / Ctrl+0", t("shortcutSheet.zoomInOutReset")],
        ["Ctrl+,", t("shortcutSheet.clientSettings")],
      ],
    },
  ];
  return (
    <Dialog open={open} onOpenChange={onOpenChange}>
      <DialogContent className="max-w-xl">
        <DialogHeader>
          <DialogTitle>{t("shortcutSheet.keyboardShortcuts")}</DialogTitle>
          <DialogDescription>{t("shortcutSheet.whileTheCursorIs")}</DialogDescription>
        </DialogHeader>
        <div className="mt-2 min-h-0 flex-1 space-y-4 overflow-y-auto pr-1">
          {groups.filter((group) => group.keys.length > 0).map((group) => (
            <section key={group.title}>
              <h3 className="dt-section-title">{group.title}</h3>
              <dl className="divide-y rounded-lg border">
                {group.keys.map(([keys, action]) => (
                  <div key={keys} className="flex items-center justify-between gap-4 px-3 py-1.5 text-body-sm">
                    <dt>{action}</dt>
                    <dd><kbd className="rounded border bg-muted px-1.5 py-0.5 font-mono text-micro">{keys}</kbd></dd>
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

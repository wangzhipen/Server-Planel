export type DesktopProtocol = "rdp" | "vnc";
export type DesktopProtocolSelection = DesktopProtocol | "auto";

export function canConnectDesktop(input: {
  selection: DesktopProtocolSelection;
  recommendedProtocol: DesktopProtocol;
  desktopReady: boolean;
  targetMode: "local" | "lan";
  availableRenderers: ReadonlySet<DesktopProtocol>;
  hostProtocolReady: Readonly<Record<DesktopProtocol, boolean>>;
}): boolean {
  if (!input.desktopReady) return false;
  const protocol = input.selection === "auto" ? input.recommendedProtocol : input.selection;
  if (!input.availableRenderers.has(protocol)) return false;
  return input.targetMode === "lan" || input.hostProtocolReady[protocol];
}

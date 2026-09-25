import { describe, expect, it } from "vitest";
import { canConnectDesktop } from "./remote-desktop-readiness";

const hostProtocolReady = { rdp: true, vnc: true };

describe("remote desktop browser readiness", () => {
  it("does not create an AUTO session when the selected host only recommends unrenderable RDP", () => {
    expect(canConnectDesktop({
      selection: "auto",
      recommendedProtocol: "rdp",
      desktopReady: true,
      targetMode: "local",
      availableRenderers: new Set(["vnc"]),
      hostProtocolReady,
    })).toBe(false);
  });

  it("allows VNC when its browser renderer and host endpoint are ready", () => {
    expect(canConnectDesktop({
      selection: "auto",
      recommendedProtocol: "vnc",
      desktopReady: true,
      targetMode: "local",
      availableRenderers: new Set(["vnc"]),
      hostProtocolReady,
    })).toBe(true);
  });

  it("requires a browser renderer for LAN targets as well", () => {
    expect(canConnectDesktop({
      selection: "rdp",
      recommendedProtocol: "rdp",
      desktopReady: true,
      targetMode: "lan",
      availableRenderers: new Set(["vnc"]),
      hostProtocolReady,
    })).toBe(false);
  });
});

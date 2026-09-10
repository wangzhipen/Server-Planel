declare module "@novnc/novnc" {
  interface RFBCredentials { username?: string; password?: string; target?: string }
  interface RFBOptions { credentials?: RFBCredentials; shared?: boolean; repeaterID?: string; wsProtocols?: string[] }
  export default class RFB extends EventTarget {
    constructor(target: HTMLElement, url: string, options?: RFBOptions);
    scaleViewport: boolean;
    resizeSession: boolean;
    viewOnly: boolean;
    showDotCursor: boolean;
    background: string;
    qualityLevel: number;
    compressionLevel: number;
    desktopName: string;
    disconnect(): void;
    sendCtrlAltDel(): void;
    sendCredentials(credentials: RFBCredentials): void;
  }
}

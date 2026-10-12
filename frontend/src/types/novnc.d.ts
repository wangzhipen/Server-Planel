declare module "@novnc/novnc" {
  export interface RFBCredentials { username?: string; password?: string; target?: string }
  export interface RFBFailureDetail { status?: number; reason?: string }
  export interface RFBFailureEvent extends CustomEvent<RFBFailureDetail> {}
  export interface RFBOptions { credentials?: RFBCredentials; shared?: boolean; repeaterID?: string; wsProtocols?: string[] }
  export default class RFB extends EventTarget {
    constructor(target: HTMLElement, url: string, options?: RFBOptions);
    scaleViewport: boolean;
    resizeSession: boolean;
    clipViewport: boolean;
    viewOnly: boolean;
    showDotCursor: boolean;
    background: string;
    qualityLevel: number;
    compressionLevel: number;
    desktopName: string;
    focusOnClick: boolean;
    clipboardPasteFrom(text: string): void;
    sendKey(keysym: number, code: string | null, down?: boolean): void;
    focus(): void;
    disconnect(): void;
    sendCtrlAltDel(): void;
    sendCredentials(credentials: RFBCredentials): void;
  }
}

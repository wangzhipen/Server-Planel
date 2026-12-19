declare module "guacamole-common-js" {
  // Only the parts of the Guacamole client API the RDP viewer uses.
  interface GuacStatus { code: number; message?: string }
  interface GuacStream { onend?: () => void }
  interface GuacDisplay {
    getElement(): HTMLElement;
    getWidth(): number;
    getHeight(): number;
    scale(value: number): void;
    flatten(): HTMLCanvasElement;
    flush(callback: () => void): void;
    onresize: ((width: number, height: number) => void) | null;
    showCursor(shown: boolean): void;
  }
  interface GuacClient {
    connect(data?: string): void;
    disconnect(): void;
    getDisplay(): GuacDisplay;
    sendMouseState(state: unknown, applyDisplayScale?: boolean): void;
    sendKeyEvent(pressed: 0 | 1, keysym: number): void;
    sendSize(width: number, height: number): void;
    createClipboardStream(mimetype: string): GuacStream;
    onstatechange: ((state: number) => void) | null;
    onerror: ((status: GuacStatus) => void) | null;
    onclipboard: ((stream: GuacStream, mimetype: string) => void) | null;
    onsync: ((timestamp: number, frames: number) => void) | null;
  }
  interface GuacMouseEvent { state: unknown }
  interface GuacMouse { onEach(events: string[], handler: (event: GuacMouseEvent) => void): void }
  interface GuacKeyboard { onkeydown: ((keysym: number) => boolean | void) | null; onkeyup: ((keysym: number) => void) | null; reset(): void }
  interface GuacStringReader { ontext: ((text: string) => void) | null; onend: (() => void) | null }
  interface GuacStringWriter { sendText(text: string): void; sendEnd(): void }
  interface GuacTunnel { receiveTimeout: number; unstableThreshold: number; onstatechange: ((state: number) => void) | null; onerror: ((status: GuacStatus) => void) | null; oninstruction: ((opcode: string, parameters: string[]) => void) | null }
  interface GuacSessionRecording {
    getDisplay(): GuacDisplay;
    play(): void;
    pause(): void;
    seek(position: number, callback?: () => void): void;
    isPlaying(): boolean;
    getPosition(): number;
    getDuration(): number;
    abort(): void;
    disconnect(): void;
    onload: (() => void) | null;
    onerror: ((message: string) => void) | null;
    onprogress: ((duration: number, parsedSize: number) => void) | null;
    onplay: (() => void) | null;
    onpause: (() => void) | null;
    onseek: ((position: number, current: number, total: number) => void) | null;
  }
  const Guacamole: {
    Client: new (tunnel: GuacTunnel) => GuacClient;
    SessionRecording: new (source: Blob) => GuacSessionRecording;
    WebSocketTunnel: new (url: string) => GuacTunnel;
    Mouse: (new (element: HTMLElement) => GuacMouse) & { Touchscreen: new (element: HTMLElement) => GuacMouse };
    Keyboard: new (element: HTMLElement | Document) => GuacKeyboard;
    StringReader: new (stream: GuacStream) => GuacStringReader;
    StringWriter: new (stream: GuacStream) => GuacStringWriter;
  };
  export default Guacamole;
}

import Guacamole from 'guacamole-common-js';

import { isDesktopShell, sessionToken, wsOrigin } from '../core/api';
import {
  readClipboard,
  readHostClipboard,
  rememberClipboard,
  sharedClipboardText,
  trimClipboardText,
  writeClipboard,
} from '../core/clipboard';
import {
  addGuacKeySink,
  releaseGuacKey,
  removeGuacKeySink,
  type GuacKeySink,
} from '../core/guacKeyboard';
import { watchDisplayStall } from '../core/guacStall';
import { isEditableTarget, isLinuxDesktop, isMacDesktop } from './platform';
import type { SessionHost, SessionState } from './session-host';

const CLIPBOARD_MAX = 1024 * 1024;

const CTRL_L = 0xffe3;
const CTRL_R = 0xffe4;
const KEY_C = 0x63;
const KEY_C_SHIFT = 0x43;
const KEY_V = 0x76;
const KEY_V_SHIFT = 0x56;

const isCtrl = (k: number) => k === CTRL_L || k === CTRL_R;
/** Meta and Super, left and right. */
const isMeta = (k: number) => k === 0xffe7 || k === 0xffe8 || k === 0xffeb || k === 0xffec;
const isC = (k: number) => k === KEY_C || k === KEY_C_SHIFT;
const isV = (k: number) => k === KEY_V || k === KEY_V_SHIFT;

type Client = InstanceType<typeof Guacamole.Client>;
type GuacError = { message?: string; code?: number };

function errorText(e: GuacError | undefined): string {
  const msg = e?.message?.trim();
  if (msg) return msg;
  switch (e?.code) {
    case 0x0203:
      return 'guacd or remote desktop error';
    case 0x0207:
      return 'Could not open the display websocket';
    case 0x0208:
      return 'Display server unavailable';
    case 0x0200:
      return 'Display connection failed';
    default:
      return 'Display error';
  }
}

export interface DisplayCallbacks {
  /** A file the remote desktop sent by saving it into the drive's Download folder. */
  fileReceived(name: string, data: Blob): void;
}

/** One VNC or RDP display: the Guacamole client and its input and clipboard rules. */
export class GuacSession {
  private client: Client | null = null;
  private stopStallWatch: (() => void) | null = null;
  private resizeObserver: ResizeObserver | null = null;
  private resizeTimer: number | null = null;
  private remoteWidth = 0;
  private remoteHeight = 0;
  private alive = true;

  private keySink: GuacKeySink | null = null;
  private inputActive = false;
  private ctrlDown = false;
  private metaDown = false;
  private pastePending = false;
  private swallowPasteKeyup = false;
  private pasteKeysym = KEY_V;
  private linuxPasteKeyup: ((ev: KeyboardEvent) => void) | null = null;
  private pasteTimer: number | null = null;
  private lastPushedClipboard = '';
  private boundDoc: Document | null = null;

  constructor(
    /** The focusable element holding the display. */
    private readonly el: HTMLElement,
    /** Hidden field that receives pasted text. */
    private readonly clipboardEl: HTMLTextAreaElement,
    private readonly host: SessionHost,
    private readonly state: SessionState,
    private readonly callbacks: DisplayCallbacks,
  ) {}

  start(): void {
    this.connect();
    this.observeSize();
  }

  destroy(): void {
    this.alive = false;
    if (this.resizeTimer != null) clearTimeout(this.resizeTimer);
    this.disposeInput();
    this.resizeObserver?.disconnect();
    this.stopStallWatch?.();
    this.stopStallWatch = null;
    try {
      this.client?.disconnect();
    } catch {
      /* already closed */
    }
    this.client = null;
    this.el.replaceChildren();
  }

  relayout(): void {
    this.observeSize();
    this.bindDocument();
    this.fitDisplay();
    this.scheduleRemoteResize();
    this.focus();
  }

  focus(): void {
    this.el.focus({ preventScroll: true });
  }

  reconnect(): void {
    this.state.status.set('Connecting…');
    this.connect();
  }

  /** Type text into the remote desktop, for snippets. */
  send(text: string): void {
    if (!this.client) return;
    const press = (keysym: number) => {
      this.client?.sendKeyEvent(1, keysym);
      this.client?.sendKeyEvent(0, keysym);
    };
    for (const ch of text.replaceAll('\r\n', '\n')) {
      if (ch === '\r' || ch === '\n') press(0xff0d);
      else if (ch === '\t') press(0xff09);
      else {
        const code = ch.codePointAt(0)!;
        press(code <= 0xff ? code : 0x01000000 + code);
      }
    }
    this.focus();
  }

  sendCtrlAltDelete(): void {
    const keys = [CTRL_L, 0xffe9, 0xffff];
    for (const k of keys) this.client?.sendKeyEvent(1, k);
    for (const k of [...keys].reverse()) this.client?.sendKeyEvent(0, k);
    this.focus();
  }

  private win(): Window {
    return this.el.ownerDocument.defaultView || window;
  }

  fitDisplay(): void {
    const display = this.client?.getDisplay();
    if (!display || !this.host.visible()) return;
    const width = display.getWidth();
    const height = display.getHeight();
    if (!width || !height) return;
    const scale = Math.min(this.el.clientWidth / width, this.el.clientHeight / height);
    if (scale > 0 && Number.isFinite(scale)) display.scale(scale);
  }

  private elementSize(): { width: number; height: number } | null {
    const width = Math.round(this.el.clientWidth);
    const height = Math.round(this.el.clientHeight);
    return width < 320 || height < 240 ? null : { width, height };
  }

  scheduleRemoteResize(): void {
    if (!this.host.visible() || !this.client) return;
    if (this.resizeTimer != null) clearTimeout(this.resizeTimer);
    this.resizeTimer = window.setTimeout(() => {
      if (!this.host.visible() || !this.client) return;
      const size = this.elementSize();
      if (!size) return;
      if (size.width !== this.remoteWidth || size.height !== this.remoteHeight) {
        this.remoteWidth = size.width;
        this.remoteHeight = size.height;
        this.client.sendSize(size.width, size.height);
      }
      this.fitDisplay();
    }, 200);
  }

  private observeSize(): void {
    this.resizeObserver?.disconnect();
    const Observer = (this.win() as Window & typeof globalThis).ResizeObserver || ResizeObserver;
    this.resizeObserver = new Observer(() => {
      if (!this.host.visible()) return;
      this.fitDisplay();
      this.scheduleRemoteResize();
    });
    this.resizeObserver.observe(this.el);
  }

  private connect(): void {
    this.state.problem.set('');
    this.state.ended.set(false);
    this.state.status.set('Connecting to display…');
    this.stopStallWatch?.();
    this.stopStallWatch = null;
    if (!this.alive) return;
    // Forget the old connection first so that closing it is ignored.
    const previous = this.client;
    this.client = null;
    try {
      previous?.disconnect();
    } catch {
      /* already closed */
    }
    this.el.replaceChildren();

    const tunnel = new Guacamole.WebSocketTunnel(`${wsOrigin()}/ws/guac`);
    const client = new Guacamole.Client(tunnel);
    // A replaced connection still reports as it closes.
    const stale = () => !this.alive || this.client !== client;
    const dropped = () => {
      this.stopStallWatch?.();
      this.stopStallWatch = null;
      this.state.problem.set('Display disconnected');
      this.state.ended.set(true);
    };
    const onError = (e: GuacError) => {
      if (stale()) return;
      this.state.status.set(errorText(e));
      dropped();
    };
    tunnel.onerror = onError;
    client.onerror = onError;
    this.client = client;

    const display = client.getDisplay();
    const displayEl = display.getElement();
    this.el.appendChild(displayEl);
    display.onresize = () => this.fitDisplay();
    this.stopStallWatch = watchDisplayStall(display, (stalled) => {
      if (!stale()) this.state.problem.set(stalled ? 'The picture has stopped updating' : '');
    });
    client.onstatechange = (state: number) => {
      if (stale()) return;
      if (state === 3) {
        this.state.status.set('');
        this.fitDisplay();
        this.armInput();
      } else if (state === 5) {
        if (!this.state.status()) this.state.status.set('Display disconnected');
        dropped();
      }
    };
    client.onfile = (stream, mimetype, filename) => {
      const reader = new Guacamole.BlobReader(stream, mimetype);
      reader.onprogress = () => stream.sendAck('OK', Guacamole.Status.Code.SUCCESS);
      reader.onend = () => this.callbacks.fileReceived(filename, reader.getBlob());
      stream.sendAck('OK', Guacamole.Status.Code.SUCCESS);
    };
    this.attachInput(displayEl, client);

    const size = this.elementSize() ?? { width: 1920, height: 1080 };
    this.remoteWidth = size.width;
    this.remoteHeight = size.height;
    const query = new URLSearchParams({
      host_id: this.host.hostId(),
      width: String(size.width),
      height: String(size.height),
    });
    const token = sessionToken();
    if (token) query.set('token', token);
    try {
      client.connect(query.toString());
    } catch (e) {
      this.state.status.set(e instanceof Error ? e.message : 'Failed to connect');
    }
  }

  // Clipboard

  private armInput(): void {
    this.inputActive = true;
    this.focus();
  }

  private shortcutReady(target: EventTarget | null): boolean {
    if (!this.host.visible()) return false;
    if (target === this.clipboardEl && this.pastePending) return true;
    if (this.inputActive) return true;
    if (target && this.el.contains(target as Node)) return true;
    const active = this.el.ownerDocument.activeElement;
    return !!active && this.el.contains(active);
  }

  private sendClipboard(text: string): void {
    if (!this.client || text.length > CLIPBOARD_MAX || text === this.lastPushedClipboard) return;
    this.lastPushedClipboard = text;
    const writer = new Guacamole.StringWriter(this.client.createClipboardStream('text/plain'));
    writer.sendText(text);
    writer.sendEnd();
  }

  private sendCtrlChord(keysym: number): void {
    this.client?.sendKeyEvent(1, CTRL_L);
    this.client?.sendKeyEvent(1, keysym);
    this.client?.sendKeyEvent(0, keysym);
    this.client?.sendKeyEvent(0, CTRL_L);
  }

  private clearPasteTimer(): void {
    if (this.pasteTimer != null) clearTimeout(this.pasteTimer);
    this.pasteTimer = null;
  }

  private finishPaste(text: string, keysym: number): void {
    if (!this.pastePending) return;
    this.clearPasteTimer();
    this.pastePending = false;
    this.clipboardEl.value = '';
    this.clipboardEl.readOnly = true;
    if (text && text.length <= CLIPBOARD_MAX) this.sendClipboard(text);
    // No host text: do not synthesize Ctrl+V. The guest would paste its own clipboard.
    if (!text && isLinuxDesktop()) {
      this.focus();
      return;
    }
    this.win().setTimeout(() => {
      this.sendCtrlChord(keysym);
      this.focus();
    }, 30);
  }

  private schedulePasteFallback(keysym: number): void {
    this.clearPasteTimer();
    this.pasteTimer = window.setTimeout(
      () => {
        this.pasteTimer = null;
        if (!this.pastePending) return;
        if (isLinuxDesktop()) {
          void readHostClipboard(this.win()).then((text) => this.finishPaste(text, keysym));
          return;
        }
        this.finishPaste(
          isDesktopShell()
            ? sharedClipboardText()
            : this.clipboardEl.value || sharedClipboardText() || '',
          keysym,
        );
      },
      isLinuxDesktop() ? 200 : 80,
    );
  }

  private clearLinuxPasteKeyup(): void {
    if (!this.linuxPasteKeyup) return;
    window.removeEventListener('keyup', this.linuxPasteKeyup, true);
    this.linuxPasteKeyup = null;
  }

  // Focus moves to the hidden field during keydown, so keyup lands there instead
  // of on the display. Release Ctrl from that event or the next key is a chord.
  private watchLinuxPasteKeyup(): void {
    this.clearLinuxPasteKeyup();
    let sawV = false;
    let sawCtrl = false;
    this.linuxPasteKeyup = (ev: KeyboardEvent) => {
      if (ev.key.toLowerCase() === 'v') {
        sawV = true;
        releaseGuacKey(this.el, this.pasteKeysym);
        ev.preventDefault();
        ev.stopPropagation();
      } else if (ev.key === 'Control') {
        sawCtrl = true;
        releaseGuacKey(this.el, ev.location === 2 ? CTRL_R : CTRL_L);
        ev.stopPropagation();
      } else {
        return;
      }
      if (sawV && sawCtrl) this.clearLinuxPasteKeyup();
    };
    window.addEventListener('keyup', this.linuxPasteKeyup, true);
  }

  private startLinuxPaste(keysym: number): void {
    if (this.pastePending) return;
    this.pastePending = true;
    this.swallowPasteKeyup = true;
    this.pasteKeysym = keysym;
    this.inputActive = true;
    // Writable so WebKitGTK requests the Wayland clipboard for this Ctrl+V.
    this.clipboardEl.readOnly = false;
    this.clipboardEl.value = '';
    this.clipboardEl.focus({ preventScroll: true });
    this.watchLinuxPasteKeyup();
    this.schedulePasteFallback(keysym);
  }

  private startPaste(keysym: number): void {
    if (this.pastePending) return;
    this.pastePending = true;
    this.pasteKeysym = keysym;
    if (!isDesktopShell()) {
      this.clipboardEl.value = '';
      this.clipboardEl.focus({ preventScroll: true });
      this.schedulePasteFallback(keysym);
    }
    void readClipboard(this.win()).then((text) => this.finishPaste(text, keysym));
  }

  private readonly onShortcut = (ev: KeyboardEvent): void => {
    if (!this.host.visible() || !isDesktopShell()) return;
    if (!(ev.metaKey || ev.ctrlKey) || ev.shiftKey || ev.altKey) return;
    if (ev.target !== this.clipboardEl && isEditableTarget(ev.target)) return;
    const key = ev.key.toLowerCase();
    if ((key !== 'c' && key !== 'v') || !this.shortcutReady(ev.target)) return;
    // Wayland grants clipboard access only to the paste that follows Ctrl+V.
    // preventDefault here cancels that event, so leave the key alone and take the
    // text from the paste event.
    if (key === 'v' && isLinuxDesktop()) {
      this.startLinuxPaste(KEY_V);
      return;
    }
    ev.preventDefault();
    ev.stopImmediatePropagation();
    if (key === 'v') this.startPaste(KEY_V);
    else this.sendCtrlChord(KEY_C);
  };

  private readonly onPaste = (ev: ClipboardEvent): void => {
    if (!this.shortcutReady(ev.target)) return;
    if (ev.target !== this.clipboardEl && isEditableTarget(ev.target)) return;
    const text = ev.clipboardData?.getData('text/plain') || '';
    ev.preventDefault();
    if (text) rememberClipboard(text);
    if (this.pastePending) {
      if (isLinuxDesktop() && !text) return;
      ev.stopPropagation();
      this.finishPaste(text, this.pasteKeysym);
      return;
    }
    if (isDesktopShell() && !isLinuxDesktop()) {
      // macOS routes Cmd+V through paste: / Edit menu, not keydown on the canvas.
      if (isMacDesktop()) this.startPaste(KEY_V);
      return;
    }
    if (text) this.sendClipboard(trimClipboardText(text));
  };

  private readonly onCopy = (ev: ClipboardEvent): void => {
    if (!isMacDesktop() || !this.shortcutReady(ev.target) || isEditableTarget(ev.target)) return;
    ev.preventDefault();
    this.sendCtrlChord(KEY_C);
  };

  private readonly onOutsideMouseDown = (ev: MouseEvent): void => {
    if (!this.el.contains(ev.target as Node) && ev.target !== this.clipboardEl) {
      this.inputActive = false;
    }
  };

  private readonly onMouseDown = (): void => this.armInput();

  private unbindDocument(): void {
    const doc = this.boundDoc;
    if (!doc) return;
    doc.removeEventListener('paste', this.onPaste, true);
    doc.removeEventListener('copy', this.onCopy, true);
    doc.removeEventListener('mousedown', this.onOutsideMouseDown, true);
    doc.removeEventListener('keydown', this.onShortcut, true);
    this.boundDoc = null;
  }

  private bindDocument(): void {
    this.unbindDocument();
    const doc = this.el.ownerDocument;
    this.boundDoc = doc;
    doc.addEventListener('paste', this.onPaste, true);
    doc.addEventListener('copy', this.onCopy, true);
    doc.addEventListener('mousedown', this.onOutsideMouseDown, true);
    if (isDesktopShell()) doc.addEventListener('keydown', this.onShortcut, true);
  }

  private disposeInput(): void {
    removeGuacKeySink(this.el);
    this.keySink = null;
    this.el.removeEventListener('mousedown', this.onMouseDown);
    this.unbindDocument();
    this.clearPasteTimer();
    this.clearLinuxPasteKeyup();
    this.pastePending = this.swallowPasteKeyup = false;
    this.ctrlDown = this.metaDown = this.inputActive = false;
  }

  private keydown(keysym: number): boolean | undefined {
    const releaseLater = () => this.win().setTimeout(() => releaseGuacKey(this.el, keysym), 0);
    if (isLinuxDesktop() && this.linuxPasteKeyup && isV(keysym)) {
      // Deferred so this still works when called from inside press(), which
      // arms key repeat after onkeydown returns.
      releaseLater();
      return true;
    }
    if (isCtrl(keysym)) {
      this.ctrlDown = true;
      this.client?.sendKeyEvent(1, keysym);
    } else if (isMeta(keysym)) {
      // Hold Command locally only. Forwarding it opens the Windows Start menu.
      this.metaDown = true;
    } else if (this.metaDown) {
      if (isV(keysym)) this.startPaste(keysym);
      else this.sendCtrlChord(keysym);
    } else if (isC(keysym) && this.ctrlDown) {
      this.sendCtrlChord(keysym);
    } else if (isV(keysym) && this.ctrlDown) {
      if (isLinuxDesktop()) {
        this.startLinuxPaste(keysym);
        // Focus has moved, so the real keyup never reaches Guacamole and V
        // would repeat.
        releaseLater();
        return true;
      }
      if (!isDesktopShell()) this.startPaste(keysym);
    } else {
      this.client?.sendKeyEvent(1, keysym);
    }
    return undefined;
  }

  private keyup(keysym: number): void {
    if (isCtrl(keysym)) {
      this.ctrlDown = false;
    } else if (isMeta(keysym)) {
      this.metaDown = false;
      return;
    } else {
      if (isV(keysym) && (this.pastePending || this.swallowPasteKeyup)) {
        this.swallowPasteKeyup = false;
        return;
      }
      if ((isC(keysym) && this.ctrlDown) || this.metaDown) return;
    }
    this.client?.sendKeyEvent(0, keysym);
  }

  private attachInput(displayEl: HTMLElement, client: Client): void {
    this.el.tabIndex = 0;
    this.el.addEventListener('mousedown', this.onMouseDown);
    if (!this.keySink) {
      this.keySink = {
        isActive: () =>
          this.inputActive &&
          this.host.visible() &&
          !isEditableTarget(this.el.ownerDocument.activeElement),
        keydown: (keysym) => this.keydown(keysym),
        keyup: (keysym) => this.keyup(keysym),
      };
      addGuacKeySink(this.el, this.keySink);
    }
    this.bindDocument();

    client.onclipboard = (stream: unknown, mimetype: string) => {
      if (!mimetype?.startsWith('text/')) return;
      const reader = new Guacamole.StringReader(stream);
      let text = '';
      reader.ontext = (chunk: string) => (text += chunk);
      reader.onend = () => {
        if (!text || text.length > CLIPBOARD_MAX) return;
        this.lastPushedClipboard = text;
        void writeClipboard(this.win(), text);
      };
    };

    const mouse = new Guacamole.Mouse(displayEl);
    mouse.onmousedown =
      mouse.onmouseup =
      mouse.onmousemove =
        (mouseState: unknown) => {
          this.armInput();
          this.client?.sendMouseState(mouseState as never, true);
        };

    // On the Mac desktop web view the software cursor bitmap is opaque, which
    // draws a black square. Windows and Linux keep Guacamole's cursor.
    if (isMacDesktop()) {
      client.getDisplay().showCursor(false);
      this.el.classList.add('guac-mac-cursor');
    }
  }
}

import { FitAddon } from '@xterm/addon-fit';
import { SearchAddon } from '@xterm/addon-search';
import { WebLinksAddon } from '@xterm/addon-web-links';
import { Terminal } from '@xterm/xterm';

import { api, isDesktopShell, wsURL } from '../core/api';
import {
  readClipboard,
  rememberClipboard,
  sharedClipboardText,
  trimClipboardText,
  writeClipboard,
} from '../core/clipboard';
import { isEditableTarget, isLinuxDesktop, isMacDesktop, isXtermHelper } from './platform';
import type { SessionHost, SessionState } from './session-host';
import { terminalTheme } from './terminal-themes';

/** One SSH terminal: the xterm instance, its socket and its clipboard rules. */
export class SshSession {
  private ws: WebSocket | null = null;
  private term: Terminal | null = null;
  private fit: FitAddon | null = null;
  private search: SearchAddon | null = null;
  private resizeObserver: ResizeObserver | null = null;
  private pingTimer: number | null = null;
  private fitTimer: number | null = null;
  private fitTimerWin: Window | null = null;
  private writeFrame = 0;
  private writeFrameWin: Window | null = null;
  private pendingWrite = '';
  private sentCols = 0;
  private sentRows = 0;
  private alive = true;
  private primaryText = '';
  private middlePasteAt = 0;
  private boundDoc: Document | null = null;

  constructor(
    private readonly el: HTMLElement,
    private readonly host: SessionHost,
    private readonly state: SessionState,
  ) {}

  start(): void {
    this.createTerminal();
    this.bind();
    this.connect();
  }

  destroy(): void {
    this.alive = false;
    this.setConnId(null);
    this.clearPing();
    this.clearFitTimer();
    this.cancelWrite();
    this.unbind();
    this.closeSocket();
    this.disposeTerminal();
    this.el.replaceChildren();
  }

  /** Re-attach listeners after the element has moved to another window. */
  relayout(): void {
    this.rebuildTerminal();
    this.bind();
    this.fitAndResize();
    this.focus();
  }

  focus(): void {
    this.term?.focus();
  }

  ping(): void {
    if (this.ws?.readyState === WebSocket.OPEN) {
      this.ws.send(JSON.stringify({ type: 'ping' }));
    }
  }

  send(data: string): void {
    if (this.ws?.readyState === WebSocket.OPEN) {
      this.ws.send(new TextEncoder().encode(data));
    }
  }

  selection(): string {
    return this.term?.getSelection() ?? '';
  }

  find(query: string, direction: 'next' | 'prev'): void {
    if (!query) return;
    if (direction === 'next') this.search?.findNext(query);
    else this.search?.findPrevious(query);
  }

  replyHostKey(accept: boolean, replace: boolean): void {
    if (this.ws?.readyState === WebSocket.OPEN) {
      this.ws.send(JSON.stringify({ type: 'hostkey-reply', accept, replace }));
    }
    this.state.hostKey.set(null);
    this.focus();
  }

  reconnect(): void {
    this.term?.clear();
    this.focus();
    this.setConnId(null);
    this.state.status.set('Connecting…');
    this.connect();
  }

  fitAndResize(): void {
    if (!this.fit || !this.term || !this.host.visible()) return;
    try {
      const proposed = this.fit.proposeDimensions();
      if (!proposed || proposed.cols !== this.term.cols || proposed.rows !== this.term.rows) {
        this.fit.fit();
      }
    } catch {
      /* not laid out yet */
    }
    this.sendResize();
  }

  private win(): Window {
    return this.el.ownerDocument.defaultView || window;
  }

  private setConnId(id: string | null): void {
    const prev = this.state.connId();
    this.state.connId.set(id);
    if (prev !== id) this.host.connIdChanged(prev, id);
  }

  private clearPing(): void {
    if (this.pingTimer != null) clearInterval(this.pingTimer);
    this.pingTimer = null;
  }

  private closeSocket(): void {
    const socket = this.ws;
    if (!socket) return;
    this.ws = null;
    socket.onopen = socket.onmessage = socket.onerror = socket.onclose = null;
    try {
      socket.close();
    } catch {
      /* already closed */
    }
  }

  private sendResize(): void {
    if (this.ws?.readyState !== WebSocket.OPEN || !this.term) return;
    const { cols, rows } = this.term;
    if (cols < 2 || rows < 2) return;
    if (cols === this.sentCols && rows === this.sentRows) return;
    this.sentCols = cols;
    this.sentRows = rows;
    this.ws.send(JSON.stringify({ type: 'resize', cols, rows }));
  }

  private clearFitTimer(): void {
    if (this.fitTimer != null) this.fitTimerWin?.clearTimeout(this.fitTimer);
    this.fitTimer = null;
    this.fitTimerWin = null;
  }

  private scheduleFit(): void {
    if (!this.host.visible()) return;
    this.clearFitTimer();
    this.fitTimerWin = this.win();
    this.fitTimer = this.fitTimerWin.setTimeout(() => {
      this.fitTimer = null;
      this.fitAndResize();
    }, 100);
  }

  private cancelWrite(): void {
    if (this.writeFrame) this.writeFrameWin?.cancelAnimationFrame(this.writeFrame);
    this.writeFrame = 0;
    this.writeFrameWin = null;
  }

  private flushWrite(): void {
    this.writeFrame = 0;
    this.writeFrameWin = null;
    if (!this.term || !this.pendingWrite) return;
    const chunk = this.pendingWrite;
    this.pendingWrite = '';
    this.term.write(chunk);
  }

  private queueWrite(text: string): void {
    this.pendingWrite += text;
    if (!this.term || this.writeFrame) return;
    this.writeFrameWin = this.win();
    this.writeFrame = this.writeFrameWin.requestAnimationFrame(() => this.flushWrite());
  }

  private handleControl(raw: string): boolean {
    let msg: {
      type?: string;
      conn_id?: string;
      hostname?: string;
      port?: number;
      fingerprint?: string;
      key_type?: string;
      status?: string;
      previous?: string;
      error?: string;
    };
    try {
      msg = JSON.parse(raw);
    } catch {
      return false;
    }
    switch (msg.type) {
      case 'ready':
        if (!msg.conn_id) return false;
        this.setConnId(msg.conn_id);
        this.state.status.set('');
        this.fitAndResize();
        this.focus();
        return true;
      case 'hostkey':
        this.state.hostKey.set({
          hostname: msg.hostname || '',
          port: msg.port || 22,
          fingerprint: msg.fingerprint || '',
          key_type: msg.key_type || '',
          status: msg.status || 'new',
          previous: msg.previous,
        });
        return true;
      case 'error':
        this.state.status.set(msg.error || 'Connection failed');
        return true;
      case 'keepalive':
      case 'pong':
        return true;
      default:
        return false;
    }
  }

  private connect(): void {
    this.state.serverBackOnline.set(false);
    this.state.ended.set(false);
    this.state.hostKey.set(null);
    this.sentCols = 0;
    this.sentRows = 0;
    this.clearPing();
    this.closeSocket();
    if (!this.alive) return;

    const ws = new WebSocket(wsURL('/ws/terminal', { host_id: this.host.hostId() }));
    this.ws = ws;
    ws.binaryType = 'arraybuffer';
    // Holds a character split between two messages until the rest arrives.
    const decoder = new TextDecoder();

    ws.onopen = () => {
      if (!this.alive) return;
      this.state.status.set('Handshaking…');
      this.sendResize();
    };

    ws.onmessage = (ev) => {
      if (typeof ev.data === 'string') {
        if (!this.handleControl(ev.data)) this.queueWrite(ev.data);
        return;
      }
      // Binary messages are terminal output. Control messages arrive as text, so
      // output that looks like one (a JSON file, say) is printed, not obeyed.
      this.queueWrite(decoder.decode(new Uint8Array(ev.data as ArrayBuffer), { stream: true }));
      if (!this.state.connId()) {
        this.state.status.set('');
        this.focus();
      }
    };

    ws.onerror = () => {
      if (this.alive) this.state.status.set('WebSocket error');
    };

    ws.onclose = () => {
      if (!this.alive) return;
      this.state.hostKey.set(null);
      const status = this.state.status();
      const wasConnected = !!this.state.connId();
      if (wasConnected) {
        this.state.status.set('Session ended');
        this.setConnId(null);
      } else if (['Handshaking…', 'Connecting…', ''].includes(status)) {
        this.state.status.set('Disconnected');
      }
      this.state.ended.set(true);
      this.watchForServer();
    };
  }

  /** Say when an unreachable server answers again. */
  private watchForServer(): void {
    this.clearPing();
    let wasDown = false;
    this.pingTimer = window.setInterval(async () => {
      if (!this.alive) return this.clearPing();
      if (document.visibilityState === 'hidden') return;
      try {
        const { up } = await api.pingHost(this.host.hostId());
        if (!up) {
          wasDown = true;
          return;
        }
        this.clearPing();
        this.state.serverBackOnline.set(wasDown);
      } catch {
        wasDown = true;
      }
    }, 5000);
  }

  // Clipboard

  private termActive(target: EventTarget | null): boolean {
    if (!this.host.visible()) return false;
    if (target && this.el.contains(target as Node)) return true;
    const active = this.el.ownerDocument.activeElement;
    return !!active && this.el.contains(active);
  }

  private paste(text: string): void {
    if (text) this.term?.paste(trimClipboardText(text));
  }

  private pasteFromClipboard(): void {
    void readClipboard(this.win()).then((text) => this.paste(text));
  }

  private copySelection(): void {
    const sel = this.term?.getSelection();
    if (sel) void writeClipboard(this.win(), sel);
  }

  private readonly onCopy = (ev: ClipboardEvent): void => {
    if (this.termActive(ev.target)) this.copySelection();
  };

  private readonly onPaste = (ev: ClipboardEvent): void => {
    if (!this.term || !this.termActive(ev.target)) return;
    if (isEditableTarget(ev.target) && !isXtermHelper(ev.target)) return;
    ev.preventDefault();
    ev.stopImmediatePropagation();
    if (this.middlePasteAt && Date.now() - this.middlePasteAt < 100) return;
    const fromEvent = ev.clipboardData?.getData('text/plain') || '';
    if (fromEvent) {
      rememberClipboard(fromEvent);
      this.paste(fromEvent);
      return;
    }
    const fallback = sharedClipboardText() || this.term.getSelection() || this.primaryText;
    if (fallback) this.paste(fallback);
    else this.pasteFromClipboard();
  };

  private readonly onMouseDown = (ev: MouseEvent): void => {
    if (!this.term) return;
    if (ev.button === 1) {
      const text = this.term.getSelection() || this.primaryText || sharedClipboardText();
      if (!text) return;
      ev.preventDefault();
      this.middlePasteAt = Date.now();
      this.paste(text);
    } else if (ev.button === 2) {
      // Right-click copies a selection, and pastes when there is none.
      ev.preventDefault();
      ev.stopPropagation();
      if (this.term.getSelection()) this.copySelection();
      else this.pasteFromClipboard();
    }
  };

  private readonly onContextMenu = (ev: MouseEvent): void => ev.preventDefault();

  // The desktop web views do not raise copy and paste for these chords themselves.
  private readonly onShortcut = (ev: KeyboardEvent): void => {
    if (!this.host.visible() || !(ev.metaKey || ev.ctrlKey) || ev.shiftKey || ev.altKey) return;
    if (isEditableTarget(ev.target) && !isXtermHelper(ev.target)) return;
    const key = ev.key.toLowerCase();
    if ((key !== 'c' && key !== 'v') || !this.termActive(ev.target)) return;
    if (key === 'v') {
      // Wayland grants clipboard access only to the paste that follows Ctrl+V,
      // so the key is left alone and the text taken from that event.
      if (isLinuxDesktop()) return;
      ev.preventDefault();
      ev.stopImmediatePropagation();
      this.pasteFromClipboard();
    } else if (!ev.ctrlKey) {
      ev.preventDefault();
      ev.stopImmediatePropagation();
      this.copySelection();
    }
  };

  private bind(): void {
    this.unbind();
    const doc = this.el.ownerDocument;
    this.boundDoc = doc;
    doc.addEventListener('copy', this.onCopy, true);
    doc.addEventListener('paste', this.onPaste, true);
    this.el.addEventListener('mousedown', this.onMouseDown, true);
    this.el.addEventListener('contextmenu', this.onContextMenu, true);
    if (isDesktopShell()) doc.addEventListener('keydown', this.onShortcut, true);
    const Observer = (this.win() as Window & typeof globalThis).ResizeObserver || ResizeObserver;
    this.resizeObserver = new Observer(() => this.scheduleFit());
    this.resizeObserver.observe(this.el);
  }

  private unbind(): void {
    this.boundDoc?.removeEventListener('copy', this.onCopy, true);
    this.boundDoc?.removeEventListener('paste', this.onPaste, true);
    this.boundDoc?.removeEventListener('keydown', this.onShortcut, true);
    this.boundDoc = null;
    this.el.removeEventListener('mousedown', this.onMouseDown, true);
    this.el.removeEventListener('contextmenu', this.onContextMenu, true);
    this.resizeObserver?.disconnect();
    this.resizeObserver = null;
  }

  // Terminal

  applySettings(): void {
    if (!this.term) return;
    const settings = this.host.settings();
    this.term.options.theme = terminalTheme(settings?.terminal_theme);
    this.term.options.fontFamily =
      settings?.terminal_font_family || 'JetBrains Mono, ui-monospace, monospace';
    this.term.options.fontSize = settings?.terminal_font_size || 14;
    this.fitAndResize();
  }

  private onKey(ev: KeyboardEvent): boolean {
    const down = ev.type === 'keydown';
    const key = ev.key.toLowerCase();
    if (ev.ctrlKey && ev.shiftKey && key === 'f') {
      if (down) {
        ev.preventDefault();
        this.host.openSearch();
      }
      return false;
    }
    // The command palette and the app's Ctrl+Shift shortcuts belong to the app.
    if ((ev.ctrlKey || ev.metaKey) && ev.shiftKey && ['k', 'p', 'w', 'r'].includes(key)) {
      return false;
    }
    if (ev.metaKey && !ev.ctrlKey && key === 'k') return false;
    if (!(ev.ctrlKey || ev.metaKey) || ev.altKey) return true;
    if (key === 'c') {
      if (down && this.term?.hasSelection()) this.copySelection();
      if (ev.shiftKey || ev.ctrlKey) return true;
      if (down) ev.preventDefault();
      return false;
    }
    if (key === 'v' && !ev.shiftKey) {
      if (isLinuxDesktop()) return false;
      if (isDesktopShell()) return true;
      if (down) {
        ev.preventDefault();
        void readClipboard(this.win())
          .then((text) => this.paste(text))
          .catch(() => this.paste(sharedClipboardText() || this.primaryText));
      }
      return false;
    }
    return true;
  }

  private createTerminal(): void {
    const settings = this.host.settings();
    const term = new Terminal({
      cursorBlink: true,
      scrollback: 5000,
      fontFamily: settings?.terminal_font_family || 'JetBrains Mono, ui-monospace, monospace',
      fontSize: settings?.terminal_font_size || 14,
      theme: terminalTheme(settings?.terminal_theme),
      macOptionIsMeta: isMacDesktop(),
    });
    this.term = term;
    this.fit = new FitAddon();
    this.search = new SearchAddon();
    term.loadAddon(this.fit);
    term.loadAddon(this.search);
    term.loadAddon(
      new WebLinksAddon((_ev, uri) => window.open(uri, '_blank', 'noopener,noreferrer')),
    );
    term.open(this.el);
    try {
      this.fit.fit();
    } catch {
      /* not laid out yet */
    }
    term.attachCustomKeyEventHandler((ev) => this.onKey(ev));
    term.onSelectionChange(() => {
      const sel = term.getSelection();
      if (sel) {
        this.primaryText = sel;
        rememberClipboard(sel);
      }
    });
    term.onData((data) => {
      this.send(data);
      this.host.broadcast(data);
    });
    term.onResize(() => this.sendResize());
  }

  private disposeTerminal(): void {
    this.cancelWrite();
    try {
      this.term?.dispose();
    } catch {
      /* addons already gone */
    }
    this.term = null;
    this.fit = null;
    this.search = null;
  }

  // A terminal cannot move between documents, so a popout builds a new one.
  private rebuildTerminal(): void {
    this.flushWrite();
    const buffer = this.term?.buffer.active;
    const lines: string[] = [];
    for (let i = 0; buffer && i < buffer.length; i++) {
      lines.push(buffer.getLine(i)?.translateToString(true) ?? '');
    }
    while (lines.length && !lines[lines.length - 1].trim()) lines.pop();
    this.unbind();
    this.disposeTerminal();
    this.el.replaceChildren();
    this.sentCols = 0;
    this.sentRows = 0;
    this.createTerminal();
    if (lines.length) this.term!.write(lines.join('\r\n'));
  }
}

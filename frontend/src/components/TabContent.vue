<script setup lang="ts">
import {
  onMounted,
  onUnmounted,
  ref,
  watch,
  nextTick,
} from "vue";
import { watchDisplayStall } from "@/guacStall";
import {
  api,
  isDesktopShell,
  sessionToken,
  wsOrigin,
  wsURL,
  type HostProtocol,
  type Settings,
} from "@/api";
import {
  fullscreenElementOf,
  type FullscreenDocument,
  type FullscreenHost,
  useMacNativeFullscreen,
} from "@/fullscreen";
import { Terminal } from "@xterm/xterm";
import { FitAddon } from "@xterm/addon-fit";
import { SearchAddon } from "@xterm/addon-search";
import { WebLinksAddon } from "@xterm/addon-web-links";
import "@xterm/xterm/css/xterm.css";
import SftpPanel from "./SftpPanel.vue";
import Guacamole from "guacamole-common-js";
import { Minimize2, Search, X } from "@lucide/vue";
import { addGuacKeySink, releaseGuacKey, removeGuacKeySink, type GuacKeySink } from "@/guacKeyboard";
import { desktopToggleFullscreen, desktopWindowIsFullscreen } from "@/desktopBridge";
import {
  readClipboard,
  readHostClipboard,
  rememberClipboard,
  sharedClipboardText,
  trimClipboardText,
  writeClipboard,
} from "@/clipboard";

const CLIPBOARD_MAX = 1024 * 1024;

const props = defineProps<{
  hostId: string;
  protocol: HostProtocol;
  visible: boolean;
  showSftp: boolean;
  poppedOut?: boolean;
  settings: Settings | null;
}>();

const emit = defineEmits<{
  (e: "broadcast-data", data: string): void;
  (e: "fullscreen-change", on: boolean): void;
  (e: "session-ready", connId: string): void;
  (e: "session-ended", connId: string): void;
}>();

function setConnId(id: string | null) {
  const prev = connId.value;
  if (prev && prev !== id) emit("session-ended", prev);
  connId.value = id;
  if (id) emit("session-ready", id);
}

function notifyFullscreenChange() {
  emit("fullscreen-change", isFullscreen.value);
}

function typeIntoGuac(text: string) {
  if (!guacClient) return;
  const press = (keysym: number) => {
    guacClient?.sendKeyEvent(1, keysym);
    guacClient?.sendKeyEvent(0, keysym);
  };
  const chars = Array.from(text);
  for (let i = 0; i < chars.length; i++) {
    const ch = chars[i];
    if (ch === "\r") {
      if (chars[i + 1] === "\n") i += 1;
      press(0xff0d);
      continue;
    }
    if (ch === "\n") {
      press(0xff0d);
      continue;
    }
    if (ch === "\t") {
      press(0xff09);
      continue;
    }
    const code = ch.codePointAt(0);
    if (code === undefined) continue;
    press(code <= 0xff ? code : 0x01000000 + code);
  }
  guacEl.value?.focus({ preventScroll: true });
}

defineExpose({
  sendData: (data: string) => {
    if (!isSSH()) {
      typeIntoGuac(data);
      return;
    }
    if (ws && ws.readyState === WebSocket.OPEN) {
      ws.send(new TextEncoder().encode(data));
    }
  },
  reconnect,
  relayout,
  toggleFullscreen,
  exitFullscreen,
  enterFullscreen,
  isFullscreen: () => isFullscreen.value,
});

type HostKeyPrompt = {
  hostname: string;
  port: number;
  fingerprint: string;
  key_type: string;
  status: string;
  previous?: string;
};

const termEl = ref<HTMLElement | null>(null);
const guacEl = ref<HTMLElement | null>(null);
const guacClipboardEl = ref<HTMLTextAreaElement | null>(null);
const sessionPane = ref<HTMLElement | null>(null);
const searchInput = ref<HTMLInputElement | null>(null);
const status = ref("Connecting…");
const connId = ref<string | null>(null);
const serverBackOnline = ref(false);
// Why the display needs a reconnect. It is never automatic: each RDP connection
// can raise a sign-in prompt (Duo, say), so the user has to ask for it.
const guacProblem = ref("");
let stopStallWatch: (() => void) | null = null;
const hostKeyPrompt = ref<HostKeyPrompt | null>(null);
const showSearch = ref(false);
const searchQuery = ref("");
const isFullscreen = ref(false);

let ws: WebSocket | null = null;
let term: Terminal | null = null;
let fit: FitAddon | null = null;
let searchAddon: SearchAddon | null = null;
let ro: ResizeObserver | null = null;
let visibilityHandler: (() => void) | null = null;
let visibilityDoc: Document | null = null;
let pingInterval: number | null = null;
let guacClient: InstanceType<typeof Guacamole.Client> | null = null;
let guacKeySink: GuacKeySink | null = null;
let guacPasteHandler: ((ev: ClipboardEvent) => void) | null = null;
let guacCopyHandler: ((ev: ClipboardEvent) => void) | null = null;
let guacFocusHandler: ((ev: Event) => void) | null = null;
let guacOutsideClick: ((ev: MouseEvent) => void) | null = null;
let guacPasteDoc: Document | null = null;
let guacOutsideDoc: Document | null = null;
let guacInputActive = false;
let guacResizeTimer: number | null = null;
let lastGuacRemoteW = 0;
let lastGuacRemoteH = 0;
let fullscreenHandler: (() => void) | null = null;
let fullscreenDoc: Document | null = null;
let macFullscreenResize: (() => void) | null = null;
let guacCtrlDown = false;
let guacMetaDown = false;
let guacPastePending = false;
let guacSwallowPasteKeyup = false;
let guacPasteKeysym = 0x76;
let linuxPasteKeyup: ((ev: KeyboardEvent) => void) | null = null;
let guacPasteFallbackTimer: number | null = null;
let sessionClipboardKeyHandler: ((ev: KeyboardEvent) => void) | null = null;
let sessionClipboardKeyDoc: Document | null = null;
let sessionMacKeyHandler: ((ev: KeyboardEvent) => void) | null = null;
let sessionMacKeyEl: HTMLElement | null = null;
let guacDomMetaHandler: ((ev: KeyboardEvent) => void) | null = null;
let lastPushedClipboard = "";
let sessionAlive = true;
let sshPrimaryText = "";
let sshClipDoc: Document | null = null;
let sshClipEl: HTMLElement | null = null;
let sshMiddlePasteAt = 0;
let sshFitTimer: number | null = null;
let sshFitTimerWin: Window | null = null;
let lastSentCols = 0;
let lastSentRows = 0;
let pendingTermWrite = "";
let termWriteRaf = 0;
let termWriteRafWin: Window | null = null;

function clearPingInterval() {
  if (pingInterval) {
    clearInterval(pingInterval);
    pingInterval = null;
  }
}

function closeSocket() {
  if (!ws) return;
  const socket = ws;
  ws = null;
  socket.onopen = null;
  socket.onmessage = null;
  socket.onerror = null;
  socket.onclose = null;
  try {
    socket.close();
  } catch {
    /* ignore */
  }
}

const isSSH = () => props.protocol === "ssh";

function terminalTheme() {
  const name = props.settings?.terminal_theme || "default";
  if (name === "light") {
    return {
      background: "#f6f8fa",
      foreground: "#1f2328",
      cursor: "#1ebe8a",
      selectionBackground: "rgba(30, 190, 138, 0.3)",
    };
  }
  if (name === "solarized") {
    return {
      background: "#002b36",
      foreground: "#839496",
      cursor: "#268bd2",
      selectionBackground: "rgba(38, 139, 210, 0.3)",
    };
  }
  return {
    background: "#070708",
    foreground: "#e6edf3",
    cursor: "#1ebe8a",
    selectionBackground: "rgba(30, 190, 138, 0.3)",
  };
}

function wsUrl(hostId: string): string {
  const path = isSSH() ? "/ws/terminal" : "/ws/guac";
  return wsURL(path, { host_id: hostId });
}

function sendResize() {
  if (!ws || ws.readyState !== WebSocket.OPEN || !term) return;
  const cols = term.cols;
  const rows = term.rows;
  if (cols < 2 || rows < 2) return;
  if (cols === lastSentCols && rows === lastSentRows) return;
  lastSentCols = cols;
  lastSentRows = rows;
  ws.send(JSON.stringify({ type: "resize", cols, rows }));
}

function sendPing() {
  if (ws && ws.readyState === WebSocket.OPEN) {
    ws.send(JSON.stringify({ type: "ping" }));
  }
}

function clearSshFitTimer() {
  if (sshFitTimer != null && sshFitTimerWin) {
    sshFitTimerWin.clearTimeout(sshFitTimer);
  }
  sshFitTimer = null;
  sshFitTimerWin = null;
}

function fitAndResize() {
  if (!fit || !term || !props.visible) return;
  try {
    const proposed = fit.proposeDimensions();
    if (proposed && proposed.cols === term.cols && proposed.rows === term.rows) {
      sendResize();
      return;
    }
    fit.fit();
  } catch {
    /* ignore */
  }
  sendResize();
}

function scheduleSshFit() {
  if (!isSSH() || !props.visible) return;
  const win = sessionWin();
  clearSshFitTimer();
  sshFitTimerWin = win;
  sshFitTimer = win.setTimeout(() => {
    sshFitTimer = null;
    sshFitTimerWin = null;
    fitAndResize();
  }, 100);
}

function cancelTermWriteRaf() {
  if (termWriteRaf && termWriteRafWin) {
    termWriteRafWin.cancelAnimationFrame(termWriteRaf);
  }
  termWriteRaf = 0;
  termWriteRafWin = null;
}

function flushTermWrite() {
  termWriteRaf = 0;
  termWriteRafWin = null;
  if (!term || !pendingTermWrite) return;
  const chunk = pendingTermWrite;
  pendingTermWrite = "";
  term.write(chunk);
}

function queueTermWrite(text: string) {
  pendingTermWrite += text;
  if (!term || termWriteRaf) return;
  const win = sessionWin();
  termWriteRafWin = win;
  termWriteRaf = win.requestAnimationFrame(flushTermWrite);
}

function isControlMessage(raw: string): boolean {
  try {
    const o = JSON.parse(raw) as {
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
    if (o.type === "ready" && o.conn_id) {
      setConnId(o.conn_id);
      status.value = "";
      fitAndResize();
      term?.focus();
      return true;
    }
    if (o.type === "hostkey") {
      hostKeyPrompt.value = {
        hostname: o.hostname || "",
        port: o.port || 22,
        fingerprint: o.fingerprint || "",
        key_type: o.key_type || "",
        status: o.status || "new",
        previous: o.previous,
      };
      return true;
    }
    if (o.type === "error") {
      status.value = o.error || "Connection failed";
      return true;
    }
    if (o.type === "keepalive" || o.type === "pong") {
      return true;
    }
  } catch {
    /* not JSON control traffic */
  }
  return false;
}

function replyHostKey(accept: boolean, replace: boolean) {
  if (ws && ws.readyState === WebSocket.OPEN) {
    ws.send(JSON.stringify({ type: "hostkey-reply", accept, replace }));
  }
  hostKeyPrompt.value = null;
}

function connectSsh() {
  serverBackOnline.value = false;
  hostKeyPrompt.value = null;
  lastSentCols = 0;
  lastSentRows = 0;
  clearPingInterval();
  closeSocket();
  if (!sessionAlive) return;

  ws = new WebSocket(wsUrl(props.hostId));
  ws.binaryType = "arraybuffer";
  // Holds a character split between two messages until the rest arrives.
  const decoder = new TextDecoder();

  ws.onopen = () => {
    if (!sessionAlive) return;
    status.value = "Handshaking…";
    sendResize();
  };

  ws.onmessage = (ev) => {
    if (typeof ev.data === "string") {
      if (isControlMessage(ev.data)) return;
      queueTermWrite(ev.data);
      return;
    }
    // Binary messages are terminal output. Control messages arrive as text, so
    // output that looks like one (a JSON file, say) is printed, not obeyed.
    queueTermWrite(decoder.decode(new Uint8Array(ev.data as ArrayBuffer), { stream: true }));
    if (!connId.value) {
      status.value = "";
      term?.focus();
    }
  };

  ws.onerror = () => {
    if (!sessionAlive) return;
    status.value = "WebSocket error";
  };

  ws.onclose = () => {
    if (!sessionAlive) return;
    hostKeyPrompt.value = null;
    if (connId.value) {
      status.value = "Session ended";
      setConnId(null);
    } else if (
      status.value === "Handshaking…" ||
      status.value === "Connecting…" ||
      status.value === ""
    ) {
      status.value = "Disconnected";
    }

    clearPingInterval();
    pingInterval = window.setInterval(async () => {
      if (!sessionAlive) {
        clearPingInterval();
        return;
      }
      try {
        const { up } = await api.pingHost(props.hostId);
        if (up) {
          clearPingInterval();
          serverBackOnline.value = true;
        }
      } catch {
        /* ignore */
      }
    }, 5000);
  };
}

function guacStatusText(e: { message?: string; code?: number } | undefined): string {
  const msg = e?.message?.trim();
  if (msg) return msg;
  switch (e?.code) {
    case 0x0203:
      return "guacd or remote desktop error";
    case 0x0207:
      return "Could not open the display websocket";
    case 0x0208:
      return "Display server unavailable";
    case 0x0200:
      return "Display connection failed";
    default:
      return "Display error";
  }
}

function guacElementSize(): { width: number; height: number } | null {
  const el = guacEl.value;
  if (!el) return null;
  const width = Math.round(el.clientWidth);
  const height = Math.round(el.clientHeight);
  if (width < 320 || height < 240) return null;
  return { width, height };
}

function guacConnectSize(): { width: number; height: number } {
  return guacElementSize() ?? { width: 1920, height: 1080 };
}

function fitGuacDisplay() {
  const el = guacEl.value;
  const display = guacClient?.getDisplay();
  if (!el || !display || !props.visible) return;
  const dw = display.getWidth();
  const dh = display.getHeight();
  if (!dw || !dh) return;
  const scale = Math.min(el.clientWidth / dw, el.clientHeight / dh);
  if (scale > 0 && Number.isFinite(scale)) {
    display.scale(scale);
  }
}

function scheduleGuacRemoteResize() {
  if (!props.visible || !guacClient) return;
  if (guacResizeTimer) {
    window.clearTimeout(guacResizeTimer);
  }
  guacResizeTimer = window.setTimeout(() => {
    if (!props.visible || !guacClient) return;
    const size = guacElementSize();
    if (!size) return;
    if (size.width === lastGuacRemoteW && size.height === lastGuacRemoteH) {
      fitGuacDisplay();
      return;
    }
    lastGuacRemoteW = size.width;
    lastGuacRemoteH = size.height;
    guacClient.sendSize(size.width, size.height);
    fitGuacDisplay();
  }, 200);
}

function sessionDoc(): Document {
  return (
    termEl.value?.ownerDocument ||
    guacEl.value?.ownerDocument ||
    sessionPane.value?.ownerDocument ||
    document
  );
}

function sessionWin(): Window {
  return sessionDoc().defaultView || window;
}

function guacDisplayFocused(): boolean {
  return guacInputActive && props.visible;
}

function guacClipboardShortcutReady(target: EventTarget | null): boolean {
  if (!props.visible || isSSH()) return false;
  const wrap = guacEl.value;
  if (!wrap) return false;
  if (target === guacClipboardEl.value && guacPastePending) return true;
  if (guacInputActive) return true;
  if (target instanceof Node && wrap.contains(target)) return true;
  const ae = sessionDoc().activeElement;
  return ae instanceof Node && wrap.contains(ae);
}

function isEditableTarget(el: EventTarget | null): boolean {
  if (!(el instanceof HTMLElement)) return false;
  if (el === guacClipboardEl.value) return false;
  const tag = el.tagName;
  return tag === "INPUT" || tag === "TEXTAREA" || tag === "SELECT" || el.isContentEditable;
}

function isXtermHelper(el: EventTarget | null): boolean {
  return el instanceof HTMLElement && el.classList.contains("xterm-helper-textarea");
}

function sshTermActive(target: EventTarget | null): boolean {
  const el = termEl.value;
  if (!el || !props.visible) return false;
  if (target instanceof Node && el.contains(target)) return true;
  const ae = sessionDoc().activeElement;
  return ae instanceof Node && el.contains(ae);
}

function pasteSsh(text: string) {
  if (!term || !text) return;
  term.paste(trimClipboardText(text));
}

function onSshCopy(ev: ClipboardEvent) {
  if (!term || !sshTermActive(ev.target)) return;
  const sel = term.getSelection();
  if (!sel) return;
  void writeClipboard(sessionWin(), sel);
}

function onSshPaste(ev: ClipboardEvent) {
  if (!term || !sshTermActive(ev.target)) return;
  if (isEditableTarget(ev.target) && !isXtermHelper(ev.target)) return;
  if (sshMiddlePasteAt && Date.now() - sshMiddlePasteAt < 100) {
    ev.preventDefault();
    ev.stopImmediatePropagation();
    return;
  }
  const fromEvent = ev.clipboardData?.getData("text/plain") || "";
  if (fromEvent) {
    rememberClipboard(fromEvent);
    ev.preventDefault();
    ev.stopImmediatePropagation();
    // xterm also pastes on this event. Stop it here so Linux Ctrl+V is sent once.
    if (isLinuxDesktop()) ev.stopPropagation();
    pasteSsh(fromEvent);
    return;
  }
  const fallback = sharedClipboardText() || term.getSelection() || sshPrimaryText;
  ev.preventDefault();
  ev.stopImmediatePropagation();
  if (fallback) {
    pasteSsh(fallback);
    return;
  }
  void readClipboard(sessionWin()).then((text) => {
    if (text) pasteSsh(text);
  });
}

function onSshMiddleClick(ev: MouseEvent) {
  if (ev.button !== 1) return;
  const el = termEl.value;
  if (!term || !el || !el.contains(ev.target as Node)) return;
  const text = term.getSelection() || sshPrimaryText || sharedClipboardText();
  if (!text) return;
  ev.preventDefault();
  sshMiddlePasteAt = Date.now();
  pasteSsh(text);
}

function onSshRightClick(ev: MouseEvent) {
  if (ev.button !== 2) return;
  const el = termEl.value;
  if (!term || !el || !el.contains(ev.target as Node)) return;
  const sel = term.getSelection();
  ev.preventDefault();
  ev.stopPropagation();
  if (sel) {
    void writeClipboard(sessionWin(), sel);
    return;
  }
  void readClipboard(sessionWin()).then((text) => {
    if (text) pasteSsh(text);
  });
}

function onSshContextMenu(ev: MouseEvent) {
  if (!termEl.value?.contains(ev.target as Node)) return;
  ev.preventDefault();
}

function disposeSshClipboard() {
  if (sshClipDoc) {
    sshClipDoc.removeEventListener("copy", onSshCopy, true);
    sshClipDoc.removeEventListener("paste", onSshPaste, true);
  }
  sshClipEl?.removeEventListener("mousedown", onSshMiddleClick, true);
  sshClipEl?.removeEventListener("mousedown", onSshRightClick, true);
  sshClipEl?.removeEventListener("contextmenu", onSshContextMenu, true);
  sshClipDoc = null;
  sshClipEl = null;
  disposeSessionClipboardKeys();
}

function bindSshClipboard() {
  const el = termEl.value;
  if (!el) return;
  const doc = el.ownerDocument || sessionDoc();
  disposeSshClipboard();
  sshClipDoc = doc;
  sshClipEl = el;
  doc.addEventListener("copy", onSshCopy, true);
  doc.addEventListener("paste", onSshPaste, true);
  el.addEventListener("mousedown", onSshMiddleClick, true);
  el.addEventListener("mousedown", onSshRightClick, true);
  el.addEventListener("contextmenu", onSshContextMenu, true);
  bindSessionClipboardKeys();
}

function armGuacInput() {
  const wrap = guacEl.value;
  guacInputActive = true;
  wrap?.focus({ preventScroll: true });
}

const GUAC_CTRL_L = 0xffe3;
const GUAC_CTRL_R = 0xffe4;
const GUAC_META_L = 0xffe7;
const GUAC_META_R = 0xffe8;
const GUAC_SUPER_L = 0xffeb;
const GUAC_SUPER_R = 0xffec;
const GUAC_KEY_C = 0x63;
const GUAC_KEY_C_SHIFT = 0x43;
const GUAC_KEY_V = 0x76;
const GUAC_KEY_V_SHIFT = 0x56;

function isGuacCtrl(keysym: number): boolean {
  return keysym === GUAC_CTRL_L || keysym === GUAC_CTRL_R;
}

function isGuacMeta(keysym: number): boolean {
  return (
    keysym === GUAC_META_L ||
    keysym === GUAC_META_R ||
    keysym === GUAC_SUPER_L ||
    keysym === GUAC_SUPER_R
  );
}

function isGuacC(keysym: number): boolean {
  return keysym === GUAC_KEY_C || keysym === GUAC_KEY_C_SHIFT;
}

function isGuacV(keysym: number): boolean {
  return keysym === GUAC_KEY_V || keysym === GUAC_KEY_V_SHIFT;
}

function sendGuacClipboard(text: string) {
  if (!guacClient || text.length > CLIPBOARD_MAX) return;
  if (text === lastPushedClipboard) return;
  lastPushedClipboard = text;
  const stream = guacClient.createClipboardStream("text/plain");
  const writer = new Guacamole.StringWriter(stream);
  writer.sendText(text);
  writer.sendEnd();
}

function sendGuacCtrlChord(keyKeysym: number) {
  guacClient?.sendKeyEvent(1, GUAC_CTRL_L);
  guacClient?.sendKeyEvent(1, keyKeysym);
  guacClient?.sendKeyEvent(0, keyKeysym);
  guacClient?.sendKeyEvent(0, GUAC_CTRL_L);
}

function clearGuacPasteFallback() {
  if (guacPasteFallbackTimer) {
    window.clearTimeout(guacPasteFallbackTimer);
    guacPasteFallbackTimer = null;
  }
}

function releaseGuacClipboardField() {
  const el = guacClipboardEl.value;
  if (!el) return;
  el.value = "";
  el.readOnly = true;
}

function finishGuacPaste(text: string, keysym: number) {
  if (!guacPastePending) return;
  clearGuacPasteFallback();
  guacPastePending = false;
  releaseGuacClipboardField();
  if (text && text.length <= CLIPBOARD_MAX) {
    sendGuacClipboard(text);
  }
  // No host text: do not synthesize Ctrl+V. The guest would paste its own clipboard.
  if (!text && isLinuxDesktop()) {
    guacEl.value?.focus({ preventScroll: true });
    return;
  }
  sessionWin().setTimeout(() => {
    sendGuacCtrlChord(keysym);
    guacEl.value?.focus({ preventScroll: true });
  }, 30);
}

function armGuacClipboardCapture() {
  if (isDesktopShell()) return;
  const el = guacClipboardEl.value;
  if (!el) return;
  el.value = "";
  el.focus({ preventScroll: true });
}

function scheduleGuacPasteFallback(keysym: number) {
  clearGuacPasteFallback();
  const delay = isLinuxDesktop() ? 200 : 80;
  guacPasteFallbackTimer = window.setTimeout(() => {
    guacPasteFallbackTimer = null;
    if (!guacPastePending) return;
    if (isLinuxDesktop()) {
      void readHostClipboard(sessionWin()).then((text) => {
        if (!guacPastePending) return;
        finishGuacPaste(text, keysym);
      });
      return;
    }
    const dumped = isDesktopShell()
      ? sharedClipboardText()
      : guacClipboardEl.value?.value || sharedClipboardText() || "";
    finishGuacPaste(dumped, keysym);
  }, delay);
}

function clearLinuxPasteKeyup() {
  if (!linuxPasteKeyup) return;
  window.removeEventListener("keyup", linuxPasteKeyup, true);
  linuxPasteKeyup = null;
}

function armLinuxGuacPasteTarget() {
  const el = guacClipboardEl.value;
  if (!el) return;
  guacInputActive = true;
  // Writable so WebKitGTK requests the Wayland clipboard for this Ctrl+V.
  el.readOnly = false;
  el.value = "";
  el.focus({ preventScroll: true });
}

// Focus moves to the hidden field during keydown, so keyup lands there instead
// of on the display. Release Ctrl from that event or the next key is a chord.
function watchLinuxPasteKeyup() {
  clearLinuxPasteKeyup();
  let sawV = false;
  let sawCtrl = false;
  linuxPasteKeyup = (ev: KeyboardEvent) => {
    const wrap = guacEl.value;
    if (ev.key.toLowerCase() === "v") {
      sawV = true;
      if (wrap) releaseGuacKey(wrap, guacPasteKeysym);
      ev.preventDefault();
      ev.stopPropagation();
    } else if (ev.key === "Control") {
      sawCtrl = true;
      const keysym = ev.location === 2 ? GUAC_CTRL_R : GUAC_CTRL_L;
      if (wrap) releaseGuacKey(wrap, keysym);
      else {
        guacCtrlDown = false;
        guacClient?.sendKeyEvent(0, keysym);
      }
      ev.stopPropagation();
    } else {
      return;
    }
    if (sawV && sawCtrl) clearLinuxPasteKeyup();
  };
  window.addEventListener("keyup", linuxPasteKeyup, true);
}

function startLinuxGuacPaste(keysym: number) {
  if (guacPastePending) return;
  guacPastePending = true;
  guacSwallowPasteKeyup = true;
  guacPasteKeysym = keysym;
  armLinuxGuacPasteTarget();
  watchLinuxPasteKeyup();
  scheduleGuacPasteFallback(keysym);
}

function startGuacPaste(keysym: number) {
  if (guacPastePending) return;
  guacPastePending = true;
  guacPasteKeysym = keysym;
  if (!isDesktopShell()) {
    armGuacClipboardCapture();
    scheduleGuacPasteFallback(keysym);
  }
  void readClipboard(sessionWin()).then((text) => {
    if (!guacPastePending) return;
    finishGuacPaste(text, keysym);
  });
}

function isMacDesktop(): boolean {
  const ua = navigator.userAgent || "";
  if (/Windows|Linux|X11|CrOS/i.test(ua)) return false;
  return isDesktopShell() && /Macintosh|Mac OS X/i.test(ua);
}

function isLinuxDesktop(): boolean {
  if (!isDesktopShell()) return false;
  return /Linux|X11/i.test(navigator.userAgent || "");
}

function runSessionPaste() {
  if (isSSH()) {
    void readClipboard(sessionWin()).then((text) => {
      if (text) pasteSsh(text);
    });
    return;
  }
  startGuacPaste(GUAC_KEY_V);
}

function runSessionCopy(ev: KeyboardEvent) {
  if (isSSH()) {
    const sel = term?.getSelection();
    if (sel) void writeClipboard(sessionWin(), sel);
    return;
  }
  const keysym = ev.shiftKey ? GUAC_KEY_C_SHIFT : GUAC_KEY_C;
  sendGuacCtrlChord(keysym);
}

function disposeSessionClipboardKeys() {
  if (sessionClipboardKeyHandler && sessionClipboardKeyDoc) {
    sessionClipboardKeyDoc.removeEventListener("keydown", sessionClipboardKeyHandler, true);
  }
  sessionClipboardKeyHandler = null;
  sessionClipboardKeyDoc = null;
  disposeSessionMacCommandKeys();
}

function disposeSessionMacCommandKeys() {
  if (sessionMacKeyHandler && sessionMacKeyEl) {
    sessionMacKeyEl.removeEventListener("keydown", sessionMacKeyHandler, true);
  }
  sessionMacKeyHandler = null;
  sessionMacKeyEl = null;
}

function onSessionClipboardKey(ev: KeyboardEvent) {
  if (!props.visible || ev.type !== "keydown" || !isDesktopShell()) return;
  if (!(ev.metaKey || ev.ctrlKey) || ev.shiftKey || ev.altKey) return;
  if (isEditableTarget(ev.target) && !isXtermHelper(ev.target)) return;

  const key = ev.key.toLowerCase();
  if (key === "v") {
    if (isSSH()) {
      if (!sshTermActive(ev.target)) return;
    } else if (!guacClipboardShortcutReady(ev.target)) {
      return;
    }
    // Wayland grants clipboard access only to the paste that follows Ctrl+V.
    // preventDefault here cancels that event, so the GTK read runs too late and
    // returns nothing. Leave the key alone and take the text from the paste event.
    if (isLinuxDesktop()) {
      if (!isSSH()) startLinuxGuacPaste(GUAC_KEY_V);
      return;
    }
    ev.preventDefault();
    ev.stopImmediatePropagation();
    runSessionPaste();
    return;
  }
  if (key !== "c") return;

  if (isSSH()) {
    if (!sshTermActive(ev.target)) return;
    if (ev.ctrlKey) return;
    ev.preventDefault();
    ev.stopImmediatePropagation();
    runSessionCopy(ev);
    return;
  }
  if (!guacClipboardShortcutReady(ev.target)) return;
  ev.preventDefault();
  ev.stopImmediatePropagation();
  runSessionCopy(ev);
}

function onMacCommandShortcut(ev: KeyboardEvent) {
  if (!props.visible || ev.type !== "keydown" || !isMacDesktop()) return;
  if (!ev.metaKey || ev.ctrlKey || ev.shiftKey || ev.altKey) return;
  if (isEditableTarget(ev.target) && !isXtermHelper(ev.target)) return;

  const key = ev.key.toLowerCase();
  if (key !== "c" && key !== "v") return;

  if (isSSH()) {
    if (!sshTermActive(ev.target)) return;
  } else if (!guacClipboardShortcutReady(ev.target)) {
    return;
  }

  ev.preventDefault();
  ev.stopImmediatePropagation();
  if (key === "v") {
    runSessionPaste();
    return;
  }
  runSessionCopy(ev);
}

function bindGuacDomMetaShortcuts(wrap: HTMLElement) {
  if (guacDomMetaHandler) {
    wrap.removeEventListener("keydown", guacDomMetaHandler, true);
  }
  guacDomMetaHandler = (ev: KeyboardEvent) => {
    if (!isMacDesktop() || ev.type !== "keydown") return;
    if (!ev.metaKey || ev.ctrlKey || ev.shiftKey || ev.altKey) return;
    if (!guacClipboardShortcutReady(ev.target)) return;
    const key = ev.key.toLowerCase();
    if (key === "v") {
      ev.preventDefault();
      ev.stopImmediatePropagation();
      startGuacPaste(GUAC_KEY_V);
      return;
    }
    if (key === "c") {
      ev.preventDefault();
      ev.stopImmediatePropagation();
      sendGuacCtrlChord(ev.shiftKey ? GUAC_KEY_C_SHIFT : GUAC_KEY_C);
    }
  };
  wrap.addEventListener("keydown", guacDomMetaHandler, true);
}

function bindSessionMacCommandKeys(el: HTMLElement | null) {
  disposeSessionMacCommandKeys();
  if (!isMacDesktop() || !el) return;
  sessionMacKeyEl = el;
  sessionMacKeyHandler = onMacCommandShortcut;
  el.addEventListener("keydown", sessionMacKeyHandler, true);
}

function bindSessionClipboardKeys() {
  disposeSessionClipboardKeys();
  if (!isDesktopShell()) return;
  const doc = sessionDoc();
  sessionClipboardKeyHandler = onSessionClipboardKey;
  sessionClipboardKeyDoc = doc;
  doc.addEventListener("keydown", sessionClipboardKeyHandler, true);
  if (isSSH()) {
    bindSessionMacCommandKeys(termEl.value);
  } else {
    bindSessionMacCommandKeys(guacEl.value);
  }
}

function onGuacPaste(ev: ClipboardEvent) {
  if (!guacClipboardShortcutReady(ev.target)) return;
  if (isEditableTarget(ev.target)) return;
  const text = ev.clipboardData?.getData("text/plain") || "";
  ev.preventDefault();
  if (text) rememberClipboard(text);
  if (guacPastePending) {
    if (isLinuxDesktop() && !text) return;
    ev.stopPropagation();
    finishGuacPaste(text, guacPasteKeysym);
    return;
  }
  if (isDesktopShell() && !isLinuxDesktop()) {
    // macOS routes Cmd+V through paste: / Edit menu, not keydown on the canvas.
    if (isMacDesktop()) {
      startGuacPaste(GUAC_KEY_V);
    }
    return;
  }
  if (text) {
    sendGuacClipboard(trimClipboardText(text));
  }
}

function onGuacCopy(ev: ClipboardEvent) {
  if (!isMacDesktop() || !guacClipboardShortcutReady(ev.target)) return;
  if (isEditableTarget(ev.target)) return;
  ev.preventDefault();
  sendGuacCtrlChord(GUAC_KEY_C);
}

function disposeGuacInput() {
  const wrap = guacEl.value;
  if (wrap) {
    removeGuacKeySink(wrap);
  }
  guacKeySink = null;
  if (guacPasteHandler) {
    guacPasteDoc?.removeEventListener("paste", guacPasteHandler, true);
    wrap?.removeEventListener("paste", guacPasteHandler);
  }
  guacPasteHandler = null;
  if (guacCopyHandler) {
    guacPasteDoc?.removeEventListener("copy", guacCopyHandler, true);
    wrap?.removeEventListener("copy", guacCopyHandler);
  }
  guacCopyHandler = null;
  guacPasteDoc = null;
  if (guacFocusHandler && wrap) {
    wrap.removeEventListener("mousedown", guacFocusHandler);
  }
  guacFocusHandler = null;
  if (guacOutsideClick) {
    guacOutsideDoc?.removeEventListener("mousedown", guacOutsideClick, true);
    guacOutsideClick = null;
  }
  guacOutsideDoc = null;
  clearGuacPasteFallback();
  clearLinuxPasteKeyup();
  guacPastePending = false;
  guacSwallowPasteKeyup = false;
  guacCtrlDown = false;
  guacMetaDown = false;
  guacInputActive = false;
  if (guacDomMetaHandler && wrap) {
    wrap.removeEventListener("keydown", guacDomMetaHandler, true);
  }
  guacDomMetaHandler = null;
  disposeSessionClipboardKeys();
}

function bindGuacDocEvents() {
  const wrap = guacEl.value;
  if (!wrap) return;
  const doc = sessionDoc();
  if (guacPasteHandler && guacPasteDoc) {
    guacPasteDoc.removeEventListener("paste", guacPasteHandler, true);
  }
  if (guacCopyHandler && guacPasteDoc) {
    guacPasteDoc.removeEventListener("copy", guacCopyHandler, true);
  }
  if (guacOutsideClick && guacOutsideDoc) {
    guacOutsideDoc.removeEventListener("mousedown", guacOutsideClick, true);
  }
  if (!guacPasteHandler) {
    guacPasteHandler = onGuacPaste;
  }
  if (!guacCopyHandler) {
    guacCopyHandler = onGuacCopy;
  }
  guacPasteDoc = doc;
  doc.addEventListener("paste", guacPasteHandler, true);
  wrap.removeEventListener("paste", guacPasteHandler);
  wrap.addEventListener("paste", guacPasteHandler);
  doc.addEventListener("copy", guacCopyHandler, true);
  wrap.removeEventListener("copy", guacCopyHandler);
  wrap.addEventListener("copy", guacCopyHandler);
  guacOutsideClick = (ev: MouseEvent) => {
    if (!wrap.contains(ev.target as Node) && ev.target !== guacClipboardEl.value) {
      guacInputActive = false;
    }
  };
  guacOutsideDoc = doc;
  doc.addEventListener("mousedown", guacOutsideClick, true);
  bindSessionClipboardKeys();
}

function observeSessionSize() {
  ro?.disconnect();
  ro = null;
  const RO = sessionWin().ResizeObserver || ResizeObserver;
  if (isSSH()) {
    if (!termEl.value) return;
    ro = new RO(() => scheduleSshFit());
    ro.observe(termEl.value);
    return;
  }
  if (!guacEl.value) return;
  ro = new RO(() => {
    if (!props.visible) return;
    fitGuacDisplay();
    scheduleGuacRemoteResize();
  });
  ro.observe(guacEl.value);
}

function bindVisibility() {
  if (visibilityHandler && visibilityDoc) {
    visibilityDoc.removeEventListener("visibilitychange", visibilityHandler);
  }
  visibilityHandler = () => {
    if (sessionDoc().visibilityState === "visible") {
      sendPing();
      fitAndResize();
      fitGuacDisplay();
    }
  };
  visibilityDoc = sessionDoc();
  visibilityDoc.addEventListener("visibilitychange", visibilityHandler);
}

async function relayout() {
  await nextTick();
  observeSessionSize();
  if (isSSH()) {
    bindSshClipboard();
  } else {
    bindGuacDocEvents();
  }
  bindVisibility();
  bindFullscreen();
  fitAndResize();
  fitGuacDisplay();
  scheduleGuacRemoteResize();
  term?.focus();
  if (!isSSH()) {
    guacEl.value?.focus({ preventScroll: true });
  }
}

function attachGuacInput(displayEl: HTMLElement) {
  const wrap = guacEl.value;
  if (!wrap) return;
  wrap.tabIndex = 0;
  if (!guacFocusHandler) {
    guacFocusHandler = () => armGuacInput();
    wrap.addEventListener("mousedown", guacFocusHandler);
  }
  bindGuacDomMetaShortcuts(wrap);
  if (!guacKeySink) {
    guacKeySink = {
      isActive: () =>
        guacDisplayFocused() && !isEditableTarget(sessionDoc().activeElement),
      keydown: (keysym: number) => {
        if (isLinuxDesktop() && linuxPasteKeyup && isGuacV(keysym)) {
          const held = guacEl.value;
          // Defer so this still works when called from inside press(), which
          // arms key repeat after onkeydown returns.
          if (held) sessionWin().setTimeout(() => releaseGuacKey(held, keysym), 0);
          return true;
        }
        if (isGuacCtrl(keysym)) {
          guacCtrlDown = true;
          guacClient?.sendKeyEvent(1, keysym);
          return;
        }
        if (isGuacMeta(keysym)) {
          // Hold Command locally only. Forwarding it opens the Windows Start menu.
          guacMetaDown = true;
          return;
        }
        if (guacMetaDown) {
          if (isGuacV(keysym)) {
            startGuacPaste(keysym);
            return;
          }
          sendGuacCtrlChord(keysym);
          return;
        }
        if (isGuacC(keysym) && guacCtrlDown) {
          sendGuacCtrlChord(keysym);
          return;
        }
        if (isGuacV(keysym) && guacCtrlDown) {
          if (isLinuxDesktop()) {
            startLinuxGuacPaste(keysym);
            const held = guacEl.value;
            // press() arms key repeat after this handler returns. Focus has moved,
            // so the real keyup never reaches Guacamole and V would repeat.
            if (held) sessionWin().setTimeout(() => releaseGuacKey(held, keysym), 0);
            return true;
          }
          if (!isDesktopShell()) {
            startGuacPaste(keysym);
          }
          return;
        }
        guacClient?.sendKeyEvent(1, keysym);
      },
      keyup: (keysym: number) => {
        if (isGuacCtrl(keysym)) {
          guacCtrlDown = false;
          guacClient?.sendKeyEvent(0, keysym);
          return;
        }
        if (isGuacMeta(keysym)) {
          guacMetaDown = false;
          return;
        }
        if (isGuacV(keysym) && (guacPastePending || guacSwallowPasteKeyup)) {
          guacSwallowPasteKeyup = false;
          return;
        }
        if (isGuacC(keysym) && guacCtrlDown) return;
        if (guacMetaDown) return;
        guacClient?.sendKeyEvent(0, keysym);
      },
    };
    addGuacKeySink(wrap, guacKeySink);
  }
  bindGuacDocEvents();
  if (guacClient) {
    guacClient.onclipboard = (stream: unknown, mimetype: string) => {
      if (!mimetype || !mimetype.startsWith("text/")) return;
      const reader = new Guacamole.StringReader(stream);
      let text = "";
      reader.ontext = (chunk: string) => {
        text += chunk;
      };
      reader.onend = () => {
        if (!text || text.length > CLIPBOARD_MAX) return;
        lastPushedClipboard = text;
        void writeClipboard(sessionWin(), text);
      };
    };
  }
  const mouse = new Guacamole.Mouse(displayEl);
  mouse.onmousedown = mouse.onmouseup = mouse.onmousemove = (mouseState: unknown) => {
    armGuacInput();
    guacClient?.sendMouseState(mouseState as never, true);
  };
  const display = guacClient?.getDisplay();
  if (!display || !isMacDesktop()) return;
  // On the Mac desktop web view the software cursor bitmap is opaque, which
  // draws a black square. Windows and Linux keep Guacamole's cursor.
  display.showCursor(false);
  guacEl.value?.classList.add("guac-mac-cursor");
}

function connectGuac() {
  serverBackOnline.value = false;
  guacProblem.value = "";
  stopStallWatch?.();
  stopStallWatch = null;
  status.value = "Connecting to display…";
  if (!guacEl.value || !sessionAlive) return;
  // Forget the old connection first so that closing it is ignored.
  const previous = guacClient;
  guacClient = null;
  try {
    previous?.disconnect();
  } catch {
    /* ignore */
  }
  guacEl.value.replaceChildren();
  const tunnel = new Guacamole.WebSocketTunnel(`${wsOrigin()}/ws/guac`);
  const client = new Guacamole.Client(tunnel);
  // A replaced connection still reports as it closes.
  const stale = () => !sessionAlive || guacClient !== client;
  const dropped = () => {
    stopStallWatch?.();
    stopStallWatch = null;
    guacProblem.value = "Display disconnected";
  };
  const onGuacError = (e: { message?: string; code?: number }) => {
    if (stale()) return;
    status.value = guacStatusText(e);
    dropped();
  };
  tunnel.onerror = onGuacError;
  guacClient = client;
  const guacDisplay = guacClient.getDisplay();
  const displayEl = guacDisplay.getElement();
  guacEl.value.appendChild(displayEl);
  guacDisplay.onresize = () => fitGuacDisplay();
  guacClient.onerror = onGuacError;
  stopStallWatch = watchDisplayStall(guacDisplay, (stalled) => {
    if (stale()) return;
    guacProblem.value = stalled ? "The picture has stopped updating" : "";
  });
  guacClient.onstatechange = (state: number) => {
    if (stale()) return;
    if (state === 3) {
      status.value = "";
      fitGuacDisplay();
      armGuacInput();
    } else if (state === 5) {
      if (!status.value) status.value = "Display disconnected";
      dropped();
    }
  };
  attachGuacInput(displayEl);
  const { width, height } = guacConnectSize();
  lastGuacRemoteW = width;
  lastGuacRemoteH = height;
  try {
    const q = new URLSearchParams({
      host_id: props.hostId,
      width: String(width),
      height: String(height),
    });
    const tok = sessionToken();
    if (tok) q.set("token", tok);
    guacClient.connect(q.toString());
  } catch (e) {
    status.value = e instanceof Error ? e.message : "Failed to connect";
  }
}

function reconnect() {
  term?.clear();
  term?.focus();
  setConnId(null);
  hostKeyPrompt.value = null;
  status.value = "Connecting…";
  if (isSSH()) connectSsh();
  else connectGuac();
}

function openSearch() {
  showSearch.value = true;
  nextTick(() => searchInput.value?.focus());
}

function runSearch(dir: "next" | "prev") {
  const q = searchQuery.value;
  if (!searchAddon || !q) return;
  if (dir === "next") searchAddon.findNext(q);
  else searchAddon.findPrevious(q);
}

async function syncMacNativeFullscreen() {
  try {
    isFullscreen.value = await desktopWindowIsFullscreen();
    notifyFullscreenChange();
  } catch {
    /* ignore */
  }
}

async function enterFullscreen() {
  if (isFullscreen.value) return;
  await toggleFullscreen();
}

async function exitFullscreen() {
  if (!isFullscreen.value) return;
  await toggleFullscreen();
}

async function toggleFullscreen() {
  const el = sessionPane.value as FullscreenHost | null;
  if (!el) return;
  if (useMacNativeFullscreen()) {
    try {
      isFullscreen.value = await desktopToggleFullscreen();
      notifyFullscreenChange();
      nextTick(() => {
        fitAndResize();
        fitGuacDisplay();
        scheduleGuacRemoteResize();
      });
    } catch {
      /* ignore */
    }
    return;
  }
  const doc = (el.ownerDocument || document) as FullscreenDocument;
  try {
    if (fullscreenElementOf(doc)) {
      if (doc.exitFullscreen) await doc.exitFullscreen();
      else await doc.webkitExitFullscreen?.();
      return;
    }
    if (el.requestFullscreen) await el.requestFullscreen();
    else await el.webkitRequestFullscreen?.();
  } catch {
    /* WKWebView rejects this unless elementFullscreenEnabled is on */
  }
}

function onFullscreenChange() {
  const doc = sessionPane.value?.ownerDocument || document;
  isFullscreen.value = fullscreenElementOf(doc) === sessionPane.value;
  notifyFullscreenChange();
  nextTick(() => {
    fitAndResize();
    fitGuacDisplay();
    scheduleGuacRemoteResize();
  });
}

function bindFullscreen() {
  if (fullscreenHandler && fullscreenDoc) {
    fullscreenDoc.removeEventListener("fullscreenchange", fullscreenHandler);
    fullscreenDoc.removeEventListener("webkitfullscreenchange", fullscreenHandler);
  }
  const prevWin = fullscreenDoc?.defaultView;
  if (prevWin && macFullscreenResize) {
    prevWin.removeEventListener("resize", macFullscreenResize);
    macFullscreenResize = null;
  }
  fullscreenHandler = onFullscreenChange;
  fullscreenDoc = sessionDoc();
  fullscreenDoc.addEventListener("fullscreenchange", fullscreenHandler);
  fullscreenDoc.addEventListener("webkitfullscreenchange", fullscreenHandler);
  if (useMacNativeFullscreen()) {
    const win = sessionWin();
    macFullscreenResize = () => {
      void syncMacNativeFullscreen();
    };
    win.addEventListener("resize", macFullscreenResize);
  }
}

function snapshotSshBuffer(): string {
  if (!term) return "";
  const buffer = term.buffer.active;
  const lines: string[] = [];
  for (let i = 0; i < buffer.length; i++) {
    lines.push(buffer.getLine(i)?.translateToString(true) ?? "");
  }
  while (lines.length && lines[lines.length - 1].trim() === "") {
    lines.pop();
  }
  return lines.join("\r\n");
}

function disposeSshTerminal() {
  cancelTermWriteRaf();
  try {
    term?.dispose();
  } catch {
    /* ignore */
  }
  term = null;
  fit = null;
  searchAddon = null;
}

function createSshTerminal() {
  if (!termEl.value) return;
  term = new Terminal({
    cursorBlink: true,
    scrollback: 1000,
    fontFamily: props.settings?.terminal_font_family || "DM Mono, ui-monospace, monospace",
    fontSize: props.settings?.terminal_font_size || 14,
    theme: terminalTheme(),
  });
  fit = new FitAddon();
  searchAddon = new SearchAddon();
  term.loadAddon(fit);
  term.loadAddon(searchAddon);
  term.loadAddon(
    new WebLinksAddon((_ev, uri) => {
      window.open(uri, "_blank", "noopener,noreferrer");
    }),
  );
  term.open(termEl.value);
  try {
    fit.fit();
  } catch {
    /* ignore */
  }

  term.attachCustomKeyEventHandler((ev) => {
    if (ev.ctrlKey && ev.shiftKey && ev.key.toLowerCase() === "f") {
      if (ev.type === "keydown") {
        ev.preventDefault();
        openSearch();
      }
      return false;
    }
    if ((ev.ctrlKey || ev.metaKey) && ev.shiftKey && ev.key.toLowerCase() === "c") {
      if (ev.type === "keydown" && term?.hasSelection()) {
        void writeClipboard(sessionWin(), term.getSelection());
      }
      return true;
    }
    if ((ev.ctrlKey || ev.metaKey) && !ev.shiftKey && !ev.altKey) {
      const key = ev.key.toLowerCase();
      if (key === "c") {
        if (ev.type === "keydown" && term?.hasSelection()) {
          void writeClipboard(sessionWin(), term.getSelection());
        }
        if (ev.ctrlKey) {
          return true;
        }
        if (ev.type === "keydown") {
          ev.preventDefault();
        }
        return false;
      }
      if (key === "v") {
        if (isLinuxDesktop()) {
          return false;
        }
        if (isDesktopShell()) {
          return true;
        }
        if (ev.type === "keydown") {
          ev.preventDefault();
          void readClipboard(sessionWin())
            .then((text) => {
              if (!text) return;
              pasteSsh(text);
            })
            .catch(() => {
              const fallback = sharedClipboardText() || sshPrimaryText;
              if (fallback) pasteSsh(fallback);
            });
        }
        return false;
      }
      if (key === "c" && ev.metaKey && isMacDesktop()) {
        return true;
      }
    }
    return true;
  });

  term.onSelectionChange(() => {
    const sel = term?.getSelection() || "";
    if (sel) {
      sshPrimaryText = sel;
      rememberClipboard(sel);
    }
  });

  term.onData((data) => {
    if (ws && ws.readyState === WebSocket.OPEN) {
      ws.send(new TextEncoder().encode(data));
    }
    emit("broadcast-data", data);
  });

  term.onResize(() => {
    sendResize();
  });
}

function rebuildSshTerminal() {
  if (!isSSH() || !termEl.value) return;
  flushTermWrite();
  const snapshot = snapshotSshBuffer();
  disposeSshTerminal();
  termEl.value.replaceChildren();
  lastSentCols = 0;
  lastSentRows = 0;
  createSshTerminal();
  if (snapshot && term) {
    term.write(snapshot);
  }
  flushTermWrite();
}

onMounted(async () => {
  await nextTick();
  if (isSSH()) {
    if (!termEl.value) return;
    createSshTerminal();
    observeSessionSize();
    bindSshClipboard();
    connectSsh();
  } else {
    await nextTick();
    connectGuac();
    observeSessionSize();
  }

  bindVisibility();
  bindFullscreen();
});

onUnmounted(() => {
  if (connId.value) emit("session-ended", connId.value);
  sessionAlive = false;
  clearPingInterval();
  clearSshFitTimer();
  cancelTermWriteRaf();
  pendingTermWrite = "";
  if (guacResizeTimer) {
    window.clearTimeout(guacResizeTimer);
    guacResizeTimer = null;
  }
  if (visibilityHandler && visibilityDoc) {
    visibilityDoc.removeEventListener("visibilitychange", visibilityHandler);
    visibilityHandler = null;
    visibilityDoc = null;
  }
  if (fullscreenHandler && fullscreenDoc) {
    fullscreenDoc.removeEventListener("fullscreenchange", fullscreenHandler);
    fullscreenDoc.removeEventListener("webkitfullscreenchange", fullscreenHandler);
    const win = fullscreenDoc.defaultView;
    if (win && macFullscreenResize) {
      win.removeEventListener("resize", macFullscreenResize);
      macFullscreenResize = null;
    }
    fullscreenHandler = null;
    fullscreenDoc = null;
  }
  disposeSshClipboard();
  disposeGuacInput();
  ro?.disconnect();
  ro = null;
  closeSocket();
  disposeSshTerminal();
  stopStallWatch?.();
  stopStallWatch = null;
  try {
    guacClient?.disconnect();
  } catch {
    /* ignore */
  }
  guacClient = null;
  guacEl.value?.replaceChildren();
  termEl.value?.replaceChildren();
});

watch(
  () => props.visible,
  async (v) => {
    if (v) {
      await nextTick();
      fitAndResize();
      fitGuacDisplay();
      scheduleGuacRemoteResize();
      term?.focus();
      sendPing();
    }
  },
);

watch(
  () => props.poppedOut,
  async () => {
    await nextTick();
    if (isSSH()) {
      rebuildSshTerminal();
    }
    await relayout();
  },
);
</script>

<template>
  <div class="flex h-full min-h-0 w-full gap-0" :class="poppedOut ? 'min-h-full' : ''">
    <div ref="sessionPane" class="relative flex h-full min-h-0 min-w-0 flex-1 flex-col bg-surface">
      <div
        v-if="status"
        class="absolute left-3 top-2 z-10 rounded bg-black/70 px-2 py-1 font-mono text-xs text-amber-200"
      >
        {{ status }}
      </div>
      <button
        v-if="isFullscreen"
        type="button"
        class="absolute left-0 top-[calc(50%-0.75rem)] z-30 flex h-6 w-4 items-center justify-center rounded-r bg-black text-slate-300 hover:text-white"
        title="Exit fullscreen"
        @click="toggleFullscreen"
      >
        <Minimize2 class="h-3 w-3" />
      </button>
      <div
        v-if="showSearch && protocol === 'ssh'"
        class="absolute left-3 right-3 top-2 z-20 flex items-center gap-1 rounded border border-slate-700 bg-slate-900/95 p-1"
      >
        <Search class="h-3.5 w-3.5 shrink-0 text-slate-500" />
        <label for="term-find" class="sr-only">Find</label>
        <input
          id="term-find"
          ref="searchInput"
          v-model="searchQuery"
          class="min-w-0 flex-1 bg-transparent px-1 py-0.5 font-mono text-xs text-white outline-none"
          placeholder="Find"
          @keydown.enter.prevent="runSearch($event.shiftKey ? 'prev' : 'next')"
          @keydown.escape.prevent="showSearch = false"
        />
        <button type="button" class="rounded px-1.5 py-0.5 text-[10px] text-slate-400 hover:bg-slate-800" @click="runSearch('prev')">
          Prev
        </button>
        <button type="button" class="rounded px-1.5 py-0.5 text-[10px] text-slate-400 hover:bg-slate-800" @click="runSearch('next')">
          Next
        </button>
        <button type="button" class="rounded p-0.5 text-slate-400 hover:bg-slate-800" @click="showSearch = false">
          <X class="h-3.5 w-3.5" />
        </button>
      </div>
      <div
        v-if="hostKeyPrompt"
        class="absolute inset-0 z-30 flex items-center justify-center bg-black/70 p-4"
      >
        <div class="w-full max-w-md rounded-xl border border-slate-700 bg-surface-raised p-5 shadow-xl">
          <h3 class="text-sm font-semibold text-white">SSH host key</h3>
          <p class="mt-2 text-sm text-slate-300">
            <template v-if="hostKeyPrompt.status === 'mismatch'">
              The host key for {{ hostKeyPrompt.hostname }}:{{ hostKeyPrompt.port }} does not match the stored key.
            </template>
            <template v-else>
              The host key for {{ hostKeyPrompt.hostname }}:{{ hostKeyPrompt.port }} is not in your inventory.
            </template>
          </p>
          <p class="mt-3 font-mono text-xs text-slate-400">
            {{ hostKeyPrompt.key_type }} {{ hostKeyPrompt.fingerprint }}
          </p>
          <p v-if="hostKeyPrompt.previous" class="mt-2 font-mono text-[11px] text-amber-300/90">
            Stored: {{ hostKeyPrompt.previous }}
          </p>
          <div class="mt-5 flex flex-wrap justify-end gap-2">
            <button
              type="button"
              class="rounded-lg px-3 py-1.5 text-sm text-slate-400 hover:bg-slate-800"
              @click="replyHostKey(false, false)"
            >
              Reject
            </button>
            <button
              v-if="hostKeyPrompt.status === 'mismatch'"
              type="button"
              class="rounded-lg bg-amber-600 px-3 py-1.5 text-sm font-medium text-white hover:bg-amber-500"
              @click="replyHostKey(true, true)"
            >
              Replace
            </button>
            <button
              v-if="hostKeyPrompt.status !== 'mismatch'"
              type="button"
              class="rounded-lg bg-accent px-3 py-1.5 text-sm font-medium text-slate-950"
              @click="replyHostKey(true, false)"
            >
              Accept
            </button>
          </div>
        </div>
      </div>
      <div
        v-if="serverBackOnline"
        class="absolute bottom-4 right-4 z-20 flex items-center gap-3 rounded bg-slate-800 px-4 py-3 text-sm shadow-lg border border-slate-700"
      >
        <span class="text-slate-200">Server is back online</span>
        <button
          @click="reconnect"
          class="rounded bg-emerald-600 px-3 py-1.5 font-medium text-white hover:bg-emerald-500 transition-colors"
        >
          Reconnect
        </button>
      </div>
      <div
        v-if="guacProblem"
        role="alert"
        class="absolute bottom-4 right-4 z-20 flex items-center gap-3 rounded bg-slate-800 px-4 py-3 text-sm shadow-lg border border-slate-700"
      >
        <span class="text-slate-200">{{ guacProblem }}</span>
        <button
          type="button"
          @click="reconnect"
          class="rounded bg-emerald-600 px-3 py-1.5 font-medium text-white hover:bg-emerald-500 transition-colors"
        >
          Reconnect
        </button>
      </div>
      <div
        v-if="protocol === 'ssh'"
        ref="termEl"
        class="h-full min-h-[320px] overflow-hidden rounded-lg border border-slate-800 bg-[#070708] p-1"
      />
      <div
        v-else
        class="relative flex h-full min-h-[320px] items-center justify-center overflow-hidden rounded-lg border border-slate-800 bg-black"
      >
        <button
          ref="guacEl"
          type="button"
          aria-label="Remote display"
          class="guac-display flex h-full w-full items-center justify-center overflow-hidden border-0 bg-transparent p-0 outline-none"
          :class="{ 'guac-mac-cursor': isMacDesktop() }"
          @keydown.enter.prevent
          @keydown.space.prevent
        />
        <label for="guac-clipboard" class="sr-only">Clipboard</label>
        <textarea
          id="guac-clipboard"
          ref="guacClipboardEl"
          class="pointer-events-none absolute -left-[10000px] top-0 h-px w-px"
          tabindex="-1"
          aria-hidden="true"
          autocomplete="off"
          readonly
          @paste="onGuacPaste"
          @contextmenu.prevent
        />
      </div>
    </div>
    <template v-if="showSftp && protocol === 'ssh'">
      <div
        v-if="connId"
        class="flex h-full w-80 shrink-0 flex-col border-l border-slate-800"
      >
        <SftpPanel kind="sftp" :conn-id="connId" />
      </div>
      <div
        v-else
        class="flex w-72 shrink-0 items-center justify-center border-l border-slate-800 bg-surface-raised text-xs text-slate-500"
      >
        SFTP unlocks when the shell session is ready.
      </div>
    </template>
    <template v-else-if="showSftp && protocol === 'rdp'">
      <div class="hidden h-full w-80 shrink-0 flex-col border-l border-slate-800 md:flex">
        <SftpPanel kind="shared" :host-id="hostId" />
      </div>
    </template>
  </div>
</template>

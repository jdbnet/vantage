import { isDesktopShell } from "./api";
import { desktopReadClipboard, desktopWriteClipboard } from "./desktopBridge";

const CLIPBOARD_MAX = 1024 * 1024;

let sharedText = "";

export function rememberClipboard(text: string) {
  if (text && text.length <= CLIPBOARD_MAX) {
    sharedText = text;
  }
}

export function sharedClipboardText(): string {
  return sharedText;
}

export function trimClipboardText(text: string): string {
  return text.length <= CLIPBOARD_MAX ? text : text.slice(0, CLIPBOARD_MAX);
}

async function readNativeClipboard(win: Window): Promise<string | null> {
  if (isDesktopShell()) {
    try {
      const text = await desktopReadClipboard();
      if (text) return text;
    } catch {
      /* try web clipboard below */
    }
  }
  try {
    const text = await win.navigator.clipboard?.readText();
    if (text) return text;
  } catch {
    /* ignore */
  }
  return null;
}

async function writeNativeClipboard(win: Window, text: string): Promise<void> {
  if (isDesktopShell()) {
    try {
      await desktopWriteClipboard(text);
      return;
    } catch {
      /* try web clipboard below */
    }
  }
  try {
    await win.navigator.clipboard?.writeText(text);
  } catch {
    /* shared clipboard still holds the text */
  }
}

// readHostClipboard reads the host clipboard and ignores text this app stored
// while copying from the guest. On Linux/Wayland a failed read must not fall
// back to that cache, or a host paste replays the guest clipboard.
export async function readHostClipboard(win: Window): Promise<string> {
  const text = await readNativeClipboard(win);
  if (!text) return "";
  rememberClipboard(text);
  return text;
}

export async function readClipboard(win: Window): Promise<string> {
  const text = await readHostClipboard(win);
  return text || sharedText;
}

export async function writeClipboard(win: Window, text: string): Promise<void> {
  if (!text) return;
  const trimmed = trimClipboardText(text);
  rememberClipboard(trimmed);
  await writeNativeClipboard(win, trimmed);
}

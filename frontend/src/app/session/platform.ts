import { isDesktopShell } from '../core/api';

export function isMacDesktop(): boolean {
  const ua = navigator.userAgent || '';
  if (/Windows|Linux|X11|CrOS/i.test(ua)) return false;
  return isDesktopShell() && /Macintosh|Mac OS X/i.test(ua);
}

export function isLinuxDesktop(): boolean {
  if (!isDesktopShell()) return false;
  return /Linux|X11/i.test(navigator.userAgent || '');
}

export function isXtermHelper(el: EventTarget | null): boolean {
  return el instanceof Element && el.classList.contains('xterm-helper-textarea');
}

/** Elements may live in a popout window, so this checks tag names rather than
 *  `instanceof`, which differs between windows. */
export function isEditableTarget(el: EventTarget | null): boolean {
  const node = el as HTMLElement | null;
  if (!node?.tagName) return false;
  const tag = node.tagName;
  return tag === 'INPUT' || tag === 'TEXTAREA' || tag === 'SELECT' || node.isContentEditable;
}

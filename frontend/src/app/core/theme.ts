import { Injectable, signal } from '@angular/core';
import { contrast } from './color';

export const DEFAULT_ACCENT = '#1ebe8a';

export function normalizeAccent(hex: string | undefined | null): string {
  const m = (hex || '').trim().match(/^#?([0-9a-fA-F]{6})$/);
  return m ? `#${m[1].toLowerCase()}` : DEFAULT_ACCENT;
}

/** Black or white, whichever reads better on the given colour. */
export function foregroundFor(hex: string): string {
  return contrast(hex, '#0a0a0a') > contrast(hex, '#ffffff') ? '#0a0a0a' : '#ffffff';
}

export function applyAccent(hex: string | undefined | null, doc: Document = document) {
  const accent = normalizeAccent(hex);
  const style = doc.documentElement.style;
  for (const name of ['--primary', '--ring', '--sidebar-primary', '--sidebar-ring']) {
    style.setProperty(name, accent);
  }
  const fg = foregroundFor(accent);
  style.setProperty('--primary-foreground', fg);
  style.setProperty('--sidebar-primary-foreground', fg);
}

const THEME_KEY = 'vantage-theme';

/** Dark unless the user picks light. */
@Injectable({ providedIn: 'root' })
export class Theme {
  readonly dark = signal(localStorage.getItem(THEME_KEY) !== 'light');

  constructor() {
    this.apply();
  }

  toggle(): void {
    this.dark.update((dark) => !dark);
    localStorage.setItem(THEME_KEY, this.dark() ? 'dark' : 'light');
    this.apply();
  }

  private apply(): void {
    document.documentElement.classList.toggle('dark', this.dark());
  }
}

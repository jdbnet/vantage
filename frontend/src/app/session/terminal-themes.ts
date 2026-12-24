import type { ITheme } from '@xterm/xterm';

export const TERMINAL_THEMES: Record<string, ITheme> = {
  default: {
    background: '#09090b',
    foreground: '#e6edf3',
    cursor: '#1ebe8a',
    selectionBackground: 'rgba(30, 190, 138, 0.3)',
  },
  light: {
    background: '#f6f8fa',
    foreground: '#1f2328',
    cursor: '#0f7a58',
    selectionBackground: 'rgba(30, 190, 138, 0.3)',
  },
  solarized: {
    background: '#002b36',
    foreground: '#839496',
    cursor: '#268bd2',
    selectionBackground: 'rgba(38, 139, 210, 0.3)',
  },
};

export function terminalTheme(name: string | undefined): ITheme {
  return TERMINAL_THEMES[name || 'default'] ?? TERMINAL_THEMES['default'];
}

/** Terminal fonts: the one Vantage ships, and whichever of the usual ones this device has. */

export const BUILT_IN_FONT = 'JetBrains Mono';
export const SYSTEM_FONT = 'ui-monospace';
export const DEFAULT_FONT_STACK = `${BUILT_IN_FONT}, ui-monospace, monospace`;

export const FONT_SIZES: readonly number[] = Array.from({ length: 15 }, (_, i) => i + 10);

const CANDIDATES = [
  'Adwaita Mono',
  'Bitstream Vera Sans Mono',
  'Cascadia Code',
  'Cascadia Mono',
  'CaskaydiaCove Nerd Font',
  'Consolas',
  'Courier New',
  'DejaVu Sans Mono',
  'DM Mono',
  'FantasqueSansM Nerd Font Mono',
  'Fira Code',
  'Fira Mono',
  'FiraCode Nerd Font',
  'Hack',
  'Hack Nerd Font',
  'IBM Plex Mono',
  'Inconsolata',
  'Iosevka',
  'JetBrainsMono Nerd Font',
  'JetBrainsMono Nerd Font Mono',
  'Liberation Mono',
  'Menlo',
  'MesloLGS Nerd Font Mono',
  'MesloLGS NF',
  'Monaco',
  'Nimbus Mono PS',
  'Noto Sans Mono',
  'Roboto Mono',
  'SF Mono',
  'Source Code Pro',
  'Ubuntu Mono',
  'Victor Mono',
];

/** The first family of a CSS font list, without quotes. */
export function primaryFont(stack: string): string {
  return stack
    .split(',')[0]
    .trim()
    .replace(/^["']|["']$/g, '');
}

export function fontStack(name: string): string {
  if (name === SYSTEM_FONT) return 'ui-monospace, monospace';
  return `${name}, ui-monospace, monospace`;
}

/**
 * A font is here if asking for it changes the width of some text. It is tried
 * against two fallbacks, so that one which happens to match either still shows.
 */
export function installedFonts(): string[] {
  const context = document.createElement('canvas').getContext('2d');
  if (!context) return [];
  const width = (family: string) => {
    context.font = `72px ${family}`;
    return context.measureText('mmmmmmmmmmlli0O@#').width;
  };
  return CANDIDATES.filter((name) =>
    ['serif', 'sans-serif'].some((base) => width(`"${name}", ${base}`) !== width(base)),
  );
}

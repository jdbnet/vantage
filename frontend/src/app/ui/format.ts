import type { SftpEntry } from '../core/api';

export function isDir(mode: number): boolean {
  return (mode & 0o170000) === 0o040000;
}

export function fmtSize(n: number): string {
  if (n < 1024) return `${n} B`;
  if (n < 1024 ** 2) return `${(n / 1024).toFixed(1)} KB`;
  if (n < 1024 ** 3) return `${(n / 1024 ** 2).toFixed(1)} MB`;
  return `${(n / 1024 ** 3).toFixed(2)} GB`;
}

export function fmtDateTime(value: string | null | undefined, empty = '—'): string {
  if (!value) return empty;
  const d = new Date(value);
  return Number.isNaN(d.getTime()) ? value : d.toLocaleString();
}

export function fmtDuration(seconds: number): string {
  const s = Math.max(0, Math.floor(seconds));
  const h = Math.floor(s / 3600);
  const m = Math.floor((s % 3600) / 60);
  if (h > 0) return `${h}h ${m}m ${s % 60}s`;
  if (m > 0) return `${m}m ${s % 60}s`;
  return `${s}s`;
}

export function sortEntries(
  list: SftpEntry[],
  key: 'name' | 'size' | 'mtime' = 'name',
  dir: 1 | -1 = 1,
): SftpEntry[] {
  return [...list].sort((a, b) => {
    const ad = isDir(a.st_mode);
    const bd = isDir(b.st_mode);
    if (ad !== bd) return ad ? -1 : 1;
    let cmp = 0;
    if (key === 'size') cmp = a.st_size - b.st_size;
    else if (key === 'mtime') cmp = a.st_mtime - b.st_mtime;
    else cmp = a.filename.localeCompare(b.filename, undefined, { sensitivity: 'base', numeric: true });
    return cmp * dir;
  });
}

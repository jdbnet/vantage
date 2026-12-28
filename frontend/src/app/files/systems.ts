import { api, type FileTransfer } from '../core/api';
import { fmtDuration, fmtSize } from '../ui/format';

export type SystemKind = 'local' | 'sftp' | 'remote';

/** A place files can be listed: this node, an open SSH session or a saved remote. */
export interface FileSystemRef {
  id: string;
  kind: SystemKind;
  connId: string;
  label: string;
}

export function listOn(sys: FileSystemRef, path: string) {
  if (sys.kind === 'local') return api.localList(path);
  if (sys.kind === 'remote') return api.remoteList(sys.connId, path);
  return api.sftpList(sys.connId, path);
}

export function mkdirOn(sys: FileSystemRef, path: string) {
  if (sys.kind === 'local') return api.localMkdir(path);
  if (sys.kind === 'remote') return api.remoteMkdir(sys.connId, path);
  return api.sftpMkdir(sys.connId, path);
}

export function uploadOn(sys: FileSystemRef, folder: string, file: File, progress: (loaded: number, total: number) => void) {
  if (sys.kind === 'local') return api.localUpload(folder, file, progress);
  if (sys.kind === 'remote') return api.remoteUpload(sys.connId, folder, file, progress);
  return api.sftpUpload(sys.connId, folder, file, progress);
}

export function renameOn(sys: FileSystemRef, from: string, to: string) {
  if (sys.kind === 'local') return api.localRename(from, to);
  if (sys.kind === 'remote') return api.remoteRename(sys.connId, from, to);
  return api.sftpRename(sys.connId, from, to);
}

export function removeOn(sys: FileSystemRef, path: string) {
  if (sys.kind === 'local') return api.localRemove(path);
  if (sys.kind === 'remote') return api.remoteRemove(sys.connId, path);
  return api.sftpRemove(sys.connId, path, true);
}

export function downloadUrlOn(sys: FileSystemRef, path: string): string {
  if (sys.kind === 'local') return api.localDownloadUrl(path);
  if (sys.kind === 'remote') return api.remoteStreamUrl(sys.connId, path);
  return api.sftpDownloadUrl(sys.connId, path);
}

export function streamUrlOn(sys: FileSystemRef, path: string): string {
  if (sys.kind === 'local') return api.localStreamUrl(path);
  if (sys.kind === 'remote') return api.remoteStreamUrl(sys.connId, path);
  return api.sftpStreamUrl(sys.connId, path);
}

export function joinFile(sys: FileSystemRef, base: string, name: string): string {
  const windows = sys.kind === 'local' && base.includes('\\');
  if (!base || base === '/') return `/${name}`;
  const sep = windows ? '\\' : '/';
  return `${base.replace(/[/\\]$/, '')}${sep}${name}`;
}

export function crumbsFor(sys: FileSystemRef, path: string): { label: string; path: string }[] {
  if (!path) return [{ label: '/', path: '/' }];
  const windows = sys.kind === 'local' && /^[A-Za-z]:[\\/]/.test(path);
  const sep = windows ? '\\' : '/';
  const out: { label: string; path: string }[] = windows ? [] : [{ label: '/', path: '/' }];
  let acc = '';
  for (const part of path.split(/[/\\]/).filter(Boolean)) {
    if (windows && !acc) acc = `${part}\\`;
    else if (!acc) acc = `${sep}${part}`;
    else acc = `${acc.replace(/[/\\]$/, '')}${sep}${part}`;
    out.push({ label: out.length === 0 ? acc : part, path: acc });
  }
  return out;
}

export function isActive(t: FileTransfer): boolean {
  return t.state === 'running' || t.state === 'waiting';
}

export function transferLabel(t: FileTransfer): string {
  const amount = t.total > 0 ? `${fmtSize(t.bytes)} of ${fmtSize(t.total)}` : fmtSize(t.bytes);
  if (t.state === 'error' || t.state === 'failed') return `Failed: ${t.error || amount}`;
  if (t.state !== 'running' || t.bytes <= 0 || !t.total || !t.started) return `${t.state} · ${amount}`;
  const elapsed = (Date.now() - Date.parse(t.started)) / 1000;
  if (!Number.isFinite(elapsed) || elapsed < 0.4) return `${t.state} · ${amount}`;
  const left = (t.total - t.bytes) / (t.bytes / elapsed);
  return Number.isFinite(left) && left >= 0 ? `${amount} · ${fmtDuration(left)} left` : amount;
}

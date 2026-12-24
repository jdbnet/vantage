import { api } from '../core/api';

export interface UploadItem {
  id: number;
  name: string;
  percent: number;
}

/** A file system the side panel can browse. */
export interface PanelSource {
  list(path: string): ReturnType<typeof api.sftpList>;
  mkdir(path: string): Promise<void>;
  rename(from: string, to: string): Promise<void>;
  remove(path: string): Promise<void>;
  upload(path: string, file: File, progress: (loaded: number, total: number) => void): Promise<void>;
  downloadUrl(path: string): string;
}

export function sftpSource(connId: string): PanelSource {
  return {
    list: (path) => api.sftpList(connId, path),
    mkdir: (path) => api.sftpMkdir(connId, path),
    rename: (from, to) => api.sftpRename(connId, from, to),
    remove: (path) => api.sftpRemove(connId, path, true),
    upload: (path, file, progress) => api.sftpUpload(connId, path, file, progress),
    downloadUrl: (path) => api.sftpDownloadUrl(connId, path),
  };
}

export function sharedSource(hostId: string): PanelSource {
  return {
    list: (path) => api.sharedList(hostId, path),
    mkdir: (path) => api.sharedMkdir(hostId, path),
    rename: (from, to) => api.sharedRename(hostId, from, to),
    remove: (path) => api.sharedRemove(hostId, path, true),
    upload: (path, file, progress) => api.sharedUpload(hostId, path, file, progress),
    downloadUrl: (path) => api.sharedDownloadUrl(hostId, path),
  };
}

export function joinPath(base: string, name: string): string {
  return !base || base === '/' ? `/${name}` : `${base.replace(/\/$/, '')}/${name}`;
}

export function parentPath(path: string): string {
  const parts = path.replace(/\/$/, '').split('/');
  parts.pop();
  return parts.join('/') || '/';
}

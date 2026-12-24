import type { SyncStatus } from '../core/api';

export interface SyncView {
  tone: 'ok' | 'busy' | 'error';
  label: string;
  detail: string;
}

/** Null when this node does not sync with a server. */
export function syncView(s: SyncStatus | null): SyncView | null {
  if (!s?.enabled || !s.configured) return null;
  if (s.vault_locked) return { tone: 'busy', label: 'Sync waiting', detail: 'The vault is locked.' };
  const failing =
    Boolean(s.last_error) &&
    Boolean(s.last_error_at) &&
    (!s.last_success_at || s.last_error_at! > s.last_success_at);
  if (failing) return { tone: 'error', label: 'Sync error', detail: s.last_error };
  if (s.connected) return { tone: 'ok', label: 'Synced', detail: 'Connected to the sync server.' };
  return { tone: 'busy', label: 'Syncing', detail: 'Contacting the sync server.' };
}

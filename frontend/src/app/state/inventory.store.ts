import { Injectable, computed, inject, signal } from '@angular/core';
import { toast } from '@spartan-ng/brain/sonner';
import {
  api,
  type FolderRow,
  type HostRow,
  type IdentityRow,
  type SnippetRow,
  type SyncStatus,
} from '../core/api';
import { errorMessage } from '../ui/errors';
import { AppStore } from './app.store';

export type HostSort = 'name' | 'last_connected';
export type Reachability = 'up' | 'down' | 'unknown';

const SORT_KEY = 'vantage_host_sort';
const PINNED_KEY = 'vantage_pinned_hosts';
const EXPANDED_KEY = 'vantage_expanded_folders';
const PING_CHUNK = 8;

function readStorage(key: string): string | null {
  try {
    return localStorage.getItem(key);
  } catch {
    return null;
  }
}

function writeStorage(key: string, value: string): void {
  try {
    localStorage.setItem(key, value);
  } catch {
    /* storage may be unavailable */
  }
}

function readIds(key: string): string[] {
  try {
    const value: unknown = JSON.parse(readStorage(key) ?? '[]');
    return Array.isArray(value) ? value.filter((v) => typeof v === 'string') : [];
  } catch {
    return [];
  }
}

function byLastConnected(a: HostRow, b: HostRow): number {
  return (Date.parse(b.last_connected_at ?? '') || 0) - (Date.parse(a.last_connected_at ?? '') || 0);
}

/** `tag:name` matches a tag exactly; anything else matches the name, address or a tag. */
export function matchesHost(host: HostRow, query: string): boolean {
  const needle = query.trim().toLowerCase();
  if (needle.startsWith('tag:')) {
    const tag = needle.slice(4);
    return (host.tags ?? []).some((t) => t.toLowerCase() === tag);
  }
  return [host.label, host.hostname, host.protocol, host.ssh_username ?? '', ...(host.tags ?? [])].some((v) =>
    v.toLowerCase().includes(needle),
  );
}

/** Hosts, folders, identities and snippets, and keeping them current. */
@Injectable({ providedIn: 'root' })
export class InventoryStore {
  private readonly app = inject(AppStore);

  readonly hosts = signal<HostRow[]>([]);
  readonly folders = signal<FolderRow[]>([]);
  readonly identities = signal<IdentityRow[]>([]);
  readonly tags = signal<string[]>([]);
  readonly snippets = signal<SnippetRow[]>([]);
  readonly loading = signal(true);
  readonly error = signal('');

  /** The folder whose page is on screen, or null for the overview. */
  readonly folderId = signal<string | null>(null);
  /** What is typed in the sidebar search box. */
  readonly query = signal('');
  readonly expandedIds = signal<string[]>(readIds(EXPANDED_KEY));

  readonly sort = signal<HostSort>(readStorage(SORT_KEY) === 'last_connected' ? 'last_connected' : 'name');
  readonly pinnedIds = signal<string[]>(readIds(PINNED_KEY));

  /** Changes when a connection starts or ends. */
  readonly activity = signal('');

  readonly syncStatus = signal<SyncStatus | null>(null);
  private readonly reach = signal<Record<string, { up: boolean; viaJump: boolean; ms: number | null }>>({});

  /** Folders by parent. One whose parent is gone counts as top level. */
  readonly childFolders = computed(() => {
    const known = new Set(this.folders().map((f) => f.id));
    const out = new Map<string | null, FolderRow[]>();
    for (const folder of [...this.folders()].sort((a, b) => a.label.localeCompare(b.label))) {
      const parent = folder.parent_id && known.has(folder.parent_id) ? folder.parent_id : null;
      out.set(parent, [...(out.get(parent) ?? []), folder]);
    }
    return out;
  });

  readonly folderHosts = computed(() => {
    const known = new Set(this.folders().map((f) => f.id));
    const out = new Map<string | null, HostRow[]>();
    for (const host of [...this.hosts()].sort((a, b) => a.label.localeCompare(b.label))) {
      const folder = host.folder_id && known.has(host.folder_id) ? host.folder_id : null;
      out.set(folder, [...(out.get(folder) ?? []), host]);
    }
    return out;
  });

  readonly searching = computed(() => this.query().trim() !== '');
  readonly matches = computed(() =>
    this.hosts()
      .filter((h) => matchesHost(h, this.query()))
      .sort((a, b) => a.label.localeCompare(b.label)),
  );

  readonly pinnedHosts = computed(() => {
    const ids = new Set(this.pinnedIds());
    return this.hosts()
      .filter((h) => ids.has(h.id))
      .sort((a, b) => a.label.localeCompare(b.label));
  });

  readonly recentHosts = computed(() =>
    this.hosts()
      .filter((h) => h.last_connected_at)
      .sort(byLastConnected)
      .slice(0, 6),
  );

  readonly folderPaths = computed(() => {
    const byId = new Map(this.folders().map((f) => [f.id, f]));
    const paths = new Map<string, string>();
    for (const folder of this.folders()) {
      const parts: string[] = [];
      const seen = new Set<string>();
      let current: FolderRow | undefined = folder;
      while (current && !seen.has(current.id)) {
        seen.add(current.id);
        parts.unshift(current.label);
        current = current.parent_id ? byId.get(current.parent_id) : undefined;
      }
      paths.set(folder.id, parts.join(' / '));
    }
    return paths;
  });

  /** How many views are showing every host, not just the ones in the sidebar. */
  private watchers = 0;
  private timers: number[] = [];
  private head = -1;
  private refreshSeq = 0;
  private pingSeq = 0;
  private pingAbort: AbortController | null = null;

  folderPath(id: string | null): string {
    return id === null ? 'Top level' : (this.folderPaths().get(id) ?? 'Top level');
  }

  /** A folder's ancestors followed by the folder itself. */
  ancestors(id: string | null): FolderRow[] {
    const byId = new Map(this.folders().map((f) => [f.id, f]));
    const out: FolderRow[] = [];
    let current = id ? byId.get(id) : undefined;
    while (current && !out.includes(current)) {
      out.unshift(current);
      current = current.parent_id ? byId.get(current.parent_id) : undefined;
    }
    return out;
  }

  /** Every host in a folder and the folders under it. */
  subtreeHosts(id: string): HostRow[] {
    const out: HostRow[] = [];
    const seen = new Set<string>();
    const walk = (folder: string) => {
      if (seen.has(folder)) return;
      seen.add(folder);
      out.push(...(this.folderHosts().get(folder) ?? []));
      for (const child of this.childFolders().get(folder) ?? []) walk(child.id);
    };
    walk(id);
    return out;
  }

  /** Connect time in milliseconds, unknown through a jump host. */
  latency(hostId: string): number | null {
    const r = this.reach()[hostId];
    return r?.up && !r.viaJump ? r.ms : null;
  }

  reachability(hostId: string): Reachability {
    const r = this.reach()[hostId];
    return r ? (r.up ? 'up' : 'down') : 'unknown';
  }

  reachabilityLabel(hostId: string): string {
    const r = this.reach()[hostId];
    if (!r) return 'Checking';
    if (r.up) return r.viaJump ? 'Up, via jump host' : 'Up';
    return r.viaJump ? 'Jump host down' : 'Down';
  }

  start(): void {
    this.stop();
    void this.refresh();
    const every = (ms: number, run: () => unknown) =>
      this.timers.push(window.setInterval(() => document.visibilityState === 'visible' && void run(), ms));
    every(2500, () => this.pollHead());
    every(30_000, () => this.ping());
    every(3000, () => this.pollSync());
  }

  /** Stops polling and forgets everything, on sign-out or a vault switch. */
  stop(): void {
    for (const t of this.timers) window.clearInterval(t);
    this.timers = [];
    this.refreshSeq++;
    this.pingSeq++;
    this.pingAbort?.abort();
    this.head = -1;
    this.activity.set('');
    this.hosts.set([]);
    this.folders.set([]);
    this.identities.set([]);
    this.tags.set([]);
    this.snippets.set([]);
    this.folderId.set(null);
    this.query.set('');
    this.syncStatus.set(null);
    this.reach.set({});
    this.error.set('');
    this.loading.set(true);
  }

  async refresh(): Promise<void> {
    const seq = ++this.refreshSeq;
    try {
      // Read the head first, so a change made while loading is picked up next time.
      const { head, activity } = await api.inventoryHead();
      const [identities, hosts, folders, tags, snippets] = await Promise.all([
        api.listIdentities(),
        api.listHosts(),
        api.listFoldersFlat(),
        api.listTags(),
        api.listSnippets(),
        this.app.refreshSettings(),
      ]);
      if (seq !== this.refreshSeq) return;
      this.head = head;
      this.activity.set(activity);
      this.identities.set(identities ?? []);
      this.hosts.set(hosts ?? []);
      this.folders.set(folders ?? []);
      this.tags.set(tags ?? []);
      this.snippets.set(snippets ?? []);
      // The folder being viewed may have been removed by another replica.
      const current = this.folderId();
      if (current !== null && !(folders ?? []).some((f) => f.id === current)) this.folderId.set(null);
      this.error.set('');
      void this.ping();
      void this.pollSync();
    } catch (e) {
      if (seq !== this.refreshSeq) return;
      this.head = -1; // so that the next poll tries again
      this.error.set(errorMessage(e, 'Failed to load data'));
    } finally {
      if (seq === this.refreshSeq) this.loading.set(false);
    }
  }

  /** Puts a folder's page on screen and reveals it in the sidebar. */
  openFolder(id: string | null): void {
    this.folderId.set(id);
    if (id === null) return;
    this.setExpanded([...this.expandedIds(), ...this.ancestors(id).map((f) => f.id)]);
  }

  toggleExpanded(id: string): void {
    const open = this.expandedIds();
    this.setExpanded(open.includes(id) ? open.filter((i) => i !== id) : [...open, id]);
  }

  private setExpanded(ids: string[]): void {
    this.expandedIds.set([...new Set(ids)]);
    writeStorage(EXPANDED_KEY, JSON.stringify(this.expandedIds()));
    void this.ping();
  }

  setSort(sort: HostSort): void {
    this.sort.set(sort);
    writeStorage(SORT_KEY, sort);
  }

  togglePinned(id: string): void {
    this.pinnedIds.update((ids) => (ids.includes(id) ? ids.filter((i) => i !== id) : [...ids, id]));
    writeStorage(PINNED_KEY, JSON.stringify(this.pinnedIds()));
  }

  watchAll(watch: boolean): void {
    this.watchers += watch ? 1 : -1;
    if (watch) void this.ping();
  }

  private async pollHead(): Promise<void> {
    try {
      const { head, activity } = await api.inventoryHead();
      if (head === this.head && activity === this.activity()) return;
      this.head = head;
      this.activity.set(activity);
      await this.refresh();
    } catch {
      /* the next tick tries again */
    }
  }

  /** Checks the hosts on screen, a few at a time. */
  private async ping(): Promise<void> {
    const visible = this.watchers
      ? this.hosts()
      : [
          ...this.pinnedHosts(),
          ...[null, ...this.expandedIds()].flatMap((f) => this.folderHosts().get(f) ?? []),
        ];
    const ids = [...new Set(visible.map((h) => h.id))];
    if (!ids.length) return;
    const seq = ++this.pingSeq;
    this.pingAbort?.abort();
    this.pingAbort = new AbortController();
    try {
      for (let i = 0; i < ids.length; i += PING_CHUNK) {
        const chunk = ids.slice(i, i + PING_CHUNK);
        const { up, via_jump, latency_ms } = await api.pingHosts(chunk, this.pingAbort.signal);
        if (seq !== this.pingSeq) return;
        this.reach.update((all) => {
          const next = { ...all };
          for (const id of chunk) next[id] = { up: up[id] === true, viaJump: via_jump?.[id] === true, ms: latency_ms?.[id] ?? null };
          return next;
        });
      }
    } catch {
      /* aborted or failed; keep the last known state */
    }
  }

  async pollSync(): Promise<void> {
    if (!this.app.desktop()) return;
    try {
      this.syncStatus.set(await api.syncStatus());
    } catch {
      /* shown as stale until the next poll */
    }
  }

  async resync(): Promise<void> {
    try {
      await api.syncResync();
      toast.success('Resync started');
      await this.pollSync();
    } catch (e) {
      toast.error(errorMessage(e, 'Resync failed'));
    }
  }
}

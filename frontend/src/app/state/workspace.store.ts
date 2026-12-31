import { Injectable, computed, inject, signal } from '@angular/core';
import { HlmSidebarService } from '@spartan-ng/helm/sidebar';
import { toast } from '@spartan-ng/brain/sonner';
import { api, type HostProtocol, type HostRow, type IdentityRow, type SnippetRow } from '../core/api';
import { desktopPopoutSupported } from '../core/desktopBridge';
import { openPopout, type PopoutHandle } from '../core/popout';
import { AppStore } from './app.store';

export interface Tab {
  id: string;
  hostId: string;
  protocol: HostProtocol;
  label: string;
  /** A quick connection, which is not saved. */
  ephemeral: boolean;
}

/** What a session view offers the rest of the app. */
export interface SessionHandle {
  send(data: string): void;
  reconnect(): void;
  relayout(): void;
  toggleFullscreen(): Promise<void>;
  sendFiles(files: File[]): void;
}

export type DialogRequest =
  | { type: 'host'; host?: HostRow; copyOf?: HostRow }
  | { type: 'quick' }
  | { type: 'identities' }
  | { type: 'identity'; identity?: IdentityRow }
  | { type: 'snippets' }
  | { type: 'snippet'; snippet?: SnippetRow }
  | { type: 'settings' }
  | { type: 'api-keys' }
  | { type: 'audit' }
  | { type: 'tunnels'; tabId: string }
  | { type: 'ai-settings' }
  | { type: 'ai-activity' };

export type OpenDialog = DialogRequest & { key: number };

/** Open tabs, how they are arranged, and the dialogs on top of them. */
@Injectable({ providedIn: 'root' })
export class WorkspaceStore {
  private readonly app = inject(AppStore);
  private readonly sidebar = inject(HlmSidebarService);

  readonly tabs = signal<Tab[]>([]);
  /** Tab ids shown side by side, at most two. */
  readonly panes = signal<string[]>([]);
  /** The pane that keyboard shortcuts and snippets act on. */
  readonly focusedPane = signal<string | null>(null);
  readonly popouts = signal<Record<string, PopoutHandle>>({});
  readonly popoutSupported = signal(false);
  readonly broadcast = signal(false);
  readonly fullscreenTabs = signal<Record<string, boolean>>({});
  /** Connected SSH sessions by tab id, for SFTP and the file manager. */
  private readonly connections = signal<Record<string, string>>({});

  readonly view = signal<'home' | 'sessions' | 'files'>('sessions');
  readonly filesPanelOpen = signal(false);
  readonly aiPanelOpen = signal(false);
  /** Tabs whose assistant is waiting for an approval. */
  readonly aiWaiting = signal<Record<string, boolean>>({});
  readonly paletteOpen = signal(false);
  readonly dialogs = signal<OpenDialog[]>([]);

  private readonly handles = new Map<string, SessionHandle>();
  private dialogKey = 0;

  readonly activeTab = computed(() => {
    const panes = this.panes();
    const focused = this.focusedPane();
    const id = focused && panes.includes(focused) ? focused : panes[0];
    return this.tabs().find((t) => t.id === id) ?? null;
  });

  readonly fullscreen = computed(() => this.panes().some((id) => this.fullscreenTabs()[id]));

  readonly sshSessions = computed(() =>
    this.tabs().flatMap((t) => {
      const connId = this.connections()[t.id];
      return t.protocol === 'ssh' && connId ? [{ tabId: t.id, connId, label: t.label }] : [];
    }),
  );

  /** The side panel the active tab offers, if any. */
  readonly filesPanelLabel = computed(() => {
    const tab = this.activeTab();
    if (!tab) return null;
    if (tab.protocol === 'ssh') return 'SFTP';
    return tab.protocol === 'rdp' && !tab.ephemeral ? 'Shared files' : null;
  });

  /** The side panels share one place, so opening one closes the other. */
  toggleFilesPanel(): void {
    this.filesPanelOpen.update((open) => !open);
    if (this.filesPanelOpen()) this.aiPanelOpen.set(false);
  }

  toggleAiPanel(): void {
    this.aiPanelOpen.update((open) => !open);
    if (this.aiPanelOpen()) this.filesPanelOpen.set(false);
  }

  /** The tab tunnels can be added to: a connected SSH session in the desktop app. */
  readonly tunnelTab = computed(() => {
    const tab = this.activeTab();
    if (!this.app.desktop() || tab?.protocol !== 'ssh') return null;
    return this.connections()[tab.id] ? tab.id : null;
  });

  constructor() {
    void desktopPopoutSupported().then((ok) => this.popoutSupported.set(ok));
  }

  register(tabId: string, handle: SessionHandle): void {
    this.handles.set(tabId, handle);
  }

  unregister(tabId: string): void {
    this.handles.delete(tabId);
    this.setConnection(tabId, null);
  }

  handle(tabId: string | undefined): SessionHandle | undefined {
    return tabId ? this.handles.get(tabId) : undefined;
  }

  setConnection(tabId: string, connId: string | null): void {
    const previous = this.connections()[tabId];
    if (previous === (connId ?? undefined)) return;
    if (previous) void api.cancelSessionTransfers(previous).catch(() => {});
    this.connections.update((all) => {
      const next = { ...all };
      if (connId) next[tabId] = connId;
      else delete next[tabId];
      return next;
    });
  }

  connection(tabId: string): string | null {
    return this.connections()[tabId] ?? null;
  }

  /** Shows the overview, or the open folder, in place of sessions or files. */
  showHome(): void {
    this.view.set('home');
    this.sidebar.setOpenMobile(false);
  }

  openHost(host: HostRow): void {
    this.addTab({ hostId: host.id, protocol: host.protocol || 'ssh', label: host.label, ephemeral: false });
  }

  addTab(tab: Omit<Tab, 'id'>): void {
    const id = crypto.randomUUID();
    this.tabs.update((tabs) => [...tabs, { ...tab, id }]);
    this.show(id);
    this.view.set('sessions');
    this.sidebar.setOpenMobile(false);
  }

  show(id: string): void {
    if (this.popouts()[id]) {
      this.popouts()[id].win.focus();
      return;
    }
    if (!this.panes().includes(id)) this.panes.set([id]);
    this.focusedPane.set(id);
  }

  split(id: string): void {
    if (this.popouts()[id] || this.panes().includes(id)) return;
    this.panes.update((panes) => (panes.length ? [panes[0], id] : [id]));
    this.focusedPane.set(id);
  }

  unsplit(): void {
    const tab = this.activeTab();
    if (tab) this.panes.set([tab.id]);
    this.broadcast.set(false);
  }

  move(id: string, toIndex: number): void {
    this.tabs.update((tabs) => {
      const from = tabs.findIndex((t) => t.id === id);
      if (from < 0 || toIndex < 0 || toIndex >= tabs.length) return tabs;
      const next = [...tabs];
      next.splice(toIndex, 0, ...next.splice(from, 1));
      return next;
    });
  }

  close(id: string): void {
    const tab = this.tabs().find((t) => t.id === id);
    if (!tab) return;
    const index = this.tabs().indexOf(tab);
    this.closePopout(id);
    this.tabs.update((tabs) => tabs.filter((t) => t.id !== id));
    this.panes.update((panes) => panes.filter((p) => p !== id));
    this.fullscreenTabs.update((all) => ({ ...all, [id]: false }));
    if (!this.panes().length) {
      const neighbours = this.tabs().filter((t) => !this.popouts()[t.id]);
      const next = neighbours[Math.min(index, neighbours.length - 1)];
      if (next) this.panes.set([next.id]);
    }
    if (this.panes().length < 2) this.broadcast.set(false);
    if (tab.ephemeral && tab.hostId.startsWith('q-')) void api.forgetQuick(tab.hostId).catch(() => {});
  }

  closeHostTabs(hostId: string): void {
    for (const tab of this.tabs().filter((t) => t.hostId === hostId)) this.close(tab.id);
  }

  /** Copies typed input from one terminal to the other visible ones. */
  broadcastFrom(sourceId: string, data: string): void {
    if (!this.broadcast()) return;
    for (const id of this.panes()) {
      if (id !== sourceId) this.handles.get(id)?.send(data);
    }
  }

  runSnippet(command: string): void {
    const targets = this.broadcast() ? this.panes() : [this.activeTab()?.id];
    let sent = false;
    for (const id of targets) {
      const handle = this.handle(id);
      if (handle) {
        handle.send(command + '\r');
        sent = true;
      }
    }
    if (!sent) toast.info('Open a session first');
  }

  popOut(id: string): void {
    if (!this.app.desktop() || !this.popoutSupported() || this.popouts()[id]) return;
    const tab = this.tabs().find((t) => t.id === id);
    if (!tab) return;
    const handle = openPopout({
      name: 'vantage-popout-' + id,
      title: 'Vantage - ' + tab.label,
      onClose: () => this.dock(id, false),
    });
    if (!handle) {
      toast.error('Could not open a pop-out window. Pop-ups may be blocked.');
      return;
    }
    this.popouts.update((all) => ({ ...all, [id]: handle }));
    this.panes.update((panes) => panes.filter((p) => p !== id));
    if (!this.panes().length) {
      const other = this.tabs().find((t) => t.id !== id && !this.popouts()[t.id]);
      if (other) this.panes.set([other.id]);
    }
  }

  dock(id: string, closeWindow = true): void {
    if (!this.popouts()[id]) return;
    if (closeWindow) this.closePopout(id);
    else this.forgetPopout(id);
    this.panes.set([id]);
    this.focusedPane.set(id);
  }

  private closePopout(id: string): void {
    const handle = this.popouts()[id];
    if (!handle) return;
    this.forgetPopout(id);
    handle.close();
  }

  private forgetPopout(id: string): void {
    this.popouts.update((all) => {
      const next = { ...all };
      delete next[id];
      return next;
    });
  }

  openDialog(request: DialogRequest): void {
    this.paletteOpen.set(false);
    this.dialogs.update((stack) => [...stack, { ...request, key: ++this.dialogKey }]);
  }

  closeDialog(key: number): void {
    this.dialogs.update((stack) => stack.filter((d) => d.key !== key));
  }

  async hasOpenWork(): Promise<boolean> {
    if (this.tabs().length) return true;
    try {
      const transfers = await api.listTransfers();
      return transfers.some((t) => t.state === 'running' || t.state === 'waiting');
    } catch {
      return false;
    }
  }

  reset(): void {
    for (const id of Object.keys(this.popouts())) this.closePopout(id);
    this.tabs.set([]);
    this.panes.set([]);
    this.connections.set({});
    this.fullscreenTabs.set({});
    this.broadcast.set(false);
    this.view.set('sessions');
    this.filesPanelOpen.set(false);
    this.aiPanelOpen.set(false);
    this.aiWaiting.set({});
    this.paletteOpen.set(false);
    this.dialogs.set([]);
  }
}

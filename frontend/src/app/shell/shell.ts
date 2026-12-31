import {
  ChangeDetectionStrategy,
  Component,
  DestroyRef,
  computed,
  inject,
  linkedSignal,
  signal,
} from '@angular/core';
import { NgIcon, provideIcons } from '@ng-icons/core';
import {
  lucideArrowLeftRight,
  lucideChevronDown,
  lucideColumns2,
  lucideMaximize,
  lucideMonitor,
  lucideMoon,
  lucidePanelRight,
  lucidePencil,
  lucidePlus,
  lucideRadio,
  lucideRefreshCw,
  lucideSearch,
  lucideSparkles,
  lucideSquareArrowOutUpRight,
  lucideSquareTerminal,
  lucideSun,
  lucideTerminal,
  lucideX,
} from '@ng-icons/lucide';
import { HlmBadgeImports } from '@spartan-ng/helm/badge';
import { HlmButtonImports } from '@spartan-ng/helm/button';
import { HlmContextMenuImports } from '@spartan-ng/helm/context-menu';
import { HlmDropdownMenuImports } from '@spartan-ng/helm/dropdown-menu';
import { HlmKbdImports } from '@spartan-ng/helm/kbd';
import { HlmSidebarImports } from '@spartan-ng/helm/sidebar';
import { Theme } from '../core/theme';
import { DialogOutlet } from '../dialogs/dialog-outlet';
import { FileManager } from '../files/file-manager';
import { SessionView } from '../session/session-view';
import { isEditableTarget, isXtermHelper } from '../session/platform';
import { AppStore } from '../state/app.store';
import { InventoryStore } from '../state/inventory.store';
import { syncView } from '../state/sync-view';
import { WorkspaceStore } from '../state/workspace.store';
import { CommandPalette } from './command-palette';
import { FolderPage } from './folder';
import { Home } from './home';
import { Sidebar } from './sidebar';

@Component({
  selector: 'app-shell',
  imports: [
    CommandPalette,
    DialogOutlet,
    FileManager,
    FolderPage,
    HlmBadgeImports,
    HlmButtonImports,
    HlmContextMenuImports,
    HlmDropdownMenuImports,
    HlmKbdImports,
    HlmSidebarImports,
    Home,
    NgIcon,
    SessionView,
    Sidebar,
  ],
  providers: [
    provideIcons({
      lucideArrowLeftRight,
      lucideChevronDown,
      lucideColumns2,
      lucideMaximize,
      lucideMonitor,
      lucideMoon,
      lucidePanelRight,
      lucidePencil,
      lucidePlus,
      lucideRadio,
      lucideRefreshCw,
      lucideSearch,
      lucideSparkles,
      lucideSquareArrowOutUpRight,
      lucideSquareTerminal,
      lucideSun,
      lucideTerminal,
      lucideX,
    }),
  ],
  changeDetection: ChangeDetectionStrategy.OnPush,
  host: {
    class: 'block h-dvh overflow-hidden',
    '(document:keydown)': 'shortcut($event)',
    '(window:dragover)': 'ignoreStrayDrop($event)',
    '(window:drop)': 'ignoreStrayDrop($event)',
  },
  templateUrl: './shell.html',
})
export class Shell {
  protected readonly app = inject(AppStore);
  protected readonly inventory = inject(InventoryStore);
  protected readonly workspace = inject(WorkspaceStore);

  protected readonly theme = inject(Theme);

  protected readonly sessionsShown = computed(
    () => this.workspace.view() === 'sessions' && this.workspace.panes().length > 0,
  );
  /** The overview fills in whenever there is no session on screen. */
  protected readonly homeShown = computed(() => this.workspace.view() !== 'files' && !this.sessionsShown());
  protected readonly folder = computed(() => {
    const id = this.inventory.folderId();
    return this.inventory.folders().find((f) => f.id === id) ?? null;
  });
  protected readonly title = computed(() => {
    if (this.workspace.view() === 'files') return 'Files';
    if (this.sessionsShown()) return this.workspace.activeTab()?.label ?? 'Sessions';
    return this.folder()?.label ?? 'Home';
  });

  protected readonly draggedTab = signal<string | null>(null);
  protected readonly sync = computed(() => syncView(this.inventory.syncStatus()));
  protected readonly mac = /Mac/i.test(navigator.userAgent);
  /** Views stay in one order, so reordering tabs never moves a live session in the DOM. */
  protected readonly mounted = computed(() =>
    [...this.workspace.tabs()].sort((a, b) => a.id.localeCompare(b.id)),
  );
  /** The file manager is created on first use and then kept, so transfers stay listed. */
  protected readonly filesOpened = linkedSignal<boolean, boolean>({
    source: () => this.workspace.view() === 'files',
    computation: (open, previous) => open || (previous?.value ?? false),
  });

  constructor() {
    this.inventory.start();
    inject(DestroyRef).onDestroy(() => {
      this.workspace.reset();
      this.inventory.stop();
    });
  }

  protected tabClick(id: string): void {
    this.workspace.view.set('sessions');
    if (this.workspace.popouts()[id]) this.workspace.dock(id);
    else this.workspace.show(id);
  }

  protected tabKey(event: KeyboardEvent, index: number): void {
    const step = event.key === 'ArrowLeft' ? -1 : event.key === 'ArrowRight' ? 1 : 0;
    if (!step || !event.altKey) return;
    event.preventDefault();
    this.workspace.move(this.workspace.tabs()[index].id, index + step);
  }

  protected dragTab(event: DragEvent, id: string): void {
    this.draggedTab.set(id);
    event.dataTransfer?.setData('application/x-vantage-tab', id);
  }

  protected overTab(event: DragEvent): void {
    if (this.draggedTab()) event.preventDefault();
  }

  protected dropOnTab(event: DragEvent, index: number): void {
    event.preventDefault();
    const id = this.draggedTab();
    if (id) this.workspace.move(id, index);
    this.draggedTab.set(null);
  }

  protected dropSplit(event: DragEvent): void {
    event.preventDefault();
    const id = this.draggedTab();
    if (id) this.workspace.split(id);
    this.draggedTab.set(null);
  }

  protected splitWithNext(): void {
    const active = this.workspace.activeTab();
    const next = this.workspace
      .tabs()
      .find((t) => t.id !== active?.id && !this.workspace.popouts()[t.id]);
    if (next) this.workspace.split(next.id);
  }

  protected fullscreen(): void {
    void this.workspace.handle(this.workspace.activeTab()?.id)?.toggleFullscreen();
  }

  /** A file dropped outside a drop target must not navigate away from live sessions. */
  protected ignoreStrayDrop(event: Event): void {
    if ((event as DragEvent).dataTransfer?.types.includes('Files')) event.preventDefault();
  }

  protected shortcut(event: KeyboardEvent): void {
    const key = event.key.toLowerCase();
    const combo = event.ctrlKey && event.shiftKey && !event.altKey && !event.metaKey;
    const commandK = key === 'k' && !event.altKey && !event.shiftKey &&
      (event.metaKey || (event.ctrlKey && !isXtermHelper(event.target)));
    if ((combo && key === 'k') || (commandK && !event.defaultPrevented)) {
      event.preventDefault();
      this.workspace.paletteOpen.update((open) => !open);
      return;
    }
    if (!combo) return;
    if (isEditableTarget(event.target) && !isXtermHelper(event.target)) return;
    const active = this.workspace.activeTab();
    if (key === 'w' && active) {
      event.preventDefault();
      this.workspace.close(active.id);
    } else if (key === 'r' && active) {
      event.preventDefault();
      this.workspace.handle(active.id)?.reconnect();
    }
  }
}

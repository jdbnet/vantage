import {
  ChangeDetectionStrategy,
  Component,
  DestroyRef,
  computed,
  inject,
  input,
  linkedSignal,
  signal,
} from '@angular/core';
import { NgIcon, provideIcons } from '@ng-icons/core';
import {
  lucideChevronRight,
  lucideEllipsis,
  lucideFolder,
  lucideFolderInput,
  lucideFolderPlus,
  lucideKeyRound,
  lucideMonitor,
  lucidePencil,
  lucidePin,
  lucidePlug,
  lucidePlus,
  lucideRoute,
  lucideSearch,
  lucideServer,
  lucideTerminal,
  lucideTrash2,
  lucideX,
} from '@ng-icons/lucide';
import { HlmButtonImports } from '@spartan-ng/helm/button';
import { HlmCheckboxImports } from '@spartan-ng/helm/checkbox';
import { HlmContextMenuImports } from '@spartan-ng/helm/context-menu';
import { HlmDropdownMenuImports } from '@spartan-ng/helm/dropdown-menu';
import { HlmEmptyImports } from '@spartan-ng/helm/empty';
import { HlmInputImports } from '@spartan-ng/helm/input';
import { HlmNativeSelectImports } from '@spartan-ng/helm/native-select';
import type { FolderRow, HostRow } from '../core/api';
import { InventoryActions } from '../state/inventory.actions';
import { InventoryStore, matchesHost } from '../state/inventory.store';
import { WorkspaceStore } from '../state/workspace.store';
import { Prompts } from '../ui/prompts';
import { HostMenu } from './host-menu';

/** Opening more than this at once asks first. */
const OPEN_ALL_WITHOUT_ASKING = 4;

/** One folder: its subfolders and hosts. */
@Component({
  selector: 'app-folder',
  imports: [
    HlmButtonImports,
    HlmCheckboxImports,
    HlmContextMenuImports,
    HlmDropdownMenuImports,
    HlmEmptyImports,
    HlmInputImports,
    HlmNativeSelectImports,
    HostMenu,
    NgIcon,
  ],
  providers: [
    provideIcons({
      lucideChevronRight,
      lucideEllipsis,
      lucideFolder,
      lucideFolderInput,
      lucideFolderPlus,
      lucideKeyRound,
      lucideMonitor,
      lucidePencil,
      lucidePin,
      lucidePlug,
      lucidePlus,
      lucideRoute,
      lucideSearch,
      lucideServer,
      lucideTerminal,
      lucideTrash2,
      lucideX,
    }),
  ],
  changeDetection: ChangeDetectionStrategy.OnPush,
  host: { class: '@container/main block overflow-y-auto' },
  templateUrl: './folder.html',
})
export class FolderPage {
  readonly folder = input.required<FolderRow>();

  protected readonly inventory = inject(InventoryStore);
  protected readonly workspace = inject(WorkspaceStore);
  protected readonly actions = inject(InventoryActions);
  private readonly prompts = inject(Prompts);

  private readonly folderId = computed(() => this.folder().id);
  /** Cleared whenever a different folder is opened. */
  protected readonly filter = linkedSignal({ source: this.folderId, computation: () => '' });
  private readonly checked = linkedSignal<string, ReadonlySet<string>>({
    source: this.folderId,
    computation: () => new Set(),
  });

  protected readonly path = computed(() => this.inventory.ancestors(this.folderId()).slice(0, -1));
  private readonly direct = computed(() => this.inventory.folderHosts().get(this.folderId()) ?? []);
  protected readonly everything = computed(() => this.inventory.subtreeHosts(this.folderId()));

  protected readonly subfolders = computed(() =>
    (this.inventory.childFolders().get(this.folderId()) ?? []).map((folder) => {
      const hosts = this.inventory.subtreeHosts(folder.id);
      return { folder, total: hosts.length, up: this.countUp(hosts) };
    }),
  );
  protected readonly up = computed(() => this.countUp(this.everything()));

  protected readonly hosts = computed(() => {
    const list = this.direct().filter((h) => matchesHost(h, this.filter()));
    if (this.inventory.sort() === 'last_connected') {
      list.sort((a, b) => (Date.parse(b.last_connected_at ?? '') || 0) - (Date.parse(a.last_connected_at ?? '') || 0));
    }
    return list;
  });

  /** Only hosts still on screen count, so a filtered-out one is never acted on. */
  protected readonly selected = computed(() => this.hosts().filter((h) => this.checked().has(h.id)));

  protected readonly moveTargets = computed(() => [
    { id: null as string | null, path: 'Top level' },
    ...[...this.inventory.folderPaths()]
      .map(([id, path]) => ({ id: id as string | null, path }))
      .filter((t) => t.id !== this.folderId())
      .sort((a, b) => a.path.localeCompare(b.path)),
  ]);

  constructor() {
    this.inventory.watchAll(true);
    inject(DestroyRef).onDestroy(() => this.inventory.watchAll(false));
  }

  protected isChecked(id: string): boolean {
    return this.checked().has(id);
  }

  protected check(id: string, on: boolean): void {
    this.checked.update((set) => {
      const next = new Set(set);
      if (on) next.add(id);
      else next.delete(id);
      return next;
    });
  }

  protected clearSelection(): void {
    this.checked.set(new Set());
  }

  protected selectAll(): void {
    this.checked.set(new Set(this.hosts().map((h) => h.id)));
  }

  /** Dragging a selected card takes the whole selection with it. */
  protected drag(event: DragEvent, host: HostRow): void {
    const ids = this.isChecked(host.id) ? this.selected().map((h) => h.id) : [host.id];
    this.actions.drag(event, ids);
  }

  protected async move(folderId: string | null): Promise<void> {
    const ids = this.selected().map((h) => h.id);
    this.clearSelection();
    await this.actions.moveHosts(ids, folderId);
  }

  protected async open(hosts: HostRow[]): Promise<void> {
    if (hosts.length > OPEN_ALL_WITHOUT_ASKING) {
      const ok = await this.prompts.confirm({
        title: `Open ${hosts.length} sessions?`,
        description: 'Each host opens in its own tab.',
        action: 'Open all',
      });
      if (!ok) return;
    }
    for (const host of hosts) this.workspace.openHost(host);
  }

  private countUp(hosts: HostRow[]): number {
    return hosts.filter((h) => this.inventory.reachability(h.id) === 'up').length;
  }
}

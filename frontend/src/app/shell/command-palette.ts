import { ChangeDetectionStrategy, Component, computed, inject } from '@angular/core';
import { NgIcon, provideIcons } from '@ng-icons/core';
import {
  lucideCirclePlus,
  lucideFolderTree,
  lucideLogOut,
  lucideMonitor,
  lucideSettings,
  lucideSquareTerminal,
  lucideTerminal,
  lucideZap,
} from '@ng-icons/lucide';
import { HlmCommandImports } from '@spartan-ng/helm/command';
import type { HostRow } from '../core/api';
import { AppStore } from '../state/app.store';
import { InventoryStore } from '../state/inventory.store';
import { WorkspaceStore } from '../state/workspace.store';

/** Jump to any host, open tab, snippet or action from the keyboard. */
@Component({
  selector: 'app-command-palette',
  imports: [HlmCommandImports, NgIcon],
  providers: [
    provideIcons({
      lucideCirclePlus,
      lucideFolderTree,
      lucideLogOut,
      lucideMonitor,
      lucideSettings,
      lucideSquareTerminal,
      lucideTerminal,
      lucideZap,
    }),
  ],
  changeDetection: ChangeDetectionStrategy.OnPush,
  template: `
    <hlm-command-dialog
      title="Command palette"
      description="Search hosts and actions"
      dialogContentClass="w-[min(36rem,calc(100vw-2rem))]"
      [state]="workspace.paletteOpen() ? 'open' : 'closed'"
      (stateChange)="workspace.paletteOpen.set($event === 'open')"
    >
      <hlm-command>
        <hlm-command-input placeholder="Search hosts and actions…" />
        <hlm-command-list class="max-h-96">
          <div *hlmCommandEmptyState><div hlmCommandEmpty>Nothing matches.</div></div>

          @if (workspace.tabs().length) {
            <hlm-command-group>
              <hlm-command-group-label>Open tabs</hlm-command-group-label>
              @for (tab of workspace.tabs(); track tab.id; let i = $index) {
                <button hlmCommandItem [value]="'tab ' + tab.label + ' ' + i" (selected)="showTab(tab.id)">
                  <ng-icon name="lucideSquareTerminal" /> {{ tab.label }}
                </button>
              }
            </hlm-command-group>
          }

          <hlm-command-group>
            <hlm-command-group-label>Connect</hlm-command-group-label>
            @for (host of hosts(); track host.id) {
              <button hlmCommandItem [value]="searchText(host)" (selected)="connect(host)">
                <ng-icon [name]="host.protocol === 'ssh' ? 'lucideTerminal' : 'lucideMonitor'" />
                <span class="truncate">{{ host.label }}</span>
                <span class="text-muted-foreground ml-auto truncate text-xs">{{ host.hostname }}</span>
              </button>
            }
          </hlm-command-group>

          @if (inventory.snippets().length) {
            <hlm-command-group>
              <hlm-command-group-label>Run snippet</hlm-command-group-label>
              @for (snippet of inventory.snippets(); track snippet.id) {
                <button hlmCommandItem [value]="'snippet ' + snippet.label + ' ' + snippet.command" (selected)="run(snippet.command)">
                  {{ snippet.label }}
                  <span class="text-muted-foreground ml-auto max-w-60 truncate font-mono text-xs">{{ snippet.command }}</span>
                </button>
              }
            </hlm-command-group>
          }

          <hlm-command-group>
            <hlm-command-group-label>Actions</hlm-command-group-label>
            <button hlmCommandItem value="add host new" (selected)="workspace.openDialog({ type: 'host' })">
              <ng-icon name="lucideCirclePlus" /> Add host
            </button>
            <button hlmCommandItem value="quick connect" (selected)="workspace.openDialog({ type: 'quick' })">
              <ng-icon name="lucideZap" /> Quick connect
            </button>
            <button hlmCommandItem value="file manager files transfer" (selected)="showFiles()">
              <ng-icon name="lucideFolderTree" /> File manager
            </button>
            <button hlmCommandItem value="settings preferences" (selected)="workspace.openDialog({ type: 'settings' })">
              <ng-icon name="lucideSettings" /> Settings
            </button>
            <button hlmCommandItem value="sign out log out" (selected)="signOut()">
              <ng-icon name="lucideLogOut" /> Sign out
            </button>
          </hlm-command-group>
        </hlm-command-list>
      </hlm-command>
    </hlm-command-dialog>
  `,
})
export class CommandPalette {
  protected readonly workspace = inject(WorkspaceStore);
  protected readonly inventory = inject(InventoryStore);
  private readonly app = inject(AppStore);

  /** Most recently used first. */
  protected readonly hosts = computed(() =>
    [...this.inventory.hosts()].sort(
      (a, b) =>
        (Date.parse(b.last_connected_at ?? '') || 0) - (Date.parse(a.last_connected_at ?? '') || 0) ||
        a.label.localeCompare(b.label),
    ),
  );

  protected searchText(host: HostRow): string {
    return [host.label, host.hostname, host.protocol, ...(host.tags ?? []), host.id].join(' ');
  }

  private close(): void {
    this.workspace.paletteOpen.set(false);
  }

  protected connect(host: HostRow): void {
    this.close();
    this.workspace.openHost(host);
  }

  protected showTab(id: string): void {
    this.close();
    this.workspace.view.set('sessions');
    this.workspace.show(id);
  }

  protected run(command: string): void {
    this.close();
    this.workspace.runSnippet(command);
  }

  protected showFiles(): void {
    this.close();
    this.workspace.view.set('files');
  }

  protected signOut(): void {
    this.close();
    void this.app.logout();
  }
}

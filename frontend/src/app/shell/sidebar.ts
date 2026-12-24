import { ChangeDetectionStrategy, Component, inject } from '@angular/core';
import { NgTemplateOutlet } from '@angular/common';
import { NgIcon, provideIcons } from '@ng-icons/core';
import {
  lucideChevronRight,
  lucideEllipsis,
  lucideFolder,
  lucideFolderPlus,
  lucideKeyRound,
  lucidePencil,
  lucidePlus,
  lucideSearch,
  lucideTrash2,
  lucideZap,
  lucideChevronsUpDown,
  lucideFolderTree,
  lucideHouse,
  lucideKey,
  lucideLogOut,
  lucideScrollText,
  lucideSettings,
  lucideSquareTerminal,
  lucideTerminal,
  lucideMonitor,
} from '@ng-icons/lucide';
import { HlmButtonImports } from '@spartan-ng/helm/button';
import { HlmContextMenuImports } from '@spartan-ng/helm/context-menu';
import { HlmDropdownMenuImports } from '@spartan-ng/helm/dropdown-menu';
import { HlmInputImports } from '@spartan-ng/helm/input';
import { HostMenu } from './host-menu';
import { HlmSkeletonImports } from '@spartan-ng/helm/skeleton';
import { HlmSidebarImports } from '@spartan-ng/helm/sidebar';
import { Logo } from '../ui/logo';
import { VaultSwitcher } from '../auth/vault-switcher';
import type { HostRow, VaultState } from '../core/api';
import { InventoryActions } from '../state/inventory.actions';
import { AppStore } from '../state/app.store';
import { InventoryStore } from '../state/inventory.store';
import { WorkspaceStore } from '../state/workspace.store';
import { Prompts } from '../ui/prompts';

/** Hosts and folders. */
@Component({
  selector: 'app-sidebar',
  imports: [
    NgTemplateOutlet,
    HlmButtonImports,
    HlmContextMenuImports,
    HlmDropdownMenuImports,
    HlmInputImports,
    HostMenu,
    HlmSidebarImports,
    Logo,
    HlmSkeletonImports,
    NgIcon,
    VaultSwitcher,
  ],
  providers: [
    provideIcons({
      lucideChevronsUpDown,
      lucideFolderTree,
      lucideHouse,
      lucideKey,
      lucideLogOut,
      lucideScrollText,
      lucideSettings,
      lucideSquareTerminal,
      lucideTerminal,
      lucideMonitor,
      lucideChevronRight,
      lucideEllipsis,
      lucideFolder,
      lucideFolderPlus,
      lucideKeyRound,
      lucidePencil,
      lucidePlus,
      lucideSearch,
      lucideTrash2,
      lucideZap,
    }),
  ],
  changeDetection: ChangeDetectionStrategy.OnPush,
  host: { class: 'text-sidebar-foreground flex flex-col' },
  templateUrl: './sidebar.html',
})
export class Sidebar {
  protected readonly inventory = inject(InventoryStore);
  protected readonly workspace = inject(WorkspaceStore);
  protected readonly app = inject(AppStore);
  private readonly prompts = inject(Prompts);

  protected readonly actions = inject(InventoryActions);

  protected address(host: HostRow): string {
    const user = host.ssh_username ? `${host.ssh_username}@` : '';
    return `${host.protocol.toUpperCase()} · ${user}${host.hostname}:${host.port}`;
  }

  protected goHome(): void {
    this.actions.openFolder(null);
  }

  protected readonly confirmLeave = async (): Promise<boolean> => {
    if (!(await this.workspace.hasOpenWork())) return true;
    const ok = await this.prompts.confirm({
      title: 'Close open sessions?',
      description: 'Changing vault closes every tab and stops running transfers.',
      action: 'Close and change',
      destructive: true,
    });
    if (ok) this.workspace.reset();
    return ok;
  };

  protected vaultSwitched(state: VaultState): void {
    this.workspace.reset();
    this.inventory.stop();
    void this.app.vaultSwitched(state);
  }
}

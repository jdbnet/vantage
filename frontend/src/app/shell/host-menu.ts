import { ChangeDetectionStrategy, Component, inject, input } from '@angular/core';
import { NgIcon, provideIcons } from '@ng-icons/core';
import { lucideCopy, lucidePencil, lucidePin, lucidePinOff, lucidePlug, lucideTrash2 } from '@ng-icons/lucide';
import { HlmDropdownMenuImports } from '@spartan-ng/helm/dropdown-menu';
import type { HostRow } from '../core/api';
import { InventoryActions } from '../state/inventory.actions';
import { InventoryStore } from '../state/inventory.store';
import { WorkspaceStore } from '../state/workspace.store';

/** The actions for one host, used as a dropdown and as a context menu. */
@Component({
  selector: 'app-host-menu',
  imports: [HlmDropdownMenuImports, NgIcon],
  providers: [provideIcons({ lucideCopy, lucidePencil, lucidePin, lucidePinOff, lucidePlug, lucideTrash2 })],
  changeDetection: ChangeDetectionStrategy.OnPush,
  template: `
    <hlm-dropdown-menu class="w-44">
      <button hlmDropdownMenuItem (triggered)="workspace.openHost(host())"><ng-icon name="lucidePlug" /> Connect</button>
      <button hlmDropdownMenuItem (triggered)="inventory.togglePinned(host().id)">
        @if (inventory.pinnedIds().includes(host().id)) {
          <ng-icon name="lucidePinOff" /> Unpin
        } @else {
          <ng-icon name="lucidePin" /> Pin
        }
      </button>
      <button hlmDropdownMenuItem (triggered)="workspace.openDialog({ type: 'host', host: host() })"><ng-icon name="lucidePencil" /> Edit</button>
      <button hlmDropdownMenuItem (triggered)="workspace.openDialog({ type: 'host', copyOf: host() })"><ng-icon name="lucideCopy" /> Duplicate</button>
      <hlm-dropdown-menu-separator />
      <button hlmDropdownMenuItem variant="destructive" (triggered)="actions.deleteHosts([host()])"><ng-icon name="lucideTrash2" /> Delete</button>
    </hlm-dropdown-menu>
  `,
})
export class HostMenu {
  readonly host = input.required<HostRow>();
  protected readonly inventory = inject(InventoryStore);
  protected readonly workspace = inject(WorkspaceStore);
  protected readonly actions = inject(InventoryActions);
}

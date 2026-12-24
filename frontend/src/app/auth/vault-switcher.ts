import { ChangeDetectionStrategy, Component, computed, inject, input, output, signal } from '@angular/core';
import { NgIcon, provideIcons } from '@ng-icons/core';
import { lucideCheck, lucideChevronsUpDown, lucidePencil, lucidePlus, lucideTrash2, lucideVault } from '@ng-icons/lucide';
import { HlmButtonImports } from '@spartan-ng/helm/button';
import { HlmDialogImports } from '@spartan-ng/helm/dialog';
import { HlmDropdownMenuImports } from '@spartan-ng/helm/dropdown-menu';
import { api, setSessionToken, type VaultInfo, type VaultState } from '../core/api';
import { toastError } from '../ui/errors';
import { Prompts } from '../ui/prompts';

/** Desktop only: choose which local vault is open. */
@Component({
  selector: 'app-vault-switcher',
  imports: [HlmButtonImports, HlmDialogImports, HlmDropdownMenuImports, NgIcon],
  providers: [
    provideIcons({ lucideCheck, lucideChevronsUpDown, lucidePencil, lucidePlus, lucideTrash2, lucideVault }),
  ],
  changeDetection: ChangeDetectionStrategy.OnPush,
  template: `
    <button hlmBtn variant="outline" class="w-full justify-start" [hlmDropdownMenuTrigger]="menu" [disabled]="busy()">
      <ng-icon name="lucideVault" />
      <span class="flex-1 truncate text-left">{{ active()?.name || 'Vault' }}</span>
      <ng-icon name="lucideChevronsUpDown" />
    </button>
    <ng-template #menu>
      <hlm-dropdown-menu class="w-60">
        @for (vault of vaults(); track vault.id) {
          <button hlmDropdownMenuItem (triggered)="switchTo(vault)">
            <span class="flex-1 truncate text-left">{{ vault.name }}</span>
            @if (vault.active) {
              <ng-icon name="lucideCheck" aria-label="Current vault" />
            }
          </button>
        }
        <hlm-dropdown-menu-separator />
        <button hlmDropdownMenuItem (triggered)="add()"><ng-icon name="lucidePlus" /> New vault</button>
        <button hlmDropdownMenuItem (triggered)="rename()"><ng-icon name="lucidePencil" /> Rename vault</button>
        <button hlmDropdownMenuItem variant="destructive" [disabled]="vaults().length < 2" (triggered)="removing.set(active())">
          <ng-icon name="lucideTrash2" /> Remove vault
        </button>
      </hlm-dropdown-menu>
    </ng-template>

    @if (removing(); as vault) {
      <hlm-dialog state="open" (closed)="removing.set(null)">
        <hlm-dialog-content *hlmDialogPortal="let ctx">
          <hlm-dialog-header>
            <h2 hlmDialogTitle>Remove “{{ vault.name }}”</h2>
            <p hlmDialogDescription>
              Keep its files to add it back later, or delete them and everything in the vault.
            </p>
          </hlm-dialog-header>
          <hlm-dialog-footer>
            <button hlmBtn variant="outline" autofocus (click)="removing.set(null)">Cancel</button>
            <button hlmBtn variant="secondary" (click)="remove(vault, false)">Remove, keep files</button>
            <button hlmBtn variant="destructive" (click)="remove(vault, true)">Delete files</button>
          </hlm-dialog-footer>
        </hlm-dialog-content>
      </hlm-dialog>
    }
  `,
})
export class VaultSwitcher {
  /** Returns false to keep the current vault open. Runs before anything changes. */
  readonly confirmLeave = input<() => Promise<boolean>>(() => Promise.resolve(true));
  readonly switched = output<VaultState>();

  private readonly prompts = inject(Prompts);

  protected readonly vaults = signal<VaultInfo[]>([]);
  protected readonly busy = signal(false);
  protected readonly removing = signal<VaultInfo | null>(null);
  protected readonly active = computed(() => this.vaults().find((v) => v.active) ?? null);

  constructor() {
    void this.load();
  }

  private async load(): Promise<void> {
    try {
      this.vaults.set(await api.listVaults());
    } catch (e) {
      toastError(e, 'Could not list vaults');
    }
  }

  private apply(state: VaultState): void {
    if (state.vaults?.length) this.vaults.set(state.vaults);
    if (state.switched) this.switched.emit(state);
  }

  /** Runs a change that replaces the open vault, dropping the session first. */
  private async change(leaving: boolean, action: () => Promise<VaultState>): Promise<void> {
    if (this.busy()) return;
    if (leaving && !(await this.confirmLeave()())) return;
    this.busy.set(true);
    try {
      if (leaving) setSessionToken(null);
      this.apply(await action());
    } catch (e) {
      toastError(e, 'Vault change failed');
      await this.load();
    } finally {
      this.busy.set(false);
    }
  }

  protected switchTo(vault: VaultInfo): void {
    if (!vault.active) void this.change(true, () => api.switchVault(vault.id));
  }

  protected async add(): Promise<void> {
    const name = await this.prompts.text({ title: 'New vault', label: 'Name', action: 'Create' });
    if (name) await this.change(true, () => api.createVault(name));
  }

  protected async rename(): Promise<void> {
    const vault = this.active();
    if (!vault) return;
    const name = await this.prompts.text({ title: 'Rename vault', label: 'Name', value: vault.name });
    if (name) await this.change(false, () => api.renameVault(vault.id, name));
  }

  protected remove(vault: VaultInfo, deleteFiles: boolean): void {
    this.removing.set(null);
    void this.change(vault.active, () => api.removeVault(vault.id, deleteFiles));
  }
}

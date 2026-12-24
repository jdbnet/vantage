import { ChangeDetectionStrategy, Component, OnInit, computed, inject, input, output, signal } from '@angular/core';
import { form, FormField, required } from '@angular/forms/signals';
import { NgIcon, provideIcons } from '@ng-icons/core';
import { lucidePencil, lucidePlus, lucideTrash2 } from '@ng-icons/lucide';
import { toast } from '@spartan-ng/brain/sonner';
import { HlmButtonImports } from '@spartan-ng/helm/button';
import { HlmDialogImports } from '@spartan-ng/helm/dialog';
import { HlmFieldImports } from '@spartan-ng/helm/field';
import { HlmInputImports } from '@spartan-ng/helm/input';
import { HlmNativeSelectImports } from '@spartan-ng/helm/native-select';
import { HlmTextareaImports } from '@spartan-ng/helm/textarea';
import { api, type IdentityRow } from '../core/api';
import { InventoryStore } from '../state/inventory.store';
import { WorkspaceStore } from '../state/workspace.store';
import { errorMessage, toastError } from '../ui/errors';
import { Prompts } from '../ui/prompts';

@Component({
  selector: 'app-identities-dialog',
  imports: [HlmButtonImports, HlmDialogImports, NgIcon],
  providers: [provideIcons({ lucidePencil, lucidePlus, lucideTrash2 })],
  changeDetection: ChangeDetectionStrategy.OnPush,
  template: `
    <hlm-dialog state="open" (closed)="closed.emit()">
      <hlm-dialog-content *hlmDialogPortal="let ctx" class="max-h-[90dvh] overflow-y-auto">
        <hlm-dialog-header>
          <h2 hlmDialogTitle>Identities</h2>
          <p hlmDialogDescription>Credentials that several hosts can share.</p>
        </hlm-dialog-header>
        <ul class="divide-y">
          @for (identity of inventory.identities(); track identity.id) {
            <li class="flex items-center gap-2 py-2">
              <div class="min-w-0 flex-1">
                <p class="truncate text-sm font-medium">{{ identity.label }}</p>
                <p class="text-muted-foreground truncate text-xs">
                  {{ identity.auth_type === 'publickey' ? 'Private key' : 'Password' }}
                  @if (identity.ssh_username) {
                    · {{ identity.ssh_username }}
                  }
                </p>
              </div>
              <button hlmBtn size="icon-sm" variant="ghost" [attr.aria-label]="'Edit ' + identity.label" (click)="workspace.openDialog({ type: 'identity', identity })">
                <ng-icon name="lucidePencil" />
              </button>
              <button hlmBtn size="icon-sm" variant="ghost" [attr.aria-label]="'Delete ' + identity.label" (click)="remove(identity)">
                <ng-icon name="lucideTrash2" />
              </button>
            </li>
          } @empty {
            <li class="text-muted-foreground py-2 text-sm">No saved identities yet.</li>
          }
        </ul>
        <hlm-dialog-footer>
          <button hlmBtn (click)="workspace.openDialog({ type: 'identity' })"><ng-icon name="lucidePlus" /> New identity</button>
        </hlm-dialog-footer>
      </hlm-dialog-content>
    </hlm-dialog>
  `,
})
export class IdentitiesDialog {
  readonly closed = output<void>();
  protected readonly inventory = inject(InventoryStore);
  protected readonly workspace = inject(WorkspaceStore);
  private readonly prompts = inject(Prompts);

  protected async remove(identity: IdentityRow): Promise<void> {
    const ok = await this.prompts.confirm({
      title: `Delete identity “${identity.label}”?`,
      action: 'Delete',
      destructive: true,
    });
    if (!ok) return;
    try {
      await api.deleteIdentity(identity.id);
    } catch (e) {
      toastError(e, 'Could not delete the identity');
    }
    await this.inventory.refresh();
  }
}

@Component({
  selector: 'app-identity-dialog',
  imports: [
    FormField,
    HlmButtonImports,
    HlmDialogImports,
    HlmFieldImports,
    HlmInputImports,
    HlmNativeSelectImports,
    HlmTextareaImports,
  ],
  changeDetection: ChangeDetectionStrategy.OnPush,
  template: `
    <hlm-dialog state="open" (closed)="closed.emit()">
      <hlm-dialog-content *hlmDialogPortal="let ctx" class="max-h-[90dvh] overflow-y-auto">
        <hlm-dialog-header>
          <h2 hlmDialogTitle>{{ identity() ? 'Edit identity' : 'New identity' }}</h2>
          @if (identity()) {
            <p hlmDialogDescription>Fields left blank keep their stored value.</p>
          }
        </hlm-dialog-header>
        <form class="grid gap-4" (submit)="save($event)">
          <div hlmField>
            <label hlmFieldLabel for="id-label">Name</label>
            <input hlmInput id="id-label" autocomplete="off" autofocus [formField]="identityForm.label" />
          </div>
          @if (!identity()) {
            <div hlmField>
              <label hlmFieldLabel for="id-auth">Authentication</label>
              <hlm-native-select selectId="id-auth" class="w-full" [value]="model().authType" (valueChange)="setAuth($event)">
                <option value="password">Password</option>
                <option value="publickey">SSH private key</option>
              </hlm-native-select>
            </div>
          }
          <div hlmField>
            <label hlmFieldLabel for="id-user">Username</label>
            <input hlmInput id="id-user" autocomplete="off" spellcheck="false" [formField]="identityForm.username" />
          </div>
          @if (model().authType === 'password') {
            <div hlmField>
              <label hlmFieldLabel for="id-password">Password</label>
              <input hlmInput id="id-password" type="password" autocomplete="new-password" [formField]="identityForm.password" />
            </div>
            <div hlmField>
              <label hlmFieldLabel for="id-domain">Windows domain (optional, for RDP)</label>
              <input hlmInput id="id-domain" autocomplete="off" [formField]="identityForm.domain" />
            </div>
          } @else {
            <div hlmField>
              <label hlmFieldLabel for="id-key">Private key (PEM)</label>
              <textarea hlmTextarea id="id-key" rows="6" class="font-mono text-xs" spellcheck="false" [formField]="identityForm.privateKey"></textarea>
            </div>
            <div hlmField>
              <label hlmFieldLabel for="id-passphrase">Key passphrase (optional)</label>
              <input hlmInput id="id-passphrase" type="password" autocomplete="new-password" [formField]="identityForm.passphrase" />
              @if (identity()) {
                <p hlmFieldDescription>A new key replaces the old passphrase, so enter its passphrase here.</p>
              }
            </div>
          }
          @if (error()) {
            <p class="text-destructive text-sm" role="alert">{{ error() }}</p>
          }
          <hlm-dialog-footer>
            <button hlmBtn type="button" variant="outline" (click)="closed.emit()">Cancel</button>
            <button hlmBtn type="submit" [disabled]="busy() || identityForm().invalid()">Save</button>
          </hlm-dialog-footer>
        </form>
      </hlm-dialog-content>
    </hlm-dialog>
  `,
})
export class IdentityDialog implements OnInit {
  readonly identity = input<IdentityRow>();
  readonly closed = output<void>();
  private readonly inventory = inject(InventoryStore);

  protected readonly model = signal({
    label: '',
    authType: 'password' as 'password' | 'publickey',
    username: '',
    password: '',
    domain: '',
    privateKey: '',
    passphrase: '',
  });
  private readonly creating = computed(() => !this.identity());
  protected readonly identityForm = form(this.model, (p) => {
    required(p.label);
    required(p.username, { when: () => this.creating() });
    required(p.password, { when: ({ valueOf }) => this.creating() && valueOf(p.authType) === 'password' });
    required(p.privateKey, { when: ({ valueOf }) => this.creating() && valueOf(p.authType) === 'publickey' });
  });
  protected readonly busy = signal(false);
  protected readonly error = signal('');

  ngOnInit(): void {
    const identity = this.identity();
    if (!identity) return;
    this.model.update((m) => ({
      ...m,
      label: identity.label,
      authType: identity.auth_type === 'publickey' ? 'publickey' : 'password',
      username: identity.ssh_username ?? '',
    }));
  }

  protected setAuth(value: string | null | undefined): void {
    this.model.update((m) => ({ ...m, authType: value === 'publickey' ? 'publickey' : 'password' }));
  }

  protected async save(event: Event): Promise<void> {
    event.preventDefault();
    if (this.busy() || this.identityForm().invalid()) return;
    const m = this.model();
    const identity = this.identity();
    const body: Record<string, string> = { label: m.label.trim() };
    if (m.username.trim()) body['ssh_username'] = m.username.trim();
    if (m.authType === 'password') {
      if (m.password) body['password'] = m.password;
      if (m.domain.trim()) body['domain'] = m.domain.trim();
    } else {
      if (m.privateKey) body['private_key'] = m.privateKey;
      // A new key replaces the old passphrase. Otherwise blank means keep it.
      if (m.passphrase || (identity && m.privateKey)) body['key_passphrase'] = m.passphrase;
    }
    this.busy.set(true);
    this.error.set('');
    try {
      if (identity) await api.updateIdentity(identity.id, body);
      else await api.createIdentity({ ...body, auth_type: m.authType });
      toast.success('Identity saved');
      this.closed.emit();
      await this.inventory.refresh();
    } catch (e) {
      this.error.set(errorMessage(e, 'Could not save the identity'));
    } finally {
      this.busy.set(false);
    }
  }
}

import { ChangeDetectionStrategy, Component, computed, inject, output, signal } from '@angular/core';
import { form, FormField, required } from '@angular/forms/signals';
import { HlmButtonImports } from '@spartan-ng/helm/button';
import { HlmDialogImports } from '@spartan-ng/helm/dialog';
import { HlmFieldImports } from '@spartan-ng/helm/field';
import { HlmInputImports } from '@spartan-ng/helm/input';
import { HlmNativeSelectImports } from '@spartan-ng/helm/native-select';
import { HlmSpinnerImports } from '@spartan-ng/helm/spinner';
import { HlmTextareaImports } from '@spartan-ng/helm/textarea';
import { api, type HostProtocol } from '../core/api';
import { InventoryStore } from '../state/inventory.store';
import { WorkspaceStore } from '../state/workspace.store';
import { errorMessage } from '../ui/errors';
import { defaultPort } from './host-fields';

type Auth = 'password' | 'publickey' | 'identity';

/** Connect once without saving a host. */
@Component({
  selector: 'app-quick-dialog',
  imports: [
    FormField,
    HlmButtonImports,
    HlmDialogImports,
    HlmFieldImports,
    HlmInputImports,
    HlmNativeSelectImports,
    HlmSpinnerImports,
    HlmTextareaImports,
  ],
  changeDetection: ChangeDetectionStrategy.OnPush,
  template: `
    <hlm-dialog state="open" (closed)="closed.emit()">
      <hlm-dialog-content *hlmDialogPortal="let ctx" class="max-h-[90dvh] overflow-y-auto">
        <hlm-dialog-header>
          <h2 hlmDialogTitle>Quick connect</h2>
          <p hlmDialogDescription>This connection is not saved.</p>
        </hlm-dialog-header>
        <form class="grid gap-4" (submit)="connect($event)">
          <div class="grid grid-cols-[7rem_1fr_6rem] gap-2">
            <div hlmField>
              <label hlmFieldLabel for="q-protocol">Protocol</label>
              <hlm-native-select selectId="q-protocol" class="w-full" [value]="model().protocol" (valueChange)="setProtocol($event)">
                <option value="ssh">SSH</option>
                <option value="vnc">VNC</option>
                <option value="rdp">RDP</option>
              </hlm-native-select>
            </div>
            <div hlmField>
              <label hlmFieldLabel for="q-host">Hostname or IP</label>
              <input hlmInput id="q-host" autocomplete="off" spellcheck="false" autofocus [formField]="quickForm.hostname" />
            </div>
            <div hlmField>
              <label hlmFieldLabel for="q-port">Port</label>
              <input hlmInput id="q-port" type="number" [formField]="quickForm.port" />
            </div>
          </div>

          <div hlmField>
            <label hlmFieldLabel for="q-auth">Sign in with</label>
            <hlm-native-select selectId="q-auth" class="w-full" [value]="model().auth" (valueChange)="patch({ auth: $any($event) })">
              <option value="password">Password</option>
              @if (model().protocol === 'ssh') {
                <option value="publickey">Private key</option>
              }
              <option value="identity">Saved identity</option>
            </hlm-native-select>
          </div>

          @if (model().auth === 'identity') {
            <div hlmField>
              <label hlmFieldLabel for="q-identity">Identity</label>
              <hlm-native-select selectId="q-identity" class="w-full" [value]="model().identityId" (valueChange)="patch({ identityId: $any($event) })">
                @for (identity of inventory.identities(); track identity.id) {
                  <option [value]="identity.id" [selected]="identity.id === model().identityId">{{ identity.label }}</option>
                } @empty {
                  <option value="" disabled>No saved identities</option>
                }
              </hlm-native-select>
            </div>
          } @else {
            <div hlmField>
              <label hlmFieldLabel for="q-user">Username{{ model().protocol === 'vnc' ? ' (optional)' : '' }}</label>
              <input hlmInput id="q-user" autocomplete="off" spellcheck="false" [formField]="quickForm.username" />
            </div>
            @if (model().auth === 'password') {
              <div hlmField>
                <label hlmFieldLabel for="q-password">Password</label>
                <input hlmInput id="q-password" type="password" autocomplete="off" [formField]="quickForm.password" />
              </div>
            } @else {
              <div hlmField>
                <label hlmFieldLabel for="q-key">Private key (PEM)</label>
                <textarea hlmTextarea id="q-key" rows="4" class="font-mono text-xs" spellcheck="false" [formField]="quickForm.privateKey"></textarea>
              </div>
              <div hlmField>
                <label hlmFieldLabel for="q-passphrase">Key passphrase (optional)</label>
                <input hlmInput id="q-passphrase" type="password" autocomplete="off" [formField]="quickForm.passphrase" />
              </div>
            }
          }

          @if (model().protocol === 'ssh') {
            <div hlmField>
              <label hlmFieldLabel for="q-jump">Jump host</label>
              <hlm-native-select selectId="q-jump" class="w-full" [value]="model().jumpHostId" (valueChange)="patch({ jumpHostId: $any($event) })">
                <option value="">None (direct)</option>
                @for (h of jumpHosts(); track h.id) {
                  <option [value]="h.id" [selected]="h.id === model().jumpHostId">{{ h.label }} ({{ h.hostname }})</option>
                }
              </hlm-native-select>
            </div>
          }

          @if (error()) {
            <p class="text-destructive text-sm" role="alert">{{ error() }}</p>
          }
          <hlm-dialog-footer>
            <button hlmBtn type="button" variant="outline" (click)="closed.emit()">Cancel</button>
            <button hlmBtn type="submit" [disabled]="busy() || quickForm().invalid()">
              @if (busy()) {
                <hlm-spinner />
              }
              Connect
            </button>
          </hlm-dialog-footer>
        </form>
      </hlm-dialog-content>
    </hlm-dialog>
  `,
})
export class QuickDialog {
  readonly closed = output<void>();

  protected readonly inventory = inject(InventoryStore);
  private readonly workspace = inject(WorkspaceStore);

  protected readonly model = signal({
    protocol: 'ssh' as HostProtocol,
    hostname: '',
    port: 22,
    auth: 'password' as Auth,
    username: '',
    password: '',
    privateKey: '',
    passphrase: '',
    identityId: this.inventory.identities()[0]?.id ?? '',
    jumpHostId: '',
  });

  protected readonly quickForm = form(this.model, (p) => {
    required(p.hostname);
    required(p.identityId, { when: ({ valueOf }) => valueOf(p.auth) === 'identity' });
    required(p.username, {
      when: ({ valueOf }) => valueOf(p.auth) !== 'identity' && valueOf(p.protocol) !== 'vnc',
    });
    required(p.password, {
      when: ({ valueOf }) => valueOf(p.auth) === 'password' && valueOf(p.protocol) !== 'vnc',
    });
    required(p.privateKey, { when: ({ valueOf }) => valueOf(p.auth) === 'publickey' });
  });

  protected readonly jumpHosts = computed(() => this.inventory.hosts().filter((h) => h.protocol === 'ssh'));
  protected readonly busy = signal(false);
  protected readonly error = signal('');

  protected patch(change: Partial<ReturnType<typeof this.model>>): void {
    this.model.update((m) => ({ ...m, ...change }));
  }

  protected setProtocol(value: string | null | undefined): void {
    const protocol = value as HostProtocol;
    const auth = protocol !== 'ssh' && this.model().auth === 'publickey' ? 'password' : this.model().auth;
    this.patch({ protocol, auth, port: defaultPort(protocol) });
  }

  protected async connect(event: Event): Promise<void> {
    event.preventDefault();
    if (this.busy() || this.quickForm().invalid()) return;
    const m = this.model();
    const identity = m.auth === 'identity';
    const key = m.auth === 'publickey';
    this.busy.set(true);
    this.error.set('');
    try {
      const res = await api.quickConnect({
        protocol: m.protocol,
        hostname: m.hostname.trim(),
        port: Number(m.port) || defaultPort(m.protocol),
        ssh_username: identity ? '' : m.username.trim(),
        password: identity || key ? '' : m.password,
        private_key: key ? m.privateKey : '',
        key_passphrase: key ? m.passphrase : '',
        identity_id: identity ? m.identityId : '',
        jump_host_id: m.protocol === 'ssh' ? m.jumpHostId : '',
      });
      this.workspace.addTab({ hostId: res.id, protocol: res.protocol, label: res.label, ephemeral: true });
      this.closed.emit();
    } catch (e) {
      this.error.set(errorMessage(e, 'Could not connect'));
    } finally {
      this.busy.set(false);
    }
  }
}

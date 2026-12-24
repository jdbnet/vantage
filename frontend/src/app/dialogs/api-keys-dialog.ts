import { ChangeDetectionStrategy, Component, computed, inject, output, signal } from '@angular/core';
import { NgIcon, provideIcons } from '@ng-icons/core';
import { lucideCopy, lucideTrash2 } from '@ng-icons/lucide';
import { toast } from '@spartan-ng/brain/sonner';
import { HlmBadgeImports } from '@spartan-ng/helm/badge';
import { HlmButtonImports } from '@spartan-ng/helm/button';
import { HlmCheckboxImports } from '@spartan-ng/helm/checkbox';
import { HlmDialogImports } from '@spartan-ng/helm/dialog';
import { HlmFieldImports } from '@spartan-ng/helm/field';
import { HlmInputImports } from '@spartan-ng/helm/input';
import { HlmSpinnerImports } from '@spartan-ng/helm/spinner';
import { api, type ApiKeyRow, type ApiKeyScopeDef } from '../core/api';
import { errorMessage, toastError } from '../ui/errors';
import { fmtDateTime } from '../ui/format';
import { Prompts } from '../ui/prompts';

const DEFAULT_SCOPE = 'read:hosts';

@Component({
  selector: 'app-api-keys-dialog',
  imports: [
    HlmBadgeImports,
    HlmButtonImports,
    HlmCheckboxImports,
    HlmDialogImports,
    HlmFieldImports,
    HlmInputImports,
    HlmSpinnerImports,
    NgIcon,
  ],
  providers: [provideIcons({ lucideCopy, lucideTrash2 })],
  changeDetection: ChangeDetectionStrategy.OnPush,
  template: `
    <hlm-dialog state="open" (closed)="closed.emit()">
      <hlm-dialog-content *hlmDialogPortal="let ctx" class="max-h-[90dvh] overflow-y-auto sm:max-w-2xl">
        <hlm-dialog-header>
          <h2 hlmDialogTitle>API keys</h2>
          <p hlmDialogDescription>
            For other systems and the desktop app's sync. Send
            <code class="font-mono">Authorization: Bearer &lt;key&gt;</code>, or
            <code class="font-mono">?token=&lt;key&gt;</code> on WebSockets.
          </p>
        </hlm-dialog-header>

        @if (created()) {
          <div class="border-primary grid gap-2 rounded-lg border p-3" role="status">
            <p class="text-sm font-medium">Copy this key now. It will not be shown again.</p>
            <div class="flex items-center gap-2">
              <code class="bg-muted min-w-0 flex-1 rounded p-2 font-mono text-xs break-all">{{ created() }}</code>
              <button hlmBtn size="sm" variant="outline" (click)="copy()"><ng-icon name="lucideCopy" /> Copy</button>
            </div>
          </div>
        }

        @if (loading()) {
          <div class="flex justify-center p-4"><hlm-spinner /></div>
        } @else {
          <ul class="divide-y">
            @for (row of rows(); track row.id) {
              <li class="flex items-start gap-2 py-2">
                <div class="min-w-0 flex-1">
                  <p class="flex items-center gap-2 text-sm font-medium">
                    <span class="truncate">{{ row.label }}</span>
                    <span hlmBadge [variant]="row.revoked_at || row.expired ? 'destructive' : 'secondary'">
                      {{ row.revoked_at ? 'Revoked' : row.expired ? 'Expired' : 'Active' }}
                    </span>
                  </p>
                  <p class="text-muted-foreground font-mono text-xs">{{ row.key_prefix }}… · {{ row.scopes.join(', ') }}</p>
                  <p class="text-muted-foreground text-xs">
                    Expires {{ fmtDateTime(row.expires_at, 'never') }} · Last used {{ fmtDateTime(row.last_used_at, 'never') }}
                  </p>
                </div>
                <button hlmBtn size="icon-sm" variant="ghost" [attr.aria-label]="'Delete ' + row.label" (click)="remove(row)">
                  <ng-icon name="lucideTrash2" />
                </button>
              </li>
            } @empty {
              <li class="text-muted-foreground py-2 text-sm">No API keys yet.</li>
            }
          </ul>
        }

        <form class="grid gap-3 border-t pt-4" (submit)="create($event)">
          <h3 class="text-sm font-medium">Create a key</h3>
          <div hlmField>
            <label hlmFieldLabel for="key-label">Name</label>
            <input hlmInput id="key-label" maxlength="255" placeholder="CI, monitoring, my laptop…" [value]="label()" (input)="label.set($any($event.target).value)" />
          </div>
          <fieldset hlmFieldSet class="gap-2">
            <legend hlmFieldLegend variant="label">What it can do</legend>
            @for (scope of scopes(); track scope.id) {
              <label class="flex items-start gap-2 text-sm">
                <hlm-checkbox [checked]="chosen().includes(scope.id)" (checkedChange)="toggle(scope.id, $event)" />
                <span>
                  <span class="block font-medium">{{ scope.label }}</span>
                  <span class="text-muted-foreground block text-xs">{{ scope.description }}</span>
                </span>
              </label>
            }
          </fieldset>
          <div hlmField>
            <label hlmFieldLabel for="key-expiry">Expiry (optional)</label>
            <input hlmInput id="key-expiry" type="datetime-local" [value]="expires()" (input)="expires.set($any($event.target).value)" />
          </div>
          @if (error()) {
            <p class="text-destructive text-sm" role="alert">{{ error() }}</p>
          }
          <button hlmBtn type="submit" class="justify-self-start" [disabled]="busy() || !valid()">Create key</button>
        </form>
      </hlm-dialog-content>
    </hlm-dialog>
  `,
})
export class ApiKeysDialog {
  readonly closed = output<void>();
  private readonly prompts = inject(Prompts);
  protected readonly fmtDateTime = fmtDateTime;

  protected readonly rows = signal<ApiKeyRow[]>([]);
  protected readonly scopes = signal<ApiKeyScopeDef[]>([]);
  protected readonly loading = signal(true);
  protected readonly label = signal('');
  protected readonly chosen = signal<string[]>([]);
  protected readonly expires = signal('');
  protected readonly created = signal('');
  protected readonly busy = signal(false);
  protected readonly error = signal('');
  protected readonly valid = computed(() => this.label().trim() !== '' && this.chosen().length > 0);

  constructor() {
    void this.load();
  }

  private async load(): Promise<void> {
    try {
      const [scopes, rows] = await Promise.all([api.listApiKeyScopes(), api.listApiKeys()]);
      this.scopes.set(scopes ?? []);
      this.rows.set(rows ?? []);
      if (scopes?.some((s) => s.id === DEFAULT_SCOPE)) this.chosen.set([DEFAULT_SCOPE]);
    } catch (e) {
      this.error.set(errorMessage(e, 'Failed to load API keys'));
    } finally {
      this.loading.set(false);
    }
  }

  protected toggle(id: string, on: boolean): void {
    this.chosen.update((list) => (on ? [...list.filter((s) => s !== id), id] : list.filter((s) => s !== id)));
  }

  protected async create(event: Event): Promise<void> {
    event.preventDefault();
    if (this.busy() || !this.valid()) return;
    this.busy.set(true);
    this.error.set('');
    this.created.set('');
    try {
      const res = await api.createApiKey({
        label: this.label().trim(),
        scopes: this.chosen(),
        ...(this.expires() ? { expires_at: new Date(this.expires()).toISOString() } : {}),
      });
      this.created.set(res.key);
      this.label.set('');
      this.expires.set('');
      this.rows.set(await api.listApiKeys());
    } catch (e) {
      this.error.set(errorMessage(e, 'Failed to create the API key'));
    } finally {
      this.busy.set(false);
    }
  }

  protected async copy(): Promise<void> {
    try {
      await navigator.clipboard.writeText(this.created());
      toast.success('Key copied');
    } catch {
      toast.error('Copy failed. Select the key and copy it yourself.');
    }
  }

  protected async remove(row: ApiKeyRow): Promise<void> {
    const ok = await this.prompts.confirm({
      title: `Delete API key “${row.label}”?`,
      description: 'Anything using it stops working.',
      action: 'Delete key',
      destructive: true,
    });
    if (!ok) return;
    try {
      await api.deleteApiKey(row.id);
      this.rows.set(await api.listApiKeys());
    } catch (e) {
      toastError(e, 'Failed to delete the API key');
    }
  }
}

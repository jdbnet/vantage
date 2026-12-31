import { ChangeDetectionStrategy, Component, computed, effect, inject, input, output, signal, untracked } from '@angular/core';
import { form, FormField, max, min, required } from '@angular/forms/signals';
import { NgIcon, provideIcons } from '@ng-icons/core';
import { lucideCopy, lucideExternalLink, lucideX } from '@ng-icons/lucide';
import { toast } from '@spartan-ng/brain/sonner';
import { HlmButtonImports } from '@spartan-ng/helm/button';
import { HlmDialogImports } from '@spartan-ng/helm/dialog';
import { HlmFieldImports } from '@spartan-ng/helm/field';
import { HlmInputImports } from '@spartan-ng/helm/input';
import { api, type Tunnel } from '../core/api';
import { writeClipboard } from '../core/clipboard';
import { desktopOpenTunnel } from '../core/desktopBridge';
import { WorkspaceStore } from '../state/workspace.store';
import { errorMessage, toastError } from '../ui/errors';

/** Local ports forwarded over one SSH tab's connection. */
@Component({
  selector: 'app-tunnels-dialog',
  imports: [FormField, HlmButtonImports, HlmDialogImports, HlmFieldImports, HlmInputImports, NgIcon],
  providers: [provideIcons({ lucideCopy, lucideExternalLink, lucideX })],
  changeDetection: ChangeDetectionStrategy.OnPush,
  template: `
    <hlm-dialog state="open" (closed)="closed.emit()">
      <hlm-dialog-content *hlmDialogPortal="let ctx" class="max-h-[90dvh] overflow-y-auto">
        <hlm-dialog-header>
          <h2 hlmDialogTitle>Tunnels</h2>
          <p hlmDialogDescription>
            Reach a port on the server from this computer. Tunnels close when the session ends.
          </p>
        </hlm-dialog-header>

        @if (connId()) {
          <form class="grid gap-4" (submit)="add($event)">
            <div class="flex gap-3">
              <div hlmField class="w-28">
                <label hlmFieldLabel for="tn-port">Port</label>
                <input hlmInput id="tn-port" type="number" inputmode="numeric" class="font-mono" placeholder="3000" autofocus [formField]="tunnelForm.port" />
              </div>
              <div hlmField class="flex-1">
                <label hlmFieldLabel for="tn-host">Host, as seen from the server</label>
                <input hlmInput id="tn-host" autocomplete="off" spellcheck="false" class="font-mono" placeholder="localhost" [formField]="tunnelForm.host" />
              </div>
            </div>
            @if (error()) {
              <p class="text-destructive text-sm" role="alert">{{ error() }}</p>
            }
            <hlm-dialog-footer>
              <button hlmBtn type="submit" [disabled]="busy() || tunnelForm().invalid()">
                {{ busy() ? 'Adding…' : 'Add tunnel' }}
              </button>
            </hlm-dialog-footer>
          </form>

          <ul class="divide-y">
            @for (tunnel of tunnels(); track tunnel.id) {
              <li class="flex items-center gap-1 py-2">
                <div class="min-w-0 flex-1">
                  <p class="truncate font-mono text-sm select-text">127.0.0.1:{{ tunnel.local_port }}</p>
                  <p class="text-muted-foreground truncate text-xs">
                    to <span class="font-mono">{{ tunnel.host }}:{{ tunnel.remote_port }}</span>
                  </p>
                </div>
                <button hlmBtn size="icon-sm" variant="ghost" title="Open in browser" [attr.aria-label]="'Open port ' + tunnel.local_port + ' in browser'" (click)="open(tunnel)">
                  <ng-icon name="lucideExternalLink" />
                </button>
                <button hlmBtn size="icon-sm" variant="ghost" title="Copy address" [attr.aria-label]="'Copy address of port ' + tunnel.local_port" (click)="copy(tunnel)">
                  <ng-icon name="lucideCopy" />
                </button>
                <button hlmBtn size="icon-sm" variant="ghost" title="Stop tunnel" [attr.aria-label]="'Stop tunnel on port ' + tunnel.local_port" (click)="stop(tunnel)">
                  <ng-icon name="lucideX" />
                </button>
              </li>
            } @empty {
              <li class="text-muted-foreground py-2 text-sm">No tunnels yet. Enter a port to add one.</li>
            }
          </ul>
        } @else {
          <p class="text-muted-foreground text-sm">The session is not connected. Reconnect it to add a tunnel.</p>
        }
      </hlm-dialog-content>
    </hlm-dialog>
  `,
})
export class TunnelsDialog {
  readonly tabId = input.required<string>();
  readonly closed = output<void>();
  private readonly workspace = inject(WorkspaceStore);

  protected readonly connId = computed(() => this.workspace.connection(this.tabId()));
  protected readonly tunnels = signal<Tunnel[]>([]);
  private readonly model = signal({ port: null as number | null, host: '' });
  protected readonly tunnelForm = form(this.model, (p) => {
    required(p.port);
    min(p.port, 1);
    max(p.port, 65535);
  });
  protected readonly busy = signal(false);
  protected readonly error = signal('');

  constructor() {
    effect(() => {
      const connId = this.connId();
      untracked(() => {
        this.tunnels.set([]);
        this.error.set('');
        if (connId) void this.load(connId);
      });
    });
  }

  private async load(connId: string): Promise<void> {
    try {
      const tunnels = await api.listTunnels(connId);
      if (this.connId() === connId) this.tunnels.set(tunnels);
    } catch (e) {
      this.error.set(errorMessage(e, 'Could not list the tunnels'));
    }
  }

  protected async add(event: Event): Promise<void> {
    event.preventDefault();
    const connId = this.connId();
    const { port, host } = this.model();
    if (!connId || port === null || this.busy() || this.tunnelForm().invalid()) return;
    this.busy.set(true);
    this.error.set('');
    try {
      const { listening } = await api.openTunnel(connId, host.trim(), port);
      if (!listening) {
        toast.warning(`Nothing answered on port ${port} yet. The tunnel is open and will work once something does.`);
      }
      this.model.set({ port: null, host });
      await this.load(connId);
    } catch (e) {
      this.error.set(errorMessage(e, 'Could not add the tunnel'));
    } finally {
      this.busy.set(false);
    }
  }

  protected async open(tunnel: Tunnel): Promise<void> {
    try {
      await desktopOpenTunnel(tunnel.local_port);
    } catch (e) {
      toastError(e, 'Could not open the browser');
    }
  }

  protected async copy(tunnel: Tunnel): Promise<void> {
    await writeClipboard(window, `127.0.0.1:${tunnel.local_port}`);
    toast.success('Address copied');
  }

  protected async stop(tunnel: Tunnel): Promise<void> {
    const connId = this.connId();
    if (!connId) return;
    try {
      await api.closeTunnel(connId, tunnel.id);
    } catch (e) {
      toastError(e, 'Could not stop the tunnel');
    }
    await this.load(connId);
  }
}

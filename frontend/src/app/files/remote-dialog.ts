import { ChangeDetectionStrategy, Component, OnInit, computed, inject, input, output, signal } from '@angular/core';
import { HlmButtonImports } from '@spartan-ng/helm/button';
import { HlmCheckboxImports } from '@spartan-ng/helm/checkbox';
import { HlmDialogImports } from '@spartan-ng/helm/dialog';
import { HlmFieldImports } from '@spartan-ng/helm/field';
import { HlmInputImports } from '@spartan-ng/helm/input';
import { HlmNativeSelectImports } from '@spartan-ng/helm/native-select';
import { HlmTextareaImports } from '@spartan-ng/helm/textarea';
import { api, type HostKeyChallenge, type RemoteInput, type RemoteRow } from '../core/api';
import { errorMessage } from '../ui/errors';
import { Prompts } from '../ui/prompts';

function defaultRemotePort(protocol: string, secure: boolean): number {
  const ports: Record<string, number> = { ftp: 21, smb: 445, nfs: 2049, s3: 443, webdav: secure ? 443 : 80 };
  return ports[protocol] ?? 22;
}

function portIsFixed(protocol: string): boolean {
  return protocol === 's3' || protocol === 'smb' || protocol === 'nfs';
}

/** Asks the user to trust an SFTP remote's host key. True once it is stored. */
export async function trustRemoteKey(prompts: Prompts, key: HostKeyChallenge): Promise<boolean> {
  const changed = key.status === 'mismatch';
  const ok = await prompts.confirm({
    title: changed ? 'Host key has changed' : 'Unknown host key',
    description:
      `${key.hostname}:${key.port} presented ${key.key_type} ${key.fingerprint}.` +
      (changed ? ' It does not match the stored key, which can mean the connection is being intercepted.' : ''),
    action: changed ? 'Replace stored key' : 'Trust',
    destructive: changed,
  });
  if (ok) await api.trustHostKey(key);
  return ok;
}

@Component({
  selector: 'app-remote-dialog',
  imports: [
    HlmButtonImports,
    HlmCheckboxImports,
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
          <h2 hlmDialogTitle>{{ remote() ? 'Edit remote' : 'Add remote' }}</h2>
          <p hlmDialogDescription>File storage you can browse and copy to.</p>
        </hlm-dialog-header>
        <form class="grid gap-4" (submit)="save($event)">
          <div hlmField>
            <label hlmFieldLabel for="rm-label">Name</label>
            <input hlmInput id="rm-label" autocomplete="off" autofocus [value]="model().label" (input)="patch({ label: $any($event.target).value })" />
          </div>
          <div hlmField>
            <label hlmFieldLabel for="rm-protocol">Protocol</label>
            <hlm-native-select selectId="rm-protocol" class="w-full" [value]="model().protocol" (valueChange)="setProtocol($event)">
              @for (p of protocols(); track p) {
                <option [value]="p" [selected]="p === model().protocol">{{ p.toUpperCase() }}</option>
              }
            </hlm-native-select>
          </div>
          <div class="flex gap-2">
            <div hlmField class="flex-1">
              <label hlmFieldLabel for="rm-host">Host</label>
              <input hlmInput id="rm-host" autocomplete="off" spellcheck="false" [value]="model().host" (input)="patch({ host: $any($event.target).value })" />
            </div>
            @if (!fixedPort()) {
              <div hlmField class="w-24">
                <label hlmFieldLabel for="rm-port">Port</label>
                <input hlmInput id="rm-port" type="number" [value]="model().port" (input)="patch({ port: +$any($event.target).value })" />
              </div>
            }
          </div>
          @if (model().protocol !== 'nfs') {
            <div hlmField>
              <label hlmFieldLabel for="rm-user">Username</label>
              <input hlmInput id="rm-user" autocomplete="off" spellcheck="false" [value]="model().username" (input)="patch({ username: $any($event.target).value })" />
            </div>
            @if (model().protocol === 'sftp') {
              <label class="flex items-center gap-2 text-sm">
                <hlm-checkbox [checked]="!!model().sftp_key_auth" (checkedChange)="patch({ sftp_key_auth: $event, secret: '' })" />
                Sign in with a private key
              </label>
            }
            @if (model().protocol === 'sftp' && model().sftp_key_auth) {
              <div hlmField>
                <label hlmFieldLabel for="rm-key">Private key</label>
                <textarea hlmTextarea id="rm-key" rows="5" class="font-mono text-xs" [placeholder]="remote() ? 'Leave blank to keep the saved key' : ''" [value]="model().secret" (input)="patch({ secret: $any($event.target).value })"></textarea>
              </div>
              <div hlmField>
                <label hlmFieldLabel for="rm-passphrase">Key passphrase</label>
                <input hlmInput id="rm-passphrase" type="password" autocomplete="new-password" [value]="model().passphrase" (input)="patch({ passphrase: $any($event.target).value })" />
              </div>
            } @else {
              <div hlmField>
                <label hlmFieldLabel for="rm-secret">{{ model().protocol === 's3' ? 'Secret access key' : 'Password' }}</label>
                <input hlmInput id="rm-secret" type="password" autocomplete="new-password" [placeholder]="remote() ? 'Leave blank to keep the saved secret' : ''" [value]="model().secret" (input)="patch({ secret: $any($event.target).value })" />
              </div>
            }
          }
          @if (pathLabel(); as label) {
            <div hlmField>
              <label hlmFieldLabel for="rm-bucket">{{ label }}</label>
              <input hlmInput id="rm-bucket" autocomplete="off" [value]="model().bucket" (input)="patch({ bucket: $any($event.target).value })" />
            </div>
          }
          @if (model().protocol === 's3') {
            <div hlmField>
              <label hlmFieldLabel for="rm-region">Region</label>
              <input hlmInput id="rm-region" placeholder="us-east-1" [value]="model().region" (input)="patch({ region: $any($event.target).value })" />
            </div>
            <label class="flex items-center gap-2 text-sm">
              <hlm-checkbox [checked]="!!model().path_style" (checkedChange)="patch({ path_style: $event })" />
              Path-style URLs (R2 and other S3-compatible stores)
            </label>
          }
          @if (model().protocol === 'ftp' || model().protocol === 'webdav') {
            <label class="flex items-center gap-2 text-sm">
              <hlm-checkbox [checked]="!!model().secure" (checkedChange)="setSecure($event)" />
              {{ model().protocol === 'ftp' ? 'Explicit TLS' : 'HTTPS' }}
            </label>
          }
          @if (model().protocol === 'nfs') {
            <p class="text-muted-foreground text-sm">Renaming is not supported over NFS.</p>
          }
          @if (note(); as n) {
            <p class="text-sm" [class.text-destructive]="!n.ok" role="status">{{ n.text }}</p>
          }
          <hlm-dialog-footer>
            <button hlmBtn type="button" variant="outline" (click)="closed.emit()">Cancel</button>
            <button hlmBtn type="button" variant="secondary" [disabled]="busy()" (click)="test()">Test</button>
            <button hlmBtn type="submit" [disabled]="busy() || !model().label.trim()">Save</button>
          </hlm-dialog-footer>
        </form>
      </hlm-dialog-content>
    </hlm-dialog>
  `,
})
export class RemoteDialog implements OnInit {
  readonly remote = input<RemoteRow | null>(null);
  readonly protocols = input.required<string[]>();
  readonly closed = output<void>();
  readonly saved = output<void>();

  private readonly prompts = inject(Prompts);

  protected readonly model = signal<RemoteInput>({
    label: '',
    protocol: 'sftp',
    host: '',
    port: 22,
    bucket: '',
    region: '',
    path_style: false,
    secure: false,
    username: '',
    sftp_key_auth: false,
    secret: '',
    passphrase: '',
  });
  protected readonly busy = signal(false);
  protected readonly note = signal<{ ok: boolean; text: string } | null>(null);
  protected readonly fixedPort = computed(() => portIsFixed(this.model().protocol));
  protected readonly pathLabel = computed(() => {
    const labels: Record<string, string> = {
      smb: 'Share',
      nfs: 'Export path',
      sftp: 'Remote path (optional)',
      s3: 'Bucket',
    };
    return labels[this.model().protocol] ?? null;
  });

  ngOnInit(): void {
    const row = this.remote();
    if (!row) return;
    const fallback = defaultRemotePort(row.protocol, !!row.secure);
    this.patch({
      id: row.id,
      label: row.label,
      protocol: row.protocol,
      host: row.host ?? '',
      port: portIsFixed(row.protocol) ? fallback : row.port || fallback,
      bucket: row.bucket ?? '',
      region: row.region ?? '',
      path_style: !!row.path_style,
      secure: !!row.secure,
      username: row.username ?? '',
      sftp_key_auth: !!row.sftp_key_auth,
    });
  }

  protected patch(change: Partial<RemoteInput>): void {
    this.model.update((m) => ({ ...m, ...change }));
  }

  protected setProtocol(value: string | null | undefined): void {
    const protocol = value ?? 'sftp';
    this.patch({ protocol, port: defaultRemotePort(protocol, !!this.model().secure) });
  }

  protected setSecure(secure: boolean): void {
    const { protocol, port } = this.model();
    const standard = !port || port === 80 || port === 443;
    this.patch({ secure, ...(protocol === 'webdav' && standard ? { port: secure ? 443 : 80 } : {}) });
  }

  private body(): RemoteInput {
    const m = this.model();
    return portIsFixed(m.protocol) || !m.port
      ? { ...m, port: defaultRemotePort(m.protocol, !!m.secure) }
      : { ...m };
  }

  /** Runs a request, offering to trust an unknown host key and trying once more. */
  private async attempt(action: () => Promise<unknown>, failure: string): Promise<boolean> {
    this.busy.set(true);
    this.note.set(null);
    try {
      try {
        await action();
      } catch (e) {
        const key = (e as { hostKey?: HostKeyChallenge }).hostKey;
        if (!key || !(await trustRemoteKey(this.prompts, key))) throw e;
        await action();
      }
      return true;
    } catch (e) {
      this.note.set({ ok: false, text: errorMessage(e, failure) });
      return false;
    } finally {
      this.busy.set(false);
    }
  }

  protected async test(): Promise<void> {
    if (await this.attempt(() => api.testRemote(this.body()), 'Test failed')) {
      this.note.set({ ok: true, text: 'Connection succeeded' });
    }
  }

  protected async save(event: Event): Promise<void> {
    event.preventDefault();
    const body = this.body();
    const ok = await this.attempt(
      () => (body.id ? api.updateRemote(body.id, body) : api.createRemote(body)),
      'Could not save the remote',
    );
    if (ok) {
      this.saved.emit();
      this.closed.emit();
    }
  }
}

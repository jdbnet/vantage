import { ChangeDetectionStrategy, Component, OnInit, computed, inject, input, output, signal } from '@angular/core';
import { form, FormField, required } from '@angular/forms/signals';
import { toast } from '@spartan-ng/brain/sonner';
import { HlmButtonImports } from '@spartan-ng/helm/button';
import { HlmDialogImports } from '@spartan-ng/helm/dialog';
import { HlmFieldImports } from '@spartan-ng/helm/field';
import { HlmInputImports } from '@spartan-ng/helm/input';
import { HlmNativeSelectImports } from '@spartan-ng/helm/native-select';
import { HlmSpinnerImports } from '@spartan-ng/helm/spinner';
import { HlmTextareaImports } from '@spartan-ng/helm/textarea';
import { HlmToggleGroupImports } from '@spartan-ng/helm/toggle-group';
import { api, type HostProtocol, type HostRow } from '../core/api';
import { InventoryStore } from '../state/inventory.store';
import { WorkspaceStore } from '../state/workspace.store';
import { errorMessage } from '../ui/errors';
import { defaultPort, parseTags } from './host-fields';

interface HostModel {
  label: string;
  protocol: HostProtocol;
  hostname: string;
  port: number;
  tags: string;
  folderId: string;
  jumpHostId: string;
  credentials: 'identity' | 'inline';
  identityId: string;
  authType: 'password' | 'publickey';
  username: string;
  domain: string;
  password: string;
  privateKey: string;
  passphrase: string;
}

/** Add, edit or duplicate a saved host. */
@Component({
  selector: 'app-host-dialog',
  imports: [
    FormField,
    HlmButtonImports,
    HlmDialogImports,
    HlmFieldImports,
    HlmInputImports,
    HlmNativeSelectImports,
    HlmSpinnerImports,
    HlmTextareaImports,
    HlmToggleGroupImports,
  ],
  changeDetection: ChangeDetectionStrategy.OnPush,
  templateUrl: './host-dialog.html',
})
export class HostDialog implements OnInit {
  readonly host = input<HostRow>();
  readonly copyOf = input<HostRow>();
  readonly closed = output<void>();

  protected readonly inventory = inject(InventoryStore);
  private readonly workspace = inject(WorkspaceStore);

  protected readonly model = signal<HostModel>({
    label: '',
    protocol: 'ssh',
    hostname: '',
    port: 22,
    tags: '',
    folderId: '',
    jumpHostId: '',
    credentials: 'identity',
    identityId: '',
    authType: 'password',
    username: '',
    domain: '',
    password: '',
    privateKey: '',
    passphrase: '',
  });

  /** True when a blank secret field keeps what the server already stores. */
  protected readonly keepsSecret = computed(() => {
    const host = this.host();
    return Boolean(host) && host!.identity_id === null && host!.identity_auth_type === this.effectiveAuth();
  });
  private readonly effectiveAuth = computed(() =>
    this.model().protocol === 'ssh' ? this.model().authType : 'password',
  );

  protected readonly hostForm = form(this.model, (p) => {
    required(p.label);
    required(p.hostname);
    required(p.identityId, { when: ({ valueOf }) => valueOf(p.credentials) === 'identity' });
    required(p.username, {
      when: ({ valueOf }) => valueOf(p.credentials) === 'inline' && valueOf(p.protocol) !== 'vnc',
    });
    required(p.password, {
      when: ({ valueOf }) =>
        valueOf(p.credentials) === 'inline' &&
        (valueOf(p.protocol) !== 'ssh' || valueOf(p.authType) === 'password') &&
        !this.keepsSecret(),
    });
    required(p.privateKey, {
      when: ({ valueOf }) =>
        valueOf(p.credentials) === 'inline' &&
        valueOf(p.protocol) === 'ssh' &&
        valueOf(p.authType) === 'publickey' &&
        !this.keepsSecret(),
    });
  });

  protected readonly jumpHosts = computed(() =>
    this.inventory.hosts().filter((h) => h.protocol === 'ssh' && h.id !== this.host()?.id),
  );
  protected readonly unusedTags = computed(() => {
    const used = new Set(parseTags(this.model().tags));
    return this.inventory.tags().filter((t) => !used.has(t)).slice(0, 12);
  });

  protected readonly busy = signal(false);
  protected readonly error = signal('');

  ngOnInit(): void {
    const source = this.host() ?? this.copyOf();
    const identityId = this.inventory.identities()[0]?.id ?? '';
    if (!source) {
      this.patch({ identityId, folderId: this.inventory.folderId() ?? '' });
      return;
    }
    const inline = source.identity_id === null;
    this.patch({
      label: this.copyOf() ? `${source.label} copy` : source.label,
      protocol: source.protocol || 'ssh',
      hostname: source.hostname,
      port: source.port,
      tags: (source.tags ?? []).join(', '),
      folderId: source.folder_id ?? '',
      jumpHostId: source.jump_host_id ?? '',
      credentials: inline ? 'inline' : 'identity',
      identityId: source.identity_id ?? identityId,
      authType: source.identity_auth_type === 'publickey' ? 'publickey' : 'password',
      username: inline ? (source.ssh_username ?? '') : '',
    });
  }

  protected patch(change: Partial<HostModel>): void {
    this.model.update((m) => ({ ...m, ...change }));
  }

  protected setProtocol(value: string | null | undefined): void {
    const protocol = value as HostProtocol;
    this.patch({ protocol, port: defaultPort(protocol) });
  }

  protected addTag(tag: string): void {
    this.patch({ tags: [...parseTags(this.model().tags), tag].join(', ') });
  }

  protected async save(event: Event): Promise<void> {
    event.preventDefault();
    if (this.busy() || this.hostForm().invalid()) return;
    const m = this.model();
    const body: Record<string, unknown> = {
      label: m.label.trim(),
      hostname: m.hostname.trim(),
      port: Number(m.port) || defaultPort(m.protocol),
      protocol: m.protocol,
      folder_id: m.folderId || null,
      jump_host_id: m.protocol === 'ssh' ? m.jumpHostId || null : null,
      tags: parseTags(m.tags),
    };
    if (m.credentials === 'identity') {
      body['identity_id'] = m.identityId;
    } else {
      const auth = m.protocol === 'ssh' ? m.authType : 'password';
      Object.assign(body, {
        use_inline_identity: true,
        auth_type: auth,
        ssh_username: m.username.trim(),
        domain: m.protocol === 'rdp' ? m.domain.trim() || undefined : undefined,
      });
      if (auth === 'password') body['password'] = m.password;
      else {
        body['private_key'] = m.privateKey;
        if (m.passphrase) body['key_passphrase'] = m.passphrase;
      }
    }
    this.busy.set(true);
    this.error.set('');
    try {
      const host = this.host();
      if (host) await api.patchHost(host.id, body);
      else await api.createHost(body);
      toast.success(host ? 'Host saved' : 'Host added');
      this.closed.emit();
      await this.inventory.refresh();
    } catch (e) {
      this.error.set(errorMessage(e, 'Could not save the host'));
    } finally {
      this.busy.set(false);
    }
  }

  protected newIdentity(): void {
    this.workspace.openDialog({ type: 'identity' });
  }
}

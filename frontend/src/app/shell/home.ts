import { ChangeDetectionStrategy, Component, DestroyRef, computed, effect, inject, signal, untracked } from '@angular/core';
import { NgIcon, provideIcons } from '@ng-icons/core';
import {
  lucideActivity,
  lucideFolderTree,
  lucideKeyRound,
  lucideMonitor,
  lucidePlus,
  lucideSearch,
  lucideServer,
  lucideSquareTerminal,
  lucideTerminal,
  lucideZap,
} from '@ng-icons/lucide';
import { HlmBadgeImports } from '@spartan-ng/helm/badge';
import { HlmButtonImports } from '@spartan-ng/helm/button';
import { HlmCardImports } from '@spartan-ng/helm/card';
import { HlmEmptyImports } from '@spartan-ng/helm/empty';
import { HlmInputImports } from '@spartan-ng/helm/input';
import { HlmTableImports } from '@spartan-ng/helm/table';
import { api, type ConnectionAuditRow, type HostRow } from '../core/api';
import { AppStore } from '../state/app.store';
import { InventoryStore, matchesHost } from '../state/inventory.store';
import { WorkspaceStore } from '../state/workspace.store';

const RELATIVE = new Intl.RelativeTimeFormat(undefined, { numeric: 'auto', style: 'short' });

function ago(value: string | null | undefined, now: number): string {
  const then = Date.parse(value ?? '');
  if (!then) return 'Never';
  // A time just recorded can be slightly ahead of the last tick.
  const seconds = Math.round(Math.min(then - now, 0) / 1000);
  const steps = [
    ['second', 60],
    ['minute', 60],
    ['hour', 24],
    ['day', 30],
    ['month', 12],
  ] as const;
  let amount = seconds;
  for (const [unit, size] of steps) {
    if (Math.abs(amount) < size) return RELATIVE.format(Math.round(amount), unit);
    amount /= size;
  }
  return RELATIVE.format(Math.round(amount), 'year');
}

/** The overview shown when no session is on screen. */
@Component({
  selector: 'app-home',
  imports: [
    HlmBadgeImports,
    HlmButtonImports,
    HlmCardImports,
    HlmEmptyImports,
    HlmInputImports,
    HlmTableImports,
    NgIcon,
  ],
  providers: [
    provideIcons({
      lucideActivity,
      lucideFolderTree,
      lucideKeyRound,
      lucideMonitor,
      lucidePlus,
      lucideSearch,
      lucideServer,
      lucideSquareTerminal,
      lucideTerminal,
      lucideZap,
    }),
  ],
  changeDetection: ChangeDetectionStrategy.OnPush,
  host: { class: '@container/main block overflow-y-auto' },
  templateUrl: './home.html',
})
export class Home {
  protected readonly inventory = inject(InventoryStore);
  protected readonly workspace = inject(WorkspaceStore);
  protected readonly app = inject(AppStore);
  /** Ticks so that relative times stay current. */
  private readonly now = signal(Date.now());

  protected readonly filter = signal('');
  protected readonly audit = signal<ConnectionAuditRow[]>([]);

  protected readonly rows = computed(() => {
    return this.inventory
      .hosts()
      .filter((h) => matchesHost(h, this.filter()))
      .sort(
        (a, b) =>
          (Date.parse(b.last_connected_at ?? '') || 0) - (Date.parse(a.last_connected_at ?? '') || 0) ||
          a.label.localeCompare(b.label),
      );
  });

  protected readonly health = computed(() => {
    const hosts = this.inventory.hosts();
    const states = hosts.map((h) => this.inventory.reachability(h.id));
    const up = states.filter((s) => s === 'up').length;
    const down = states.filter((s) => s === 'down').length;
    const total = hosts.length || 1;
    return { total: hosts.length, up, down, upPct: (up / total) * 100, downPct: (down / total) * 100 };
  });

  protected readonly protocols = computed(() => {
    const hosts = this.inventory.hosts();
    return (
      [
        ['ssh', 'SSH', 'bg-chart-1'],
        ['rdp', 'RDP', 'bg-chart-2'],
        ['vnc', 'VNC', 'bg-chart-3'],
      ] as const
    ).map(([id, label, color]) => {
      const count = hosts.filter((h) => h.protocol === id).length;
      return { label, color, count, pct: (count / (hosts.length || 1)) * 100 };
    });
  });

  /** The connection log when the server keeps one, otherwise when each host was last used. */
  protected readonly activity = computed(() => {
    if (this.app.auditEnabled() && this.audit().length) {
      return this.audit().map((a) => ({
        key: String(a.id),
        hostId: a.host_id,
        label: a.host_label,
        detail: a.ended_at ? duration(a.duration_seconds) : 'Connected now',
        when: this.ago(a.started_at),
      }));
    }
    return this.inventory.recentHosts().map((h) => ({
      key: h.id,
      hostId: h.id,
      label: h.label,
      detail: `${h.protocol.toUpperCase()} · ${h.hostname}`,
      when: this.ago(h.last_connected_at),
    }));
  });

  constructor() {
    this.inventory.watchAll(true);
    const tick = window.setInterval(() => this.now.set(Date.now()), 5000);
    inject(DestroyRef).onDestroy(() => {
      window.clearInterval(tick);
      this.inventory.watchAll(false);
    });
    effect(() => {
      this.inventory.activity();
      if (!this.app.auditEnabled()) return;
      untracked(() => void this.loadAudit());
    });
  }

  protected ago(value: string | null | undefined): string {
    return ago(value, this.now());
  }

  protected connect(hostId: string | null): void {
    const host = this.inventory.hosts().find((h) => h.id === hostId);
    if (host) this.workspace.openHost(host);
  }

  protected folder(host: HostRow): string {
    return this.inventory.folderPath(host.folder_id);
  }

  private async loadAudit(): Promise<void> {
    try {
      this.audit.set((await api.listConnectionAudit(6)) ?? []);
    } catch {
      this.audit.set([]);
    }
  }
}

function duration(seconds: number | null): string {
  if (seconds === null) return 'Ended';
  if (seconds < 60) return `${seconds}s session`;
  if (seconds < 3600) return `${Math.round(seconds / 60)} min session`;
  return `${(seconds / 3600).toFixed(1)} h session`;
}

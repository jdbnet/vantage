import { Injectable, computed, inject, signal } from '@angular/core';
import { api, setSignedOutHandler, type Settings, type VaultState } from '../core/api';
import { isDesktopShell } from '../core/api';
import { applyAccent } from '../core/theme';
import { Prompts } from '../ui/prompts';

/** Who is signed in, what kind of node this is, and its settings. */
@Injectable({ providedIn: 'root' })
export class AppStore {
  private readonly prompts = inject(Prompts);

  readonly checking = signal(true);
  readonly loggedIn = signal(false);
  readonly needsSetup = signal(false);
  readonly version = signal('');
  readonly auditEnabled = signal(false);
  readonly settings = signal<Settings | null>(null);
  private readonly mode = signal('');
  /** Set when the server could not be reached at start-up. */
  readonly offline = signal(false);

  readonly desktop = computed(() => this.mode() === 'desktop' || isDesktopShell());

  constructor() {
    setSignedOutHandler(() => {
      if (!this.loggedIn()) return;
      this.prompts.cancel();
      this.signedOut();
    });
  }

  async load(): Promise<void> {
    this.checking.set(true);
    this.offline.set(false);
    try {
      const me = await api.me();
      if (me.mode) this.mode.set(me.mode);
      this.version.set(me.app_version ?? '');
      this.auditEnabled.set(me.audit_log_enabled ?? false);
      this.needsSetup.set(Boolean(me.needs_setup));
      applyAccent(me.accent_color);
      this.loggedIn.set(me.logged_in);
    } catch {
      this.offline.set(true);
      this.loggedIn.set(false);
    } finally {
      this.checking.set(false);
    }
  }

  async refreshSettings(): Promise<Settings> {
    const settings = await api.getSettings();
    this.applySettings(settings);
    return settings;
  }

  applySettings(settings: Settings): void {
    this.settings.set(settings);
    if (settings.mode) this.mode.set(settings.mode);
    this.auditEnabled.set(settings.audit_log_enabled);
    applyAccent(settings.accent_color);
  }

  async logout(): Promise<void> {
    try {
      await api.logout();
    } finally {
      this.signedOut();
    }
  }

  private signedOut(): void {
    this.settings.set(null);
    this.loggedIn.set(false);
  }

  async vaultSwitched(state: VaultState): Promise<void> {
    this.settings.set(null);
    this.loggedIn.set(false);
    applyAccent(state.accent_color);
    await this.load();
  }
}

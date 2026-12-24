import {
  afterNextRender,
  ChangeDetectionStrategy,
  Component,
  computed,
  DestroyRef,
  ElementRef,
  inject,
  Injector,
  linkedSignal,
  output,
  signal,
  viewChild,
} from '@angular/core';
import { form, FormField } from '@angular/forms/signals';
import { NgIcon, provideIcons } from '@ng-icons/core';
import {
  lucideCloud,
  lucideCopy,
  lucideDownload,
  lucideHardDrive,
  lucideMonitor,
  lucideMoon,
  lucidePalette,
  lucidePlug,
  lucideServer,
  lucideShieldCheck,
  lucideSquareTerminal,
  lucideSun,
  lucideUpload,
  lucideX,
} from '@ng-icons/lucide';
import { toast } from '@spartan-ng/brain/sonner';
import { HlmButtonImports } from '@spartan-ng/helm/button';
import { HlmCheckboxImports } from '@spartan-ng/helm/checkbox';
import { HlmDialogImports } from '@spartan-ng/helm/dialog';
import { HlmFieldImports } from '@spartan-ng/helm/field';
import { HlmInputImports } from '@spartan-ng/helm/input';
import { HlmNativeSelectImports } from '@spartan-ng/helm/native-select';
import { HlmSpinnerImports } from '@spartan-ng/helm/spinner';
import { HlmSwitchImports } from '@spartan-ng/helm/switch';
import { HlmTabsImports } from '@spartan-ng/helm/tabs';
import { api, type CheckReport, withAuthQuery } from '../../core/api';
import { writeClipboard } from '../../core/clipboard';
import { contrast, parseHex } from '../../core/color';
import { saveRemoteFile } from '../../core/download';
import {
  BUILT_IN_FONT,
  DEFAULT_FONT_STACK,
  FONT_SIZES,
  fontStack,
  installedFonts,
  primaryFont,
  SYSTEM_FONT,
} from '../../core/fonts';
import { applyAccent, DEFAULT_ACCENT, normalizeAccent, Theme } from '../../core/theme';
import { TERMINAL_THEMES, terminalTheme } from '../../session/terminal-themes';
import { AppStore } from '../../state/app.store';
import { InventoryStore } from '../../state/inventory.store';
import { syncView } from '../../state/sync-view';
import { ColorPicker, type Swatch } from '../../ui/color-picker';
import { errorMessage, toastError } from '../../ui/errors';
import { fmtDateTime } from '../../ui/format';
import { Prompts } from '../../ui/prompts';
import { CheckResults, type CheckState, NOT_CHECKED } from './check-results';
import { guacdSetup } from './guacd-setup';

type TabId = 'appearance' | 'terminal' | 'desktop' | 'sync' | 'server' | 'security' | 'backup';

const ACCENTS: Swatch[] = [
  { name: 'Emerald', value: DEFAULT_ACCENT },
  { name: 'Teal', value: '#14b8c4' },
  { name: 'Blue', value: '#3b82f6' },
  { name: 'Indigo', value: '#6366f1' },
  { name: 'Violet', value: '#a855f7' },
  { name: 'Pink', value: '#ec4899' },
  { name: 'Red', value: '#ef4444' },
  { name: 'Orange', value: '#f97316' },
  { name: 'Amber', value: '#eab308' },
  { name: 'Slate', value: '#64748b' },
];

const THEME_NAMES: Record<string, string> = {
  default: 'Default dark',
  light: 'Light',
  solarized: 'Solarized',
};

/** Which form fields live on which tab, to mark tabs holding unsaved changes. */
const TAB_FIELDS: Partial<Record<TabId, string[]>> = {
  appearance: ['accent_color'],
  terminal: ['terminal_theme', 'terminal_font_family', 'terminal_font_size'],
  desktop: ['guacd_addr', 'shared_files_dir', 'guacd_drive_path'],
  sync: ['sync_url', 'sync_api_key'],
  server: ['listen_addr'],
  security: ['audit_log_enabled'],
};

@Component({
  selector: 'app-settings-dialog',
  imports: [
    CheckResults,
    ColorPicker,
    FormField,
    NgIcon,
    HlmButtonImports,
    HlmCheckboxImports,
    HlmDialogImports,
    HlmFieldImports,
    HlmInputImports,
    HlmNativeSelectImports,
    HlmSpinnerImports,
    HlmSwitchImports,
    HlmTabsImports,
  ],
  providers: [
    provideIcons({
      lucideCloud,
      lucideCopy,
      lucideDownload,
      lucideHardDrive,
      lucideMonitor,
      lucideMoon,
      lucidePalette,
      lucidePlug,
      lucideServer,
      lucideShieldCheck,
      lucideSquareTerminal,
      lucideSun,
      lucideUpload,
      lucideX,
    }),
  ],
  changeDetection: ChangeDetectionStrategy.OnPush,
  templateUrl: './settings-dialog.html',
})
export class SettingsDialog {
  readonly closed = output<void>();

  protected readonly app = inject(AppStore);
  protected readonly inventory = inject(InventoryStore);
  protected readonly theme = inject(Theme);
  private readonly prompts = inject(Prompts);
  private readonly injector = inject(Injector);
  private readonly tabList = viewChild<ElementRef<HTMLElement>>('tabList');

  protected readonly accents = ACCENTS;
  protected readonly themes = Object.entries(TERMINAL_THEMES).map(([id, colors]) => ({
    id,
    name: THEME_NAMES[id] ?? id,
    colors,
  }));
  protected readonly fmtDateTime = fmtDateTime;

  protected readonly tabs = computed(() => {
    const desktop = this.app.desktop();
    const tabs: { id: TabId; label: string; icon: string }[] = [
      { id: 'appearance', label: 'Appearance', icon: 'lucidePalette' },
      { id: 'terminal', label: 'Terminal', icon: 'lucideSquareTerminal' },
      { id: 'desktop', label: 'Remote desktop', icon: 'lucideMonitor' },
      desktop
        ? { id: 'sync', label: 'Sync', icon: 'lucideCloud' }
        : { id: 'server', label: 'Server', icon: 'lucideServer' },
      { id: 'security', label: 'Security', icon: 'lucideShieldCheck' },
      { id: 'backup', label: 'Backup', icon: 'lucideHardDrive' },
    ];
    return tabs;
  });
  protected readonly tab = signal<string>('appearance');

  /** The tab list runs down the side where there is room for it. */
  private readonly wideQuery = window.matchMedia('(min-width: 40rem)');
  protected readonly wide = signal(this.wideQuery.matches);

  protected readonly model = signal({
    listen_addr: '',
    guacd_addr: '',
    shared_files_dir: '',
    guacd_drive_path: '',
    terminal_theme: 'default',
    terminal_font_family: DEFAULT_FONT_STACK,
    terminal_font_size: 14,
    accent_color: DEFAULT_ACCENT,
    sync_url: '',
    sync_api_key: '',
    audit_log_enabled: false,
  });
  protected readonly settingsForm = form(this.model);
  private readonly saved = signal(this.model());
  protected readonly removeSyncKey = signal(false);
  protected readonly loaded = signal(false);
  protected readonly busy = signal(false);
  protected readonly error = signal('');
  protected readonly sync = computed(() => syncView(this.inventory.syncStatus()));

  private readonly changed = computed(() => {
    const now: Record<string, unknown> = this.model();
    const before: Record<string, unknown> = this.saved();
    const keys = new Set(Object.keys(now).filter((key) => now[key] !== before[key]));
    if (this.removeSyncKey()) keys.add('sync_api_key');
    return keys;
  });
  protected readonly dirty = computed(() => this.changed().size > 0);

  protected readonly preview = computed(() => {
    const m = this.model();
    return {
      colors: terminalTheme(m.terminal_theme),
      font: m.terminal_font_family || DEFAULT_FONT_STACK,
      size: m.terminal_font_size || 14,
    };
  });
  protected readonly fontSizes = FONT_SIZES;
  private readonly installed = installedFonts();
  protected readonly fontName = computed(() =>
    primaryFont(this.model().terminal_font_family || DEFAULT_FONT_STACK),
  );
  protected readonly fonts = computed(() => {
    const options = [
      { name: BUILT_IN_FONT, label: `${BUILT_IN_FONT} (built in)` },
      ...this.installed.map((name) => ({ name, label: name })),
      { name: SYSTEM_FONT, label: 'System default' },
    ];
    // A font chosen on another device stays selected rather than being swapped.
    const saved = primaryFont(this.saved().terminal_font_family || DEFAULT_FONT_STACK);
    if (!options.some((o) => o.name === saved)) {
      options.push({ name: saved, label: `${saved} (not on this device)` });
    }
    return options;
  });
  protected readonly accent = computed(() => normalizeAccent(this.model().accent_color));
  protected readonly accentWarning = computed(() => {
    const background = this.theme.dark() ? '#18181b' : '#ffffff';
    return contrast(this.accent(), background) < 2.2;
  });

  // Results describe the values that were tested, so editing those clears them.
  protected readonly guacdCheck = linkedSignal<string, CheckState>({
    source: () => this.model().guacd_addr,
    computation: () => NOT_CHECKED,
  });
  protected readonly sharedCheck = linkedSignal<string, CheckState>({
    source: () => {
      const m = this.model();
      return `${m.guacd_addr}|${m.shared_files_dir}|${m.guacd_drive_path}`;
    },
    computation: () => NOT_CHECKED,
  });
  protected readonly setup = computed(() => {
    const m = this.model();
    return guacdSetup({
      desktop: this.app.desktop(),
      runAs: this.app.settings()?.run_as ?? '',
      sharedDir: m.shared_files_dir,
      drivePath: m.guacd_drive_path,
    });
  });

  private readonly passwordModel = signal({ current: '', next: '', confirm: '' });
  protected readonly passwordForm = form(this.passwordModel);
  protected readonly passwordError = signal('');
  protected readonly passwordBusy = signal(false);

  constructor() {
    const onResize = (e: MediaQueryListEvent) => this.wide.set(e.matches);
    this.wideQuery.addEventListener('change', onResize);
    inject(DestroyRef).onDestroy(() => this.wideQuery.removeEventListener('change', onResize));
    void this.load();
  }

  private async load(): Promise<void> {
    try {
      const s = await this.app.refreshSettings();
      this.model.set({
        listen_addr: s.listen_addr ?? '',
        guacd_addr: s.guacd_addr ?? '',
        shared_files_dir: s.shared_files_dir ?? '',
        guacd_drive_path: s.guacd_drive_path ?? '',
        terminal_theme: s.terminal_theme || 'default',
        terminal_font_family: s.terminal_font_family ?? '',
        terminal_font_size: s.terminal_font_size || 14,
        accent_color: normalizeAccent(s.accent_color),
        sync_url: s.sync_url ?? '',
        sync_api_key: '',
        audit_log_enabled: s.audit_log_enabled,
      });
      this.saved.set(this.model());
      this.loaded.set(true);
      // Until now the close button was the only thing that could take focus.
      afterNextRender(
        () =>
          this.tabList()
            ?.nativeElement.querySelector<HTMLElement>('[aria-selected="true"]')
            ?.focus({ focusVisible: false } as FocusOptions),
        { injector: this.injector },
      );
    } catch (e) {
      this.error.set(errorMessage(e, 'Failed to load settings'));
    }
  }

  protected tabChanged(id: TabId): boolean {
    return (TAB_FIELDS[id] ?? []).some((field) => this.changed().has(field));
  }

  protected setFont(name: string | null | undefined): void {
    if (name) this.model.update((m) => ({ ...m, terminal_font_family: fontStack(name) }));
  }

  protected setFontSize(size: string | null | undefined): void {
    if (size) this.model.update((m) => ({ ...m, terminal_font_size: Number(size) }));
  }

  protected setTerminalTheme(id: string): void {
    this.model.update((m) => ({ ...m, terminal_theme: id }));
  }

  /** Shows the colour as it is picked; closing without saving puts it back. */
  protected setAccent(value: string): void {
    const hex = parseHex(value) ?? DEFAULT_ACCENT;
    this.model.update((m) => ({ ...m, accent_color: hex }));
    applyAccent(hex);
  }

  protected setAudit(on: boolean): void {
    this.model.update((m) => ({ ...m, audit_log_enabled: on }));
  }

  protected setDark(dark: boolean): void {
    if (this.theme.dark() !== dark) this.theme.toggle();
  }

  protected testGuacd(): Promise<void> {
    const { guacd_addr } = this.model();
    return this.check(this.guacdCheck, () => api.testGuacd({ guacd_addr }));
  }

  protected testShared(): Promise<void> {
    const { guacd_addr, shared_files_dir, guacd_drive_path } = this.model();
    const draft = this.app.desktop()
      ? { guacd_addr }
      : { guacd_addr, shared_files_dir, guacd_drive_path };
    return this.check(this.sharedCheck, () => api.testShared(draft));
  }

  private async check(
    state: ReturnType<typeof signal<CheckState>>,
    run: () => Promise<CheckReport>,
  ): Promise<void> {
    if (state().running) return;
    const running: CheckState = { running: true, report: null, error: '' };
    state.set(running);
    let result: CheckState;
    try {
      result = { running: false, report: await run(), error: '' };
    } catch (e) {
      result = {
        running: false,
        report: null,
        error: errorMessage(e, 'The test could not be run'),
      };
    }
    // The values were edited while the test ran, so this answer is for old ones.
    if (state() === running) state.set(result);
  }

  protected async copy(text: string): Promise<void> {
    try {
      await writeClipboard(window, text);
      toast.success('Copied');
    } catch (e) {
      toastError(e, 'Could not copy');
    }
  }

  protected close(): void {
    applyAccent(this.app.settings()?.accent_color);
    this.closed.emit();
  }

  protected async requestClose(): Promise<void> {
    if (this.dirty()) {
      const ok = await this.prompts.confirm({
        title: 'Discard your changes?',
        description: 'The settings you changed have not been saved.',
        action: 'Discard',
        destructive: true,
      });
      if (!ok) return;
    }
    this.close();
  }

  protected async save(event: Event): Promise<void> {
    event.preventDefault();
    if (this.busy() || !this.loaded() || !this.dirty()) return;
    const m = this.model();
    const body: Record<string, unknown> = { ...m, accent_color: this.accent() };
    if (this.removeSyncKey()) body['sync_api_key'] = null;
    else if (!m.sync_api_key) delete body['sync_api_key'];
    if (this.app.desktop()) {
      delete body['shared_files_dir'];
      delete body['guacd_drive_path'];
      delete body['listen_addr'];
    } else {
      delete body['sync_url'];
      delete body['sync_api_key'];
    }
    this.busy.set(true);
    this.error.set('');
    try {
      this.app.applySettings(await api.patchSettings(body));
      toast.success('Settings saved');
      this.closed.emit();
      await this.inventory.refresh();
    } catch (e) {
      this.error.set(errorMessage(e, 'Failed to save settings'));
    } finally {
      this.busy.set(false);
    }
  }

  protected async changePassword(event: Event): Promise<void> {
    event.preventDefault();
    const { current, next, confirm } = this.passwordModel();
    this.passwordError.set('');
    if (!current || !next) return this.passwordError.set('Enter your current and new passwords');
    if (next !== confirm) return this.passwordError.set('New passwords do not match');
    this.passwordBusy.set(true);
    try {
      await api.changePassword(current, next);
      this.passwordModel.set({ current: '', next: '', confirm: '' });
      toast.success('Password changed. Other sessions have been signed out.');
    } catch (e) {
      this.passwordError.set(errorMessage(e, 'Failed to change password'));
    } finally {
      this.passwordBusy.set(false);
    }
  }

  protected async exportBackup(): Promise<void> {
    const ok = await this.prompts.confirm({
      title: 'Download a backup?',
      description:
        'The file contains your passwords and private keys in plain text. Keep it somewhere safe.',
      action: 'Download',
    });
    if (!ok) return;
    try {
      await saveRemoteFile(withAuthQuery('/api/export'), 'vantage-backup.json');
    } catch (e) {
      toastError(e, 'Export failed');
    }
  }

  protected async importBackup(event: Event): Promise<void> {
    const input = event.target as HTMLInputElement;
    const file = input.files?.[0];
    input.value = '';
    if (!file) return;
    const ok = await this.prompts.confirm({
      title: `Import ${file.name}?`,
      description: 'Entries are merged with what you have. Matching entries are overwritten.',
      action: 'Import',
    });
    if (!ok) return;
    try {
      await api.importInventory(JSON.parse(await file.text()));
      toast.success('Backup imported');
      await this.inventory.refresh();
    } catch (e) {
      toastError(e, 'Import failed');
    }
  }
}

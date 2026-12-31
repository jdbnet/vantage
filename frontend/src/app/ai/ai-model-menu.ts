import { ChangeDetectionStrategy, Component, OnInit, computed, effect, inject, input, signal, untracked } from '@angular/core';
import { NgIcon, provideIcons } from '@ng-icons/core';
import { lucideCheck, lucideChevronsUpDown, lucideRefreshCw } from '@ng-icons/lucide';
import { toast } from '@spartan-ng/brain/sonner';
import { HlmButtonImports } from '@spartan-ng/helm/button';
import { HlmCommandImports } from '@spartan-ng/helm/command';
import { HlmInputImports } from '@spartan-ng/helm/input';
import { HlmNativeSelectImports } from '@spartan-ng/helm/native-select';
import { HlmPopoverImports } from '@spartan-ng/helm/popover';
import { HlmSpinnerImports } from '@spartan-ng/helm/spinner';
import { api, type AiModel } from '../core/api';
import { WorkspaceStore } from '../state/workspace.store';
import { errorMessage } from '../ui/errors';
import { AiConfig } from './ai-config';

/** Chooses which AI, model and reasoning level answer the next message. */
@Component({
  selector: 'app-ai-model-menu',
  imports: [HlmButtonImports, HlmCommandImports, HlmInputImports, HlmNativeSelectImports, HlmPopoverImports, HlmSpinnerImports, NgIcon],
  providers: [provideIcons({ lucideCheck, lucideChevronsUpDown, lucideRefreshCw })],
  changeDetection: ChangeDetectionStrategy.OnPush,
  host: { class: 'flex items-center gap-2' },
  template: `
    <span class="text-muted-foreground w-14 text-xs">Model</span>
    <hlm-popover class="min-w-0 flex-1" align="end" sideOffset="6">
      <button hlmPopoverTrigger hlmBtn type="button" variant="outline" size="sm" class="w-full justify-between font-normal" [attr.aria-label]="'Model: ' + summary()">
        <span class="truncate">{{ summary() }}</span>
        <ng-icon name="lucideChevronsUpDown" class="opacity-50" />
      </button>

      <hlm-popover-content *hlmPopoverPortal="let ctx" class="max-h-[75dvh] w-[23rem] max-w-[calc(100vw-2rem)] gap-3 overflow-y-auto p-3">
        @if (config.settings(); as s) {
          <label class="grid gap-1">
            <span class="text-muted-foreground text-xs">Provider</span>
            <hlm-native-select size="sm" class="w-full" [value]="s.provider" (valueChange)="chooseProvider($any($event))">
              @for (p of s.providers; track p.id) {
                <option [value]="p.id" [selected]="p.id === s.provider" [disabled]="!p.available">{{ p.name }}{{ p.available ? '' : ' (not installed)' }}</option>
              }
            </hlm-native-select>
          </label>

          @if (s.provider === 'openai' && !s.base_url) {
            <p class="text-muted-foreground">Add the address of your server to see its models.</p>
            <button hlmBtn type="button" size="sm" (click)="ctx.close(); workspace.openDialog({ type: 'ai-settings' })">Add endpoint</button>
          } @else {
            @if (list()?.loading) {
              <p class="text-muted-foreground flex items-center gap-2" role="status"><hlm-spinner /> Fetching the models…</p>
            } @else if (list()?.error) {
              <p class="text-destructive" role="alert">{{ list()?.error }}</p>
              @if (s.provider === 'openai') {
                <form class="flex gap-2" (submit)="$event.preventDefault(); chooseNamed(named.value)">
                  <input #named hlmInput class="h-8 min-w-0 flex-1 font-mono" aria-label="Model name" placeholder="Model name" autocomplete="off" spellcheck="false" [value]="s.models['openai'] ?? ''" />
                  <button hlmBtn type="submit" size="sm">Use</button>
                </form>
              }
            } @else {
              <hlm-command class="h-auto border p-0">
                <hlm-command-input placeholder="Search models…" />
                <hlm-command-list class="max-h-56 p-1">
                  <div *hlmCommandEmptyState><div hlmCommandEmpty>No model matches.</div></div>
                  @for (group of groups(); track group.name) {
                    <hlm-command-group>
                      @if (group.name) {
                        <hlm-command-group-label>{{ group.name }}</hlm-command-group-label>
                      }
                      @for (m of group.models; track m.id) {
                        <button hlmCommandItem type="button" [value]="m.name + ' ' + m.id" [title]="m.description ?? ''" (selected)="chooseModel(m)">
                          <span class="truncate">{{ m.name }}</span>
                          @if (m.id === s.models[s.provider] || (!m.id && !s.models[s.provider])) {
                            <ng-icon name="lucideCheck" class="ml-auto" aria-label="Selected" />
                          }
                        </button>
                      }
                    </hlm-command-group>
                  }
                </hlm-command-list>
              </hlm-command>
            }

            @if (model(); as m) {
              @if (m.efforts.length) {
                <label class="grid gap-1">
                  <span class="text-muted-foreground text-xs">Reasoning</span>
                  <hlm-native-select size="sm" class="w-full" [value]="effort()" (valueChange)="chooseEffort($any($event))">
                    <option value="" [selected]="!effort()">Default{{ defaultEffort() }}</option>
                    @for (e of m.efforts; track e.id) {
                      <option [value]="e.id" [selected]="e.id === effort()">{{ e.name }}</option>
                    }
                  </hlm-native-select>
                </label>
              }
              @for (option of m.options; track option.id) {
                <label class="grid gap-1">
                  <span class="text-muted-foreground text-xs">{{ option.name }}</span>
                  <hlm-native-select size="sm" class="w-full" [value]="optionValue(option.id, option.default)" (valueChange)="chooseOption(option.id, option.default, $any($event))">
                    @for (v of option.values; track v.id) {
                      <option [value]="v.id" [selected]="v.id === optionValue(option.id, option.default)">{{ v.name }}</option>
                    }
                  </hlm-native-select>
                </label>
              }
            }

            <div class="flex justify-between gap-2">
              <button hlmBtn type="button" variant="ghost" size="sm" [disabled]="list()?.loading" (click)="config.loadModels(s.provider, true)">
                <ng-icon name="lucideRefreshCw" /> Refresh list
              </button>
              <button hlmBtn type="button" variant="outline" size="sm" [disabled]="testing()" (click)="test()">
                {{ testing() ? 'Testing…' : 'Test connection' }}
              </button>
            </div>
          }
        }
      </hlm-popover-content>
    </hlm-popover>
  `,
})
export class AiModelMenu implements OnInit {
  /** Whether there is already a conversation that a new AI would be sent. */
  readonly started = input.required<boolean>();

  protected readonly config = inject(AiConfig);
  protected readonly workspace = inject(WorkspaceStore);
  protected readonly testing = signal(false);

  private readonly provider = computed(() => this.config.settings()?.provider ?? '');
  protected readonly list = computed(() => this.config.lists()[this.provider()]);
  protected readonly effort = computed(() => this.config.settings()?.efforts[this.provider()] ?? '');

  /** The chosen model, if the provider still lists it. */
  protected readonly model = computed(() => {
    const id = this.config.settings()?.models[this.provider()] ?? '';
    return this.list()?.models.find((m) => m.id === id);
  });

  protected readonly groups = computed(() => {
    const models = this.list()?.models ?? [];
    return [
      { name: '', models: models.filter((m) => !m.older) },
      { name: 'Older models', models: models.filter((m) => m.older) },
    ].filter((g) => g.models.length);
  });

  protected readonly defaultEffort = computed(() => {
    const m = this.model();
    const name = m?.efforts.find((e) => e.id === m.default_effort)?.name;
    return name ? ` (${name})` : '';
  });

  protected readonly summary = computed(() => {
    const s = this.config.settings();
    if (!s) return 'Loading…';
    const provider = s.provider === 'openai' ? 'Endpoint' : (s.providers.find((p) => p.id === s.provider)?.name ?? s.provider);
    const id = s.models[s.provider] ?? '';
    const model = this.model()?.name ?? (id || (s.provider === 'openai' ? 'choose a model' : 'Default'));
    const effort = this.model()?.efforts.find((e) => e.id === this.effort())?.name ?? this.effort();
    const extras = Object.entries(s.options[s.provider] ?? {}).map(([key, value]) => this.model()?.options.find((o) => o.id === key)?.values.find((v) => v.id === value)?.name);
    return [provider, model, effort, ...extras].filter(Boolean).join(' · ');
  });

  constructor() {
    // Also runs again when saving the endpoint drops its list.
    effect(() => {
      const s = this.config.settings();
      const provider = this.provider();
      if (!s || (provider === 'openai' && !s.base_url) || this.config.lists()[provider]) return;
      untracked(() => void this.config.loadModels(provider));
    });
  }

  ngOnInit(): void {
    this.config.load().catch((e) => toast.error(errorMessage(e, 'Could not load the assistant settings')));
  }

  protected optionValue(id: string, fallback: string): string {
    return this.config.settings()?.options[this.provider()]?.[id] ?? fallback;
  }

  protected async chooseProvider(provider: string): Promise<void> {
    if (provider === this.provider()) return;
    await this.save(this.config.input(provider));
    if (this.started()) {
      const name = this.config.settings()?.providers.find((p) => p.id === provider)?.name;
      toast.info(`Your next message, with this chat so far, goes to ${name}`);
    }
  }

  protected chooseModel(model: AiModel): void {
    // Keep what the new model also offers.
    const effort = model.efforts.some((e) => e.id === this.effort()) ? this.effort() : '';
    const options = Object.fromEntries(
      Object.entries(this.config.input().options).filter(([key, value]) => model.options.find((o) => o.id === key)?.values.some((v) => v.id === value)),
    );
    void this.save({ ...this.config.input(), model: model.id, effort, options });
  }

  protected chooseNamed(model: string): void {
    void this.save({ ...this.config.input(), model: model.trim(), effort: '', options: {} });
  }

  protected chooseEffort(effort: string): void {
    void this.save({ ...this.config.input(), effort });
  }

  protected chooseOption(id: string, fallback: string, value: string): void {
    const { [id]: _, ...options } = this.config.input().options;
    void this.save({ ...this.config.input(), options: value === fallback ? options : { ...options, [id]: value } });
  }

  protected async test(): Promise<void> {
    this.testing.set(true);
    try {
      await api.testAi(this.config.input());
      toast.success('The assistant answered and can use tools');
    } catch (e) {
      toast.error(errorMessage(e, 'The test failed'));
    } finally {
      this.testing.set(false);
    }
  }

  private async save(body: ReturnType<AiConfig['input']>): Promise<void> {
    try {
      await this.config.save(body);
    } catch (e) {
      toast.error(errorMessage(e, 'Could not change the model'));
    }
  }
}

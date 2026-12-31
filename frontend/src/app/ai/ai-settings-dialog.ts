import { ChangeDetectionStrategy, Component, OnInit, computed, inject, output, signal } from '@angular/core';
import { toast } from '@spartan-ng/brain/sonner';
import { HlmButtonImports } from '@spartan-ng/helm/button';
import { HlmDialogImports } from '@spartan-ng/helm/dialog';
import { HlmFieldImports } from '@spartan-ng/helm/field';
import { HlmInputImports } from '@spartan-ng/helm/input';
import { HlmNativeSelectImports } from '@spartan-ng/helm/native-select';
import { api, type AiSettings } from '../core/api';
import { errorMessage } from '../ui/errors';
import { AiConfig } from './ai-config';

@Component({
  selector: 'app-ai-settings-dialog',
  imports: [HlmButtonImports, HlmDialogImports, HlmFieldImports, HlmInputImports, HlmNativeSelectImports],
  changeDetection: ChangeDetectionStrategy.OnPush,
  template: `
    <hlm-dialog state="open" (closed)="closed.emit()">
      <hlm-dialog-content *hlmDialogPortal="let ctx" class="max-h-[90dvh] overflow-y-auto">
        <hlm-dialog-header>
          <h2 hlmDialogTitle>Assistant settings</h2>
          <p hlmDialogDescription>
            What you type and what the assistant reads from a server is sent to the AI you choose. Vantage masks
            common kinds of secret first, but not every one.
          </p>
        </hlm-dialog-header>

        @if (settings(); as s) {
          <form class="grid gap-4" (submit)="save($event)">
            <div hlmField>
              <label hlmFieldLabel for="ai-provider">AI</label>
              <hlm-native-select selectId="ai-provider" class="w-full" [value]="provider()" (valueChange)="choose($any($event))">
                @for (p of s.providers; track p.id) {
                  <option [value]="p.id" [selected]="p.id === provider()" [disabled]="!p.available">{{ p.name }}{{ p.available ? '' : ' (not installed)' }}</option>
                }
              </hlm-native-select>
            </div>

            @if (provider() === 'openai') {
              <div hlmField>
                <label hlmFieldLabel for="ai-url">Endpoint URL</label>
                <input hlmInput id="ai-url" class="font-mono" autocomplete="off" spellcheck="false" placeholder="http://127.0.0.1:8080/v1" [value]="baseUrl()" (input)="baseUrl.set($any($event.target).value)" />
              </div>
              <div hlmField>
                <label hlmFieldLabel for="ai-key">API key, if it needs one</label>
                <input hlmInput id="ai-key" type="password" autocomplete="off" [placeholder]="s.has_key ? 'Saved. Type to replace it' : ''" [value]="key()" (input)="key.set($any($event.target).value)" />
              </div>
            }

            <div hlmField>
              <label hlmFieldLabel for="ai-model">Model{{ provider() === 'openai' ? '' : ', or leave empty for its default' }}</label>
              <input hlmInput id="ai-model" class="font-mono" autocomplete="off" spellcheck="false" list="ai-models" [value]="model()" (input)="model.set($any($event.target).value)" />
              <datalist id="ai-models">
                @for (m of models(); track m) {
                  <option [value]="m"></option>
                }
              </datalist>
            </div>

            @if (error()) {
              <p class="text-destructive text-sm" role="alert">{{ error() }}</p>
            }
            <hlm-dialog-footer>
              <button hlmBtn type="button" variant="outline" [disabled]="!!busy()" (click)="test()">
                {{ busy() === 'test' ? 'Testing…' : 'Test connection' }}
              </button>
              <button hlmBtn type="submit" [disabled]="!!busy()">{{ busy() === 'save' ? 'Saving…' : 'Save' }}</button>
            </hlm-dialog-footer>
          </form>
        } @else if (error()) {
          <p class="text-destructive text-sm" role="alert">{{ error() }}</p>
        }
      </hlm-dialog-content>
    </hlm-dialog>
  `,
})
export class AiSettingsDialog implements OnInit {
  readonly closed = output<void>();

  private readonly config = inject(AiConfig);

  protected readonly settings = signal<AiSettings | null>(null);
  protected readonly provider = signal('claude');
  protected readonly model = signal('');
  protected readonly baseUrl = signal('');
  protected readonly key = signal('');
  protected readonly busy = signal<'' | 'save' | 'test'>('');
  protected readonly error = signal('');
  protected readonly models = computed(() => this.settings()?.providers.find((p) => p.id === this.provider())?.models ?? []);

  async ngOnInit(): Promise<void> {
    try {
      const s = await this.config.load();
      this.settings.set(s);
      this.baseUrl.set(s.base_url);
      this.choose(s.provider);
    } catch (e) {
      this.error.set(errorMessage(e, 'Could not load the assistant settings'));
    }
  }

  protected choose(provider: string): void {
    this.provider.set(provider);
    this.model.set(this.settings()?.models[provider] ?? '');
    this.error.set('');
  }

  private body() {
    return { provider: this.provider(), model: this.model(), base_url: this.baseUrl(), api_key: this.key() || undefined };
  }

  protected async test(): Promise<void> {
    this.busy.set('test');
    this.error.set('');
    try {
      await api.testAi(this.body());
      toast.success('The assistant answered and can use tools');
    } catch (e) {
      this.error.set(errorMessage(e, 'The test failed'));
    } finally {
      this.busy.set('');
    }
  }

  protected async save(event: Event): Promise<void> {
    event.preventDefault();
    this.busy.set('save');
    this.error.set('');
    try {
      await this.config.save(this.body());
      this.closed.emit();
    } catch (e) {
      this.error.set(errorMessage(e, 'Could not save the settings'));
    } finally {
      this.busy.set('');
    }
  }
}

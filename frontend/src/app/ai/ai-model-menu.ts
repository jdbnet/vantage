import { ChangeDetectionStrategy, Component, OnInit, computed, inject, input } from '@angular/core';
import { toast } from '@spartan-ng/brain/sonner';
import { HlmNativeSelectImports } from '@spartan-ng/helm/native-select';
import { errorMessage } from '../ui/errors';
import { AiConfig } from './ai-config';

interface Choice {
  value: string;
  provider: string;
  model: string;
  label: string;
}

/** Changes which AI and model answer the next message. */
@Component({
  selector: 'app-ai-model-menu',
  imports: [HlmNativeSelectImports],
  changeDetection: ChangeDetectionStrategy.OnPush,
  host: { class: 'flex items-center gap-2' },
  template: `
    <label class="text-muted-foreground w-14 text-xs" [for]="id">Model</label>
    <hlm-native-select [selectId]="id" size="sm" class="flex-1" [value]="current()" (valueChange)="choose($any($event))">
      @for (choice of choices(); track choice.value) {
        <option [value]="choice.value" [selected]="choice.value === current()">{{ choice.label }}</option>
      }
    </hlm-native-select>
  `,
})
export class AiModelMenu implements OnInit {
  /** Whether there is already a conversation that a new AI would be sent. */
  readonly started = input.required<boolean>();

  private readonly config = inject(AiConfig);
  protected readonly id = 'ai-model-' + crypto.randomUUID();

  protected readonly current = computed(() => {
    const s = this.config.settings();
    if (!s) return '';
    const model = s.models[s.provider] ?? '';
    const listed = s.providers.find((p) => p.id === s.provider)?.models ?? [];
    return `${s.provider}|${model || (listed.includes('default') ? 'default' : '')}`;
  });

  protected readonly choices = computed<Choice[]>(() => {
    const s = this.config.settings();
    if (!s) return [];
    return s.providers
      .filter((p) => p.available)
      .flatMap((p) => {
        const saved = s.models[p.id] ?? '';
        // An endpoint has no default model, and is no use until it is set up.
        // '' leaves it to the tool. Some list a "default" of their own, which does the same.
        const own = p.models.includes('default') ? [] : [''];
        const models =
          p.id === 'openai' ? (saved && s.base_url ? [saved] : []) : [...new Set([...own, ...p.models, ...(saved ? [saved] : [])])];
        return models.map((model) => ({
          value: `${p.id}|${model}`,
          provider: p.id,
          model,
          label: `${p.id === 'openai' ? 'Endpoint' : p.name}: ${model || 'default'}`,
        }));
      });
  });

  ngOnInit(): void {
    this.config.load().catch((e) => toast.error(errorMessage(e, 'Could not load the assistant settings')));
  }

  protected async choose(value: string): Promise<void> {
    const s = this.config.settings();
    const choice = this.choices().find((c) => c.value === value);
    if (!s || !choice) return;
    const switched = choice.provider !== s.provider;
    try {
      await this.config.save({ provider: choice.provider, model: choice.model, base_url: s.base_url });
      if (switched && this.started()) toast.info(`Your next message, with this chat so far, goes to ${choice.label.split(':')[0]}`);
    } catch (e) {
      toast.error(errorMessage(e, 'Could not change the model'));
    }
  }
}

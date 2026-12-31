import { Injectable, signal } from '@angular/core';
import { api, type AiModel, type AiSettings, type AiSettingsInput } from '../core/api';
import { errorMessage } from '../ui/errors';

export interface AiModelList {
  loading: boolean;
  error: string;
  models: AiModel[];
}

/** The assistant settings and what each provider offers, shared by the pane and the settings dialog. */
@Injectable({ providedIn: 'root' })
export class AiConfig {
  readonly settings = signal<AiSettings | null>(null);
  readonly lists = signal<Record<string, AiModelList | undefined>>({});

  async load(): Promise<AiSettings> {
    const settings = await api.aiSettings();
    this.settings.set(settings);
    return settings;
  }

  async save(body: AiSettingsInput): Promise<void> {
    this.settings.set(await api.saveAiSettings(body));
  }

  /** What is saved for a provider, the current one unless named. */
  input(provider = this.settings()?.provider ?? ''): AiSettingsInput {
    const s = this.settings();
    return {
      provider,
      model: s?.models[provider] ?? '',
      effort: s?.efforts[provider] ?? '',
      options: s?.options[provider] ?? {},
      base_url: s?.base_url ?? '',
    };
  }

  /** Asks a provider for its models, once unless told to again. */
  async loadModels(provider: string, again = false): Promise<void> {
    const list = this.lists()[provider];
    if (list?.loading || (list && !again)) return;
    const set = (next: AiModelList) => this.lists.update((all) => ({ ...all, [provider]: next }));
    set({ loading: true, error: '', models: list?.models ?? [] });
    try {
      set({ loading: false, error: '', models: await api.aiModels(this.input(provider)) });
    } catch (e) {
      set({ loading: false, error: errorMessage(e, 'Could not list the models'), models: [] });
    }
  }

  forget(provider: string): void {
    this.lists.update((all) => ({ ...all, [provider]: undefined }));
  }
}

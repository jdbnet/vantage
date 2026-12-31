import { Injectable, signal } from '@angular/core';
import { api, type AiSettings, type AiSettingsInput } from '../core/api';

/** The assistant settings, shared by the pane's model menu and the settings dialog. */
@Injectable({ providedIn: 'root' })
export class AiConfig {
  readonly settings = signal<AiSettings | null>(null);

  async load(): Promise<AiSettings> {
    const settings = await api.aiSettings();
    this.settings.set(settings);
    return settings;
  }

  async save(body: AiSettingsInput): Promise<void> {
    this.settings.set(await api.saveAiSettings(body));
  }
}

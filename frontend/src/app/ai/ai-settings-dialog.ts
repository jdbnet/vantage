import { ChangeDetectionStrategy, Component, OnInit, inject, output, signal } from '@angular/core';
import { HlmButtonImports } from '@spartan-ng/helm/button';
import { HlmDialogImports } from '@spartan-ng/helm/dialog';
import { HlmFieldImports } from '@spartan-ng/helm/field';
import { HlmInputImports } from '@spartan-ng/helm/input';
import type { AiSettings } from '../core/api';
import { errorMessage } from '../ui/errors';
import { AiConfig } from './ai-config';

@Component({
  selector: 'app-ai-settings-dialog',
  imports: [HlmButtonImports, HlmDialogImports, HlmFieldImports, HlmInputImports],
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
              <label hlmFieldLabel for="ai-url">Endpoint URL, for an OpenAI-compatible server</label>
              <input hlmInput id="ai-url" class="font-mono" autocomplete="off" spellcheck="false" placeholder="http://127.0.0.1:8080/v1" [value]="baseUrl()" (input)="baseUrl.set($any($event.target).value)" />
            </div>
            <div hlmField>
              <label hlmFieldLabel for="ai-key">API key, if it needs one</label>
              <input hlmInput id="ai-key" type="password" autocomplete="off" [placeholder]="s.has_key ? 'Saved. Type to replace it' : ''" [value]="key()" (input)="key.set($any($event.target).value)" />
            </div>

            @if (error()) {
              <p class="text-destructive text-sm" role="alert">{{ error() }}</p>
            }
            <hlm-dialog-footer>
              <button hlmBtn type="submit" [disabled]="busy()">{{ busy() ? 'Saving…' : 'Save' }}</button>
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
  protected readonly baseUrl = signal('');
  protected readonly key = signal('');
  protected readonly busy = signal(false);
  protected readonly error = signal('');

  async ngOnInit(): Promise<void> {
    try {
      const s = await this.config.load();
      this.settings.set(s);
      this.baseUrl.set(s.base_url);
    } catch (e) {
      this.error.set(errorMessage(e, 'Could not load the assistant settings'));
    }
  }

  protected async save(event: Event): Promise<void> {
    event.preventDefault();
    this.busy.set(true);
    this.error.set('');
    try {
      await this.config.save({ ...this.config.input(), base_url: this.baseUrl(), api_key: this.key() || undefined });
      this.config.forget('openai');
      this.closed.emit();
    } catch (e) {
      this.error.set(errorMessage(e, 'Could not save the settings'));
    } finally {
      this.busy.set(false);
    }
  }
}

import { ChangeDetectionStrategy, Component, Injectable, inject, linkedSignal, signal } from '@angular/core';
import { HlmAlertDialogImports } from '@spartan-ng/helm/alert-dialog';
import { HlmButtonImports } from '@spartan-ng/helm/button';
import { HlmDialogImports } from '@spartan-ng/helm/dialog';
import { HlmInputImports } from '@spartan-ng/helm/input';
import { HlmLabelImports } from '@spartan-ng/helm/label';

export interface ConfirmOptions {
  title: string;
  description?: string;
  action?: string;
  destructive?: boolean;
}

export interface TextPromptOptions {
  title: string;
  label: string;
  value?: string;
  action?: string;
}

type Pending =
  | { kind: 'confirm'; options: ConfirmOptions; resolve: (ok: boolean) => void }
  | { kind: 'text'; options: TextPromptOptions; resolve: (value: string | null) => void };

/** Accessible replacements for window.confirm and window.prompt. */
@Injectable({ providedIn: 'root' })
export class Prompts {
  private readonly _current = signal<Pending | null>(null);
  readonly current = this._current.asReadonly();

  confirm(options: ConfirmOptions): Promise<boolean> {
    this.cancel();
    return new Promise((resolve) => this._current.set({ kind: 'confirm', options, resolve }));
  }

  text(options: TextPromptOptions): Promise<string | null> {
    this.cancel();
    return new Promise((resolve) => this._current.set({ kind: 'text', options, resolve }));
  }

  answer(value: boolean | string): void {
    const p = this._current();
    this._current.set(null);
    if (!p) return;
    if (p.kind === 'confirm') p.resolve(value === true);
    else p.resolve(typeof value === 'string' ? value : null);
  }

  cancel(): void {
    this.answer(false);
  }
}

@Component({
  selector: 'app-prompts',
  imports: [HlmAlertDialogImports, HlmDialogImports, HlmButtonImports, HlmInputImports, HlmLabelImports],
  changeDetection: ChangeDetectionStrategy.OnPush,
  template: `
    @let p = prompts.current();
    @if (p?.kind === 'confirm') {
      <hlm-alert-dialog state="open" (closed)="prompts.cancel()">
        <hlm-alert-dialog-content *hlmAlertDialogPortal="let ctx">
          <hlm-alert-dialog-header>
            <h2 hlmAlertDialogTitle>{{ p.options.title }}</h2>
            @if (p.options.description) {
              <p hlmAlertDialogDescription>{{ p.options.description }}</p>
            }
          </hlm-alert-dialog-header>
          <hlm-alert-dialog-footer>
            <button hlmAlertDialogCancel autofocus (click)="prompts.cancel()">Cancel</button>
            <button
              hlmAlertDialogAction
              [variant]="p.options.destructive ? 'destructive' : 'default'"
              (click)="prompts.answer(true)"
            >
              {{ p.options.action || 'Continue' }}
            </button>
          </hlm-alert-dialog-footer>
        </hlm-alert-dialog-content>
      </hlm-alert-dialog>
    } @else if (p?.kind === 'text') {
      <hlm-dialog state="open" (closed)="prompts.cancel()">
        <hlm-dialog-content *hlmDialogPortal="let ctx">
          <form class="grid gap-4" (submit)="submit($event)">
            <hlm-dialog-header>
              <h2 hlmDialogTitle>{{ p.options.title }}</h2>
            </hlm-dialog-header>
            <div class="grid gap-2">
              <label hlmLabel for="prompt-value">{{ p.options.label }}</label>
              <input
                hlmInput
                id="prompt-value"
                autocomplete="off"
                autofocus
                [value]="value()"
                (input)="value.set($any($event.target).value)"
              />
            </div>
            <hlm-dialog-footer>
              <button hlmBtn type="button" variant="outline" (click)="prompts.cancel()">Cancel</button>
              <button hlmBtn type="submit" [disabled]="!value().trim()">{{ p.options.action || 'Save' }}</button>
            </hlm-dialog-footer>
          </form>
        </hlm-dialog-content>
      </hlm-dialog>
    }
  `,
})
export class PromptsOutlet {
  protected readonly prompts = inject(Prompts);
  protected readonly value = linkedSignal(() => {
    const p = this.prompts.current();
    return p?.kind === 'text' ? (p.options.value ?? '') : '';
  });

  protected submit(event: Event): void {
    event.preventDefault();
    const value = this.value().trim();
    if (value) this.prompts.answer(value);
  }
}

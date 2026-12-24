import { ChangeDetectionStrategy, Component, input } from '@angular/core';
import { NgIcon, provideIcons } from '@ng-icons/core';
import { lucideCircleAlert, lucideCircleCheck, lucideCircleX } from '@ng-icons/lucide';
import { HlmSpinnerImports } from '@spartan-ng/helm/spinner';
import type { CheckReport } from '../../core/api';

export interface CheckState {
  running: boolean;
  report: CheckReport | null;
  error: string;
}

export const NOT_CHECKED: CheckState = { running: false, report: null, error: '' };

const ICONS = { pass: 'lucideCircleCheck', warn: 'lucideCircleAlert', fail: 'lucideCircleX' };
const TONES = { pass: 'text-primary', warn: 'text-warning', fail: 'text-destructive' };
const WORDS = { pass: 'Passed', warn: 'Warning', fail: 'Failed' };

/** The outcome of a settings test, one line for each thing that was tried. */
@Component({
  selector: 'app-check-results',
  imports: [NgIcon, HlmSpinnerImports],
  providers: [provideIcons({ lucideCircleAlert, lucideCircleCheck, lucideCircleX })],
  changeDetection: ChangeDetectionStrategy.OnPush,
  // Present before there is anything to say, so that results are announced.
  host: { role: 'status', class: 'block' },
  template: `
    @let s = state();
    @if (s.running) {
      <p class="bg-muted/50 text-muted-foreground flex items-center gap-2 rounded-lg p-3">
        <hlm-spinner /> Testing…
      </p>
    } @else if (s.error) {
      <p class="bg-destructive/10 text-destructive rounded-lg p-3">{{ s.error }}</p>
    } @else if (s.report) {
      <ul
        class="grid gap-2.5 rounded-lg p-3"
        [class]="s.report.ok ? 'bg-primary/10' : 'bg-destructive/10'"
      >
        @for (check of s.report.checks; track check.id) {
          <li class="flex gap-2.5">
            <ng-icon
              [name]="icons[check.status]"
              [class]="'mt-0.5 shrink-0 text-base ' + tones[check.status]"
              aria-hidden="true"
            />
            <div class="min-w-0">
              <p class="font-medium">
                <span class="sr-only">{{ words[check.status] }}: </span>{{ check.label }}
              </p>
              <p class="text-muted-foreground break-words">{{ check.detail }}</p>
            </div>
          </li>
        }
      </ul>
    }
  `,
})
export class CheckResults {
  readonly state = input.required<CheckState>();
  protected readonly icons = ICONS;
  protected readonly tones = TONES;
  protected readonly words = WORDS;
}

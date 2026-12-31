import { DatePipe } from '@angular/common';
import { ChangeDetectionStrategy, Component, OnInit, output, signal } from '@angular/core';
import { HlmDialogImports } from '@spartan-ng/helm/dialog';
import { api, type AiRecord } from '../core/api';
import { errorMessage } from '../ui/errors';

@Component({
  selector: 'app-ai-activity-dialog',
  imports: [DatePipe, HlmDialogImports],
  changeDetection: ChangeDetectionStrategy.OnPush,
  template: `
    <hlm-dialog state="open" (closed)="closed.emit()">
      <hlm-dialog-content *hlmDialogPortal="let ctx" class="max-h-[90dvh] overflow-y-auto sm:max-w-2xl">
        <hlm-dialog-header>
          <h2 hlmDialogTitle>Assistant activity</h2>
          <p hlmDialogDescription>What the assistant ran or asked to run, newest first.</p>
        </hlm-dialog-header>
        @if (error()) {
          <p class="text-destructive text-sm" role="alert">{{ error() }}</p>
        }
        <ul class="divide-y">
          @for (r of records(); track $index) {
            <li class="py-2">
              <p class="font-mono text-xs break-all select-text">{{ r.detail }}</p>
              <p class="text-muted-foreground text-xs">
                {{ r.host }} · {{ r.time | date: 'd MMM, HH:mm' }} · {{ r.approval === 'you' ? 'approved by you' : r.approval === 'auto' ? 'ran unasked' : 'rejected' }}
                @if (r.exit !== undefined && r.approval !== 'rejected') {
                  · exit {{ r.exit }}
                }
              </p>
            </li>
          } @empty {
            <li class="text-muted-foreground py-2 text-sm">{{ loading() ? 'Loading…' : 'Nothing yet.' }}</li>
          }
        </ul>
      </hlm-dialog-content>
    </hlm-dialog>
  `,
})
export class AiActivityDialog implements OnInit {
  readonly closed = output<void>();
  protected readonly records = signal<AiRecord[]>([]);
  protected readonly loading = signal(true);
  protected readonly error = signal('');

  async ngOnInit(): Promise<void> {
    try {
      this.records.set(await api.aiActivity());
    } catch (e) {
      this.error.set(errorMessage(e, 'Could not load the activity'));
    } finally {
      this.loading.set(false);
    }
  }
}

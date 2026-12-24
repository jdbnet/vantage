import { ChangeDetectionStrategy, Component, output, signal } from '@angular/core';
import { HlmButtonImports } from '@spartan-ng/helm/button';
import { HlmDialogImports } from '@spartan-ng/helm/dialog';
import { HlmSpinnerImports } from '@spartan-ng/helm/spinner';
import { HlmTableImports } from '@spartan-ng/helm/table';
import { api, type ConnectionAuditRow } from '../core/api';
import { errorMessage } from '../ui/errors';
import { fmtDateTime, fmtDuration } from '../ui/format';

@Component({
  selector: 'app-audit-dialog',
  imports: [HlmButtonImports, HlmDialogImports, HlmSpinnerImports, HlmTableImports],
  changeDetection: ChangeDetectionStrategy.OnPush,
  template: `
    <hlm-dialog state="open" (closed)="closed.emit()">
      <hlm-dialog-content *hlmDialogPortal="let ctx" class="max-h-[90dvh] overflow-y-auto sm:max-w-3xl">
        <hlm-dialog-header>
          <h2 hlmDialogTitle>Connection audit</h2>
          <p hlmDialogDescription>{{ all() ? 'The latest 500 sessions.' : 'Sessions from the last 7 days.' }}</p>
        </hlm-dialog-header>
        @if (error()) {
          <p class="text-destructive text-sm" role="alert">{{ error() }}</p>
        } @else if (loading()) {
          <div class="flex justify-center p-6"><hlm-spinner /></div>
        } @else {
          <div hlmTableContainer>
            <table hlmTable>
              <thead hlmTHead>
                <tr hlmTr>
                  <th hlmTh>Host</th>
                  <th hlmTh>Address</th>
                  <th hlmTh>Started</th>
                  <th hlmTh>Duration</th>
                </tr>
              </thead>
              <tbody hlmTBody>
                @for (row of rows(); track row.id) {
                  <tr hlmTr>
                    <td hlmTd>{{ row.host_label }}{{ row.jump_host_id ? ' (via jump host)' : '' }}</td>
                    <td hlmTd class="font-mono text-xs">{{ row.hostname }}:{{ row.port }}</td>
                    <td hlmTd>{{ fmtDateTime(row.started_at) }}</td>
                    <td hlmTd>{{ row.duration_seconds === null ? 'In progress' : fmtDuration(row.duration_seconds) }}</td>
                  </tr>
                } @empty {
                  <tr hlmTr><td hlmTd colspan="4" class="text-muted-foreground">No sessions yet.</td></tr>
                }
              </tbody>
            </table>
          </div>
        }
        @if (!all()) {
          <hlm-dialog-footer>
            <button hlmBtn variant="outline" (click)="load(true)">Show all</button>
          </hlm-dialog-footer>
        }
      </hlm-dialog-content>
    </hlm-dialog>
  `,
})
export class AuditDialog {
  readonly closed = output<void>();
  protected readonly fmtDateTime = fmtDateTime;
  protected readonly fmtDuration = fmtDuration;
  protected readonly rows = signal<ConnectionAuditRow[]>([]);
  protected readonly loading = signal(true);
  protected readonly all = signal(false);
  protected readonly error = signal('');

  constructor() {
    void this.load(false);
  }

  protected async load(all: boolean): Promise<void> {
    this.all.set(all);
    this.loading.set(true);
    this.error.set('');
    try {
      this.rows.set((await (all ? api.listConnectionAudit(500) : api.listConnectionAudit(250, 7))) ?? []);
    } catch (e) {
      this.error.set(errorMessage(e, 'Failed to load the audit log'));
    } finally {
      this.loading.set(false);
    }
  }
}

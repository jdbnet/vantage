import { ChangeDetectionStrategy, Component, computed, input, linkedSignal, output, signal } from '@angular/core';
import { NgIcon, provideIcons } from '@ng-icons/core';
import { lucideFileDiff, lucideFileText, lucideTerminal, lucideTriangleAlert } from '@ng-icons/lucide';
import { HlmBadgeImports } from '@spartan-ng/helm/badge';
import { HlmButtonImports } from '@spartan-ng/helm/button';
import { HlmInputImports } from '@spartan-ng/helm/input';
import { HlmSpinnerImports } from '@spartan-ng/helm/spinner';
import { HlmTextareaImports } from '@spartan-ng/helm/textarea';
import type { AiItem } from './ai-session';
import { diffLines } from './diff';

/** Something the assistant wants to do, or did, on the server. */
@Component({
  selector: 'app-ai-action',
  imports: [HlmBadgeImports, HlmButtonImports, HlmInputImports, HlmSpinnerImports, HlmTextareaImports, NgIcon],
  providers: [provideIcons({ lucideFileDiff, lucideFileText, lucideTerminal, lucideTriangleAlert })],
  changeDetection: ChangeDetectionStrategy.OnPush,
  host: { class: 'block min-w-0' },
  template: `
    @let it = item();
    <div
      class="bg-card grid gap-2 rounded-lg border p-2.5 text-sm"
      [class.border-destructive]="it.level === 'dangerous' && it.status === 'pending'"
      [class.border-primary]="it.level !== 'dangerous' && it.status === 'pending'"
    >
      <div class="flex items-center gap-2">
        <ng-icon [name]="icon()" class="shrink-0" />
        <span class="min-w-0 flex-1 truncate font-medium">{{ title() }}</span>
        @if (it.status === 'running') {
          <hlm-spinner class="size-4" aria-label="Running" />
        } @else if (it.status !== 'pending') {
          <span hlmBadge [variant]="it.status === 'failed' ? 'destructive' : 'secondary'">{{ outcome() }}</span>
        }
      </div>

      @if (it.why) {
        <p class="text-muted-foreground text-xs wrap-break-word select-text">{{ it.why }}</p>
      }

      @if (it.tool === 'run_command') {
        @if (it.status === 'pending' && editing()) {
          <textarea hlmTextarea rows="3" class="font-mono text-xs" spellcheck="false" aria-label="Command" [value]="command()" (input)="command.set($any($event.target).value)"></textarea>
        } @else {
          <pre class="bg-muted max-h-40 overflow-auto rounded-md p-2 font-mono text-xs break-all whitespace-pre-wrap select-text">{{ it.command }}</pre>
        }
      } @else {
        <p class="font-mono text-xs break-all select-text">{{ it.path }}</p>
      }

      @if (diff(); as lines) {
        <div class="bg-muted max-h-60 overflow-auto rounded-md py-1 font-mono text-xs select-text" role="region" aria-label="Changes to the file" tabindex="0">
          @for (line of lines; track $index) {
            <div class="px-2 whitespace-pre" [class.text-success]="line.kind === 'add'" [class.text-danger]="line.kind === 'del'" [class.text-muted-foreground]="line.kind === 'skip'">{{ line.kind === 'add' ? '+ ' : line.kind === 'del' ? '- ' : '  ' }}{{ line.text }}</div>
          } @empty {
            <div class="text-muted-foreground px-2">No changes.</div>
          }
        </div>
      }

      @if (it.status === 'pending') {
        @if (it.level === 'dangerous') {
          <p class="text-destructive flex items-start gap-1.5 text-xs">
            <ng-icon name="lucideTriangleAlert" class="mt-0.5 shrink-0" />
            <span>Check this carefully: it {{ it.reasons?.join('; ') }}.</span>
          </p>
        }
        <form class="grid gap-2" (submit)="run($event)">
          @if (it.needs_sudo) {
            <div class="grid gap-1">
              <label class="text-xs" [for]="'sudo-' + it.id">Password for sudo, kept on this computer and not shown to the AI</label>
              <input hlmInput type="password" autocomplete="off" [id]="'sudo-' + it.id" [value]="sudo()" (input)="sudo.set($any($event.target).value)" />
            </div>
          }
          <div class="flex flex-wrap gap-2">
            <button hlmBtn size="sm" type="submit" [variant]="it.level === 'dangerous' ? 'destructive' : 'default'" [disabled]="sent() || (it.needs_sudo && !sudo())">
              {{ it.tool === 'write_file' ? 'Save file' : it.tool === 'read_file' ? 'Read' : 'Run' }}
            </button>
            <button hlmBtn size="sm" type="button" variant="outline" [disabled]="sent()" (click)="skip()">Reject</button>
            @if (it.tool === 'run_command' && !editing()) {
              <button hlmBtn size="sm" type="button" variant="ghost" (click)="editing.set(true)">Edit</button>
            }
            @if (!it.explanation) {
              <button hlmBtn size="sm" type="button" variant="ghost" (click)="explain.emit()">Explain</button>
            }
          </div>
        </form>
      }

      @if (it.explanation) {
        <p class="bg-muted rounded-md p-2 text-xs wrap-break-word whitespace-pre-wrap select-text">{{ it.explanation }}</p>
      }

      @if (it.output) {
        <details>
          <summary class="text-muted-foreground cursor-pointer text-xs">Output</summary>
          <pre class="bg-muted mt-1 max-h-60 overflow-auto rounded-md p-2 font-mono text-xs select-text">{{ it.output }}</pre>
        </details>
      }
    </div>
  `,
})
export class AiAction {
  readonly item = input.required<AiItem>();
  readonly approve = output<{ command?: string; sudo?: string }>();
  readonly reject = output<void>();
  readonly explain = output<void>();

  protected readonly editing = signal(false);
  protected readonly command = linkedSignal(() => this.item().command ?? '');
  protected readonly sudo = signal('');
  /** Stops a double click answering twice. */
  protected readonly sent = linkedSignal({ source: () => this.item().status, computation: () => false });

  protected readonly icon = computed(() =>
    this.item().tool === 'write_file' ? 'lucideFileDiff' : this.item().tool === 'read_file' ? 'lucideFileText' : 'lucideTerminal',
  );
  protected readonly title = computed(() => {
    const { tool, status } = this.item();
    const pending = status === 'pending';
    if (tool === 'write_file') return pending ? 'Change a file?' : 'File change';
    if (tool === 'read_file') return pending ? 'Read a file?' : 'File read';
    return pending ? 'Run a command?' : 'Command';
  });
  protected readonly outcome = computed(() => {
    const { status, exit, approval, tool } = this.item();
    if (status === 'rejected') return 'Rejected';
    const how = approval === 'auto' ? ' · auto' : '';
    if (tool === 'run_command' && exit !== undefined && exit >= 0) return `Exit ${exit}${how}`;
    return (status === 'failed' ? 'Failed' : 'Done') + how;
  });
  protected readonly diff = computed(() => {
    const { tool, before, after } = this.item();
    return tool === 'write_file' && after !== undefined ? diffLines(before ?? '', after) : null;
  });

  protected run(event: Event): void {
    event.preventDefault();
    if (this.sent() || (this.item().needs_sudo && !this.sudo())) return;
    this.sent.set(true);
    this.approve.emit({ command: this.editing() ? this.command() : undefined, sudo: this.sudo() || undefined });
    this.sudo.set('');
  }

  protected skip(): void {
    this.sent.set(true);
    this.reject.emit();
  }
}

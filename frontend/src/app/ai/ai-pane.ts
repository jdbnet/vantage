import {
  ChangeDetectionStrategy,
  Component,
  ElementRef,
  computed,
  effect,
  inject,
  input,
  output,
  signal,
  untracked,
  viewChild,
} from '@angular/core';
import { NgIcon, provideIcons } from '@ng-icons/core';
import { lucideHistory, lucideSettings, lucideSquare, lucideTextCursorInput, lucideTrash2, lucideX } from '@ng-icons/lucide';
import { toast } from '@spartan-ng/brain/sonner';
import { HlmBubbleImports } from '@spartan-ng/helm/bubble';
import { HlmButtonImports } from '@spartan-ng/helm/button';
import { HlmNativeSelectImports } from '@spartan-ng/helm/native-select';
import { HlmSpinnerImports } from '@spartan-ng/helm/spinner';
import { HlmTextareaImports } from '@spartan-ng/helm/textarea';
import { WorkspaceStore } from '../state/workspace.store';
import { Prompts } from '../ui/prompts';
import { AiAction } from './ai-action';
import { AiModelMenu } from './ai-model-menu';
import type { AiMode, AiSession } from './ai-session';
import { AiText } from './ai-text';

/** The assistant beside an SSH session. */
@Component({
  selector: 'app-ai-pane',
  imports: [AiAction, AiModelMenu, AiText, HlmBubbleImports, HlmButtonImports, HlmNativeSelectImports, HlmSpinnerImports, HlmTextareaImports, NgIcon],
  providers: [provideIcons({ lucideHistory, lucideSettings, lucideSquare, lucideTextCursorInput, lucideTrash2, lucideX })],
  changeDetection: ChangeDetectionStrategy.OnPush,
  host: {
    class: 'bg-card absolute inset-y-0 right-0 z-10 flex w-[26rem] max-w-full min-h-0 flex-col border-l md:static',
    role: 'complementary',
    'aria-label': 'AI assistant',
  },
  template: `
    <div class="flex items-center gap-1 border-b px-2 py-1">
      <h2 class="flex-1 truncate text-sm font-medium">Assistant</h2>
      <button hlmBtn size="icon-sm" variant="ghost" title="Activity log" aria-label="Activity log" (click)="workspace.openDialog({ type: 'ai-activity' })">
        <ng-icon name="lucideHistory" />
      </button>
      <button hlmBtn size="icon-sm" variant="ghost" title="Assistant settings" aria-label="Assistant settings" (click)="workspace.openDialog({ type: 'ai-settings' })">
        <ng-icon name="lucideSettings" />
      </button>
      <button hlmBtn size="icon-sm" variant="ghost" title="Clear chat" aria-label="Clear chat" [disabled]="!session().items().length" (click)="clear()">
        <ng-icon name="lucideTrash2" />
      </button>
      <button hlmBtn size="icon-sm" variant="ghost" aria-label="Close assistant" (click)="closed.emit()">
        <ng-icon name="lucideX" />
      </button>
    </div>

    <app-ai-model-menu class="border-b px-3 py-1.5" [started]="!!session().items().length" />

    <div class="flex items-center gap-2 border-b px-3 py-1.5">
      <label class="text-muted-foreground w-14 text-xs" [for]="modeId">Approval</label>
      <hlm-native-select [selectId]="modeId" size="sm" class="flex-1" [value]="session().mode()" (valueChange)="setMode($any($event))">
        <option value="ask" [selected]="session().mode() === 'ask'">Ask before everything</option>
        <option value="read" [selected]="session().mode() === 'read'">Run read-only unasked</option>
        <option value="yolo" [selected]="session().mode() === 'yolo'">YOLO: run without asking</option>
      </hlm-native-select>
    </div>
    @if (session().mode() === 'yolo') {
      <p class="border-destructive text-destructive border-b px-3 py-1.5 text-xs" role="status">
        YOLO is on. Commands run without asking, except ones Vantage recognises as dangerous.
      </p>
    }

    <div #log class="flex min-h-0 flex-1 flex-col gap-3 overflow-y-auto p-3" role="log" aria-live="polite" (scroll)="scrolled()">
      @for (item of session().items(); track item.id) {
        @switch (item.kind) {
          @case ('user') {
            <div hlmBubble align="end">
              <div hlmBubbleContent class="whitespace-pre-wrap select-text">{{ item.text }}</div>
            </div>
          }
          @case ('assistant') {
            <div hlmBubble variant="secondary" class="max-w-[90%]">
              <div hlmBubbleContent><app-ai-text [text]="item.text ?? ''" /></div>
            </div>
          }
          @case ('tool') {
            <app-ai-action
              [item]="item"
              (approve)="session().approve(item.id, $event.command, $event.sudo)"
              (reject)="session().reject(item.id)"
              (explain)="session().explain(item.id)"
            />
          }
          @case ('error') {
            <div hlmBubble variant="destructive">
              <div hlmBubbleContent class="select-text" role="alert">{{ item.text }}</div>
            </div>
          }
        }
      } @empty {
        <p class="text-muted-foreground m-auto max-w-64 text-center text-sm">
          Ask it to find a fault, fix something or set something up on this server. It asks before it runs anything.
        </p>
      }
      @if (session().running() && !session().waiting()) {
        <p class="text-muted-foreground flex items-center gap-2 text-xs"><hlm-spinner class="size-3.5" /> Working…</p>
      }
    </div>

    @if (session().error()) {
      <div class="text-destructive flex items-center gap-2 border-t px-3 py-2 text-xs" role="alert">
        <span class="flex-1">{{ session().error() }}</span>
        @if (!session().connected() && connId()) {
          <button hlmBtn size="xs" variant="outline" (click)="session().retry()">Retry</button>
        }
      </div>
    }

    <form class="grid gap-2 border-t p-2" (submit)="send($event)">
      <textarea
        #composer
        hlmTextarea
        rows="3"
        class="max-h-40 resize-none text-sm"
        aria-label="Message to the assistant"
        [placeholder]="connId() ? 'Why is nginx failing?' : 'Reconnect the session to use the assistant'"
        [value]="draft()"
        [disabled]="!session().connected()"
        (input)="draft.set($any($event.target).value)"
        (keydown)="key($event)"
      ></textarea>
      <div class="flex items-center gap-2">
        <button hlmBtn type="button" size="sm" variant="ghost" title="Add the text selected in the terminal" (click)="addSelection()">
          <ng-icon name="lucideTextCursorInput" /> Add selection
        </button>
        <span class="flex-1"></span>
        @if (session().running()) {
          <button hlmBtn type="button" size="sm" variant="outline" (click)="session().stop()"><ng-icon name="lucideSquare" /> Stop</button>
        } @else {
          <button hlmBtn type="submit" size="sm" [disabled]="!session().connected() || !draft().trim()">Send</button>
        }
      </div>
    </form>
  `,
})
export class AiPane {
  readonly session = input.required<AiSession>();
  readonly connId = input.required<string | null>();
  readonly selection = input.required<() => string>();
  readonly closed = output<void>();

  protected readonly workspace = inject(WorkspaceStore);
  private readonly prompts = inject(Prompts);
  private readonly log = viewChild.required<ElementRef<HTMLElement>>('log');
  private readonly composer = viewChild.required<ElementRef<HTMLTextAreaElement>>('composer');
  protected readonly draft = signal('');
  protected readonly modeId = 'ai-mode-' + crypto.randomUUID();
  /** Stays at the newest message unless the reader has scrolled up. */
  private follow = true;
  private readonly length = computed(() => {
    const items = this.session().items();
    const last = items.at(-1);
    return `${items.length}:${last?.text?.length}:${last?.status}:${last?.explanation}`;
  });

  constructor() {
    effect(() => {
      const connId = this.connId();
      const session = this.session();
      untracked(() => session.connect(connId));
    });
    effect(() => {
      this.length();
      if (!this.follow) return;
      const el = this.log().nativeElement;
      requestAnimationFrame(() => (el.scrollTop = el.scrollHeight));
    });
  }

  protected scrolled(): void {
    const el = this.log().nativeElement;
    this.follow = el.scrollHeight - el.scrollTop - el.clientHeight < 40;
  }

  protected key(event: KeyboardEvent): void {
    if (event.key === 'Enter' && !event.shiftKey && !event.isComposing) this.send(event);
  }

  protected send(event: Event): void {
    event.preventDefault();
    const text = this.draft().trim();
    if (!text || this.session().running()) return;
    this.follow = true;
    if (this.session().send(text)) this.draft.set('');
  }

  protected addSelection(): void {
    const text = this.selection()().trim();
    if (!text) {
      toast.info('Select some text in the terminal first');
      return;
    }
    this.draft.update((d) => `${d}${d && !d.endsWith('\n') ? '\n' : ''}\`\`\`\n${text}\n\`\`\`\n`);
    this.composer().nativeElement.focus();
  }

  protected async setMode(mode: AiMode): Promise<void> {
    if (mode === 'yolo') {
      const ok = await this.prompts.confirm({
        title: 'Turn on YOLO mode?',
        description:
          'The assistant will run commands and change files on this server without asking. Commands Vantage recognises as dangerous still ask, but no check can catch every one.',
        action: 'Turn on YOLO',
        destructive: true,
      });
      if (!ok) {
        // Put the menu back to the mode still in force.
        const current = this.session().mode();
        this.session().mode.set('yolo');
        setTimeout(() => this.session().mode.set(current));
        return;
      }
    }
    this.session().setMode(mode);
  }

  protected async clear(): Promise<void> {
    const ok = await this.prompts.confirm({
      title: 'Clear this chat?',
      description: 'The conversation about this server is deleted. The activity log is kept.',
      action: 'Clear chat',
      destructive: true,
    });
    if (ok) this.session().clear();
  }
}

import {
  ChangeDetectionStrategy,
  Component,
  DestroyRef,
  ElementRef,
  afterNextRender,
  computed,
  effect,
  inject,
  input,
  linkedSignal,
  signal,
  untracked,
  viewChild,
} from '@angular/core';
import { NgIcon, provideIcons } from '@ng-icons/core';
import {
  lucideChevronDown,
  lucideChevronUp,
  lucideKeyboard,
  lucideMinimize,
  lucideUpload,
  lucideX,
} from '@ng-icons/lucide';
import { toast } from '@spartan-ng/brain/sonner';
import { HlmAlertImports } from '@spartan-ng/helm/alert';
import { HlmButtonImports } from '@spartan-ng/helm/button';
import { HlmInputImports } from '@spartan-ng/helm/input';
import { AiPane } from '../ai/ai-pane';
import { AiSession } from '../ai/ai-session';
import { api, type HostProtocol } from '../core/api';
import { desktopToggleFullscreen, desktopWindowIsFullscreen } from '../core/desktopBridge';
import { saveBlobAsFile } from '../core/download';
import {
  fullscreenElementOf,
  useMacNativeFullscreen,
  type FullscreenDocument,
  type FullscreenHost,
} from '../core/fullscreen';
import { SidePanel } from '../files/side-panel';
import { AppStore } from '../state/app.store';
import { WorkspaceStore, type SessionHandle, type Tab } from '../state/workspace.store';
import { errorMessage, toastError } from '../ui/errors';
import { GuacSession } from './guac-session';
import { SessionState, type SessionHost } from './session-host';
import { SshSession } from './ssh-session';
import { acceptFiles, hasFiles } from '../files/upload';

/** One tab's live session: a terminal or a remote display, plus its file panel. */
@Component({
  selector: 'app-session-view',
  imports: [AiPane, HlmAlertImports, HlmButtonImports, HlmInputImports, NgIcon, SidePanel],
  providers: [
    provideIcons({
      lucideChevronDown,
      lucideChevronUp,
      lucideKeyboard,
      lucideMinimize,
      lucideUpload,
      lucideX,
    }),
  ],
  changeDetection: ChangeDetectionStrategy.OnPush,
  host: { class: 'flex h-full min-h-0 min-w-0 flex-1' },
  template: `
    <div #pane class="bg-background relative flex min-h-0 min-w-0 flex-1 flex-col">
      <div class="flex min-h-9 shrink-0 flex-wrap items-center gap-2 border-b px-3 py-1">
        <span
          class="size-2 shrink-0 rounded-full"
          [class]="state.ended() || state.problem() ? 'bg-destructive' : 'bg-primary'"
          aria-hidden="true"
        ></span>
        <p class="text-muted-foreground min-w-0 flex-1 truncate text-xs" role="status">
          {{ tab().label }} · {{ state.status() || 'Connected' }}
        </p>
        @if (state.serverBackOnline() && state.ended()) {
          <span class="text-xs">Server is back online</span>
        }
        @if (state.ended() && !state.problem()) {
          <button hlmBtn size="xs" (click)="reconnect()">Reconnect</button>
        }
        @if (tab().protocol !== 'ssh') {
          <button hlmBtn size="xs" variant="ghost" (click)="ctrlAltDelete()">
            <ng-icon name="lucideKeyboard" /> Ctrl+Alt+Del
          </button>
        }
        @if (fullscreen()) {
          <button hlmBtn size="xs" variant="outline" (click)="toggleFullscreen()">
            <ng-icon name="lucideMinimize" /> Exit full screen
          </button>
        }
      </div>

      @if (searchOpen()) {
        <form
          role="search"
          class="bg-popover absolute top-11 right-3 z-20 flex items-center gap-1 rounded-lg border p-1 shadow-lg"
          (submit)="find($event, 'next')"
        >
          <input
            #searchBox
            hlmInput
            class="h-8 w-48"
            aria-label="Find in terminal"
            placeholder="Find"
            [value]="query()"
            (input)="query.set($any($event.target).value)"
            (keydown)="searchKey($event)"
          />
          <button hlmBtn type="button" size="icon-sm" variant="ghost" aria-label="Previous match" (click)="find($event, 'prev')">
            <ng-icon name="lucideChevronUp" />
          </button>
          <button hlmBtn type="submit" size="icon-sm" variant="ghost" aria-label="Next match">
            <ng-icon name="lucideChevronDown" />
          </button>
          <button hlmBtn type="button" size="icon-sm" variant="ghost" aria-label="Close find" (click)="closeSearch()">
            <ng-icon name="lucideX" />
          </button>
        </form>
      }

      @if (state.hostKey(); as key) {
        <div hlmAlert class="m-3 w-auto" [variant]="key.status === 'mismatch' ? 'destructive' : 'default'">
          <h2 hlmAlertTitle>
            {{ key.status === 'mismatch' ? 'Host key has changed' : 'Unknown host key' }}
          </h2>
          <div hlmAlertDescription class="grid gap-2">
            <p>
              @if (key.status === 'mismatch') {
                The key for {{ key.hostname }}:{{ key.port }} is not the one stored. This can mean the
                connection is being intercepted.
              } @else {
                First connection to {{ key.hostname }}:{{ key.port }}. Check the fingerprint before
                accepting it.
              }
            </p>
            <p class="font-mono text-xs break-all">{{ key.key_type }} {{ key.fingerprint }}</p>
            @if (key.previous) {
              <p class="font-mono text-xs break-all">Stored: {{ key.previous }}</p>
            }
            <div class="flex gap-2">
              <button hlmBtn size="sm" variant="outline" (click)="replyHostKey(false, false)">Reject</button>
              @if (key.status === 'mismatch') {
                <button hlmBtn size="sm" variant="destructive" (click)="replyHostKey(true, true)">
                  Replace stored key
                </button>
              } @else {
                <button hlmBtn size="sm" (click)="replyHostKey(true, false)">Accept</button>
              }
            </div>
          </div>
        </div>
      }

      @if (state.problem(); as problem) {
        <div hlmAlert variant="destructive" class="m-3 flex w-auto items-center justify-between gap-3">
          <p hlmAlertDescription>{{ problem }}</p>
          <button hlmBtn size="sm" (click)="reconnect()">Reconnect</button>
        </div>
      }

      <div
        class="relative flex min-h-0 flex-1 flex-col"
        (dragover)="dragOver($event)"
        (dragleave)="dragLeave($event)"
        (drop)="drop($event)"
      >
        @if (tab().protocol === 'ssh') {
          <div #terminal class="terminal-host min-h-0 flex-1 overflow-hidden px-2"></div>
        } @else {
          <button
            #display
            type="button"
            class="guac-display min-h-0 flex-1"
            [class.guac-mac-cursor]="macCursor"
            aria-label="Remote display"
            (keydown.enter)="$event.preventDefault()"
            (keydown.space)="$event.preventDefault()"
          ></button>
          <textarea
            #clipboard
            readonly
            tabindex="-1"
            aria-hidden="true"
            class="fixed top-0 -left-[9999px] size-px opacity-0"
          ></textarea>
        }
        @if (dragging()) {
          <div class="bg-background/80 border-primary pointer-events-none absolute inset-2 z-10 flex flex-col items-center justify-center gap-2 rounded-lg border-2 border-dashed">
            <ng-icon name="lucideUpload" class="text-2xl" />
            <p class="text-sm font-medium">Drop to copy to the Vantage drive</p>
          </div>
        }
      </div>
    </div>

    @if (aiVisible()) {
      <app-ai-pane [session]="ai" [connId]="state.connId()" [selection]="selection" (closed)="workspace.aiPanelOpen.set(false)" />
    }

    @if (panelVisible()) {
      <app-side-panel
        [kind]="tab().protocol === 'ssh' ? 'sftp' : 'shared'"
        [connId]="state.connId()"
        [hostId]="tab().hostId"
        (closed)="workspace.filesPanelOpen.set(false)"
      />
    }
  `,
})
export class SessionView implements SessionHandle {
  readonly tab = input.required<Tab>();
  readonly visible = input.required<boolean>();

  protected readonly workspace = inject(WorkspaceStore);
  private readonly app = inject(AppStore);
  private readonly element = inject<ElementRef<HTMLElement>>(ElementRef);

  private readonly pane = viewChild.required<ElementRef<HTMLElement>>('pane');
  private readonly terminalRef = viewChild<ElementRef<HTMLElement>>('terminal');
  private readonly displayRef = viewChild<ElementRef<HTMLElement>>('display');
  private readonly clipboardRef = viewChild<ElementRef<HTMLTextAreaElement>>('clipboard');
  private readonly searchBox = viewChild<ElementRef<HTMLInputElement>>('searchBox');

  protected readonly state = new SessionState();
  private ssh: SshSession | null = null;
  private guac: GuacSession | null = null;

  /** Lives with the tab, so the chat carries on while its pane is closed. */
  protected readonly ai = new AiSession();
  protected readonly selection = () => this.ssh?.selection() ?? '';
  protected readonly aiVisible = computed(
    () =>
      this.workspace.aiPanelOpen() &&
      this.tab().protocol === 'ssh' &&
      !this.poppedOut() &&
      this.workspace.activeTab()?.id === this.tab().id,
  );

  protected readonly searchOpen = signal(false);
  protected readonly query = signal('');
  protected readonly dragging = signal(false);
  protected readonly fullscreen = computed(() => Boolean(this.workspace.fullscreenTabs()[this.tab().id]));
  protected readonly macCursor = /Mac/i.test(navigator.userAgent);
  private readonly poppedOut = computed(() => Boolean(this.workspace.popouts()[this.tab().id]));
  private readonly moved = linkedSignal(() => this.poppedOut());
  protected readonly panelVisible = computed(
    () =>
      this.workspace.filesPanelOpen() &&
      !this.poppedOut() &&
      this.workspace.activeTab()?.id === this.tab().id &&
      this.workspace.filesPanelLabel() !== null,
  );

  private homeMarker: Comment | null = null;
  private boundDoc: Document | null = null;
  private readonly onFullscreenChange = () => {
    const doc = this.pane().nativeElement.ownerDocument;
    this.setFullscreen(fullscreenElementOf(doc) === this.pane().nativeElement);
  };
  private readonly onDocumentVisibility = () => {
    if (this.pane().nativeElement.ownerDocument.visibilityState !== 'visible') return;
    this.ssh?.ping();
    this.ssh?.fitAndResize();
    this.guac?.fitDisplay();
  };
  private readonly onWindowResize = () => {
    if (!useMacNativeFullscreen() || !this.fullscreen()) return;
    void desktopWindowIsFullscreen()
      .then((on) => this.setFullscreen(on))
      .catch(() => {});
  };

  constructor() {
    afterNextRender(() => this.start());

    effect(() => {
      // Refit once the pane is laid out again.
      const visible = this.visible() || this.poppedOut();
      if (!visible) return;
      untracked(() => this.refit(!this.searchOpen()));
    });

    effect(() => {
      this.panelVisible();
      untracked(() => this.refit(false));
    });

    effect(() => {
      this.aiVisible();
      untracked(() => this.refit(false));
    });

    // A closed pane must still drop its socket when the session ends.
    effect(() => {
      const connId = this.state.connId();
      untracked(() => {
        if (!connId) this.ai.connect(null);
      });
    });

    effect(() => {
      const waiting = this.ai.waiting();
      untracked(() => this.workspace.aiWaiting.update((all) => ({ ...all, [this.tab().id]: waiting })));
    });

    effect(() => {
      this.app.settings();
      untracked(() => this.ssh?.applySettings());
    });

    effect(() => {
      const handle = this.workspace.popouts()[this.tab().id];
      untracked(() => this.place(handle?.mount ?? null));
    });

    inject(DestroyRef).onDestroy(() => {
      this.unbindDocument();
      window.removeEventListener('resize', this.onWindowResize);
      this.ai.close();
      this.ssh?.destroy();
      this.guac?.destroy();
      this.homeMarker?.remove();
      this.workspace.unregister(this.tab().id);
    });
  }

  private start(): void {
    const tab = this.tab();
    const host: SessionHost = {
      hostId: () => this.tab().hostId,
      protocol: (): HostProtocol => this.tab().protocol,
      visible: () => this.visible() || this.poppedOut(),
      settings: () => this.app.settings(),
      broadcast: (data) => this.workspace.broadcastFrom(this.tab().id, data),
      connIdChanged: (_prev, next) => this.workspace.setConnection(this.tab().id, next),
      openSearch: () => this.openSearch(),
    };
    const terminal = this.terminalRef()?.nativeElement;
    const display = this.displayRef()?.nativeElement;
    const clipboard = this.clipboardRef()?.nativeElement;
    if (terminal) {
      this.ssh = new SshSession(terminal, host, this.state);
      this.ssh.start();
    } else if (display && clipboard) {
      this.guac = new GuacSession(display, clipboard, host, this.state, {
        fileReceived: (name, data) => void this.receive(name, data),
      });
      this.guac.start();
    }
    this.bindDocument();
    window.addEventListener('resize', this.onWindowResize);
    this.workspace.register(tab.id, this);
    this.refit(true);
  }

  private bindDocument(): void {
    this.unbindDocument();
    const doc = this.pane().nativeElement.ownerDocument;
    doc.addEventListener('fullscreenchange', this.onFullscreenChange);
    doc.addEventListener('webkitfullscreenchange', this.onFullscreenChange);
    doc.addEventListener('visibilitychange', this.onDocumentVisibility);
    this.boundDoc = doc;
  }

  private unbindDocument(): void {
    this.boundDoc?.removeEventListener('fullscreenchange', this.onFullscreenChange);
    this.boundDoc?.removeEventListener('webkitfullscreenchange', this.onFullscreenChange);
    this.boundDoc?.removeEventListener('visibilitychange', this.onDocumentVisibility);
    this.boundDoc = null;
  }

  /** Moves this view into a pop-out window, or back again. */
  private place(mount: HTMLElement | null): void {
    const el = this.element.nativeElement;
    if (mount) {
      if (el.parentElement === mount) return;
      this.homeMarker = el.ownerDocument.createComment('session');
      el.before(this.homeMarker);
      mount.appendChild(el);
    } else if (this.homeMarker) {
      this.homeMarker.replaceWith(el);
      this.homeMarker = null;
    } else {
      return;
    }
    // Listeners and the terminal renderer belong to a window.
    requestAnimationFrame(() => {
      this.bindDocument();
      this.ssh?.relayout();
      this.guac?.relayout();
    });
  }

  private refit(focus: boolean): void {
    requestAnimationFrame(() => {
      this.ssh?.fitAndResize();
      this.guac?.fitDisplay();
      this.guac?.scheduleRemoteResize();
      if (focus && this.workspace.activeTab()?.id === this.tab().id) {
        this.ssh?.focus();
        this.guac?.focus();
        this.ssh?.ping();
      }
    });
  }

  private setFullscreen(on: boolean): void {
    this.workspace.fullscreenTabs.update((all) => ({ ...all, [this.tab().id]: on }));
    this.refit(on);
  }

  async toggleFullscreen(): Promise<void> {
    const el = this.pane().nativeElement as FullscreenHost;
    try {
      if (useMacNativeFullscreen()) {
        this.setFullscreen(await desktopToggleFullscreen());
        return;
      }
      const doc = el.ownerDocument as FullscreenDocument;
      if (fullscreenElementOf(doc)) {
        if (doc.exitFullscreen) await doc.exitFullscreen();
        else await doc.webkitExitFullscreen?.();
      } else if (el.requestFullscreen) await el.requestFullscreen();
      else await el.webkitRequestFullscreen?.();
    } catch (e) {
      toastError(e, 'Full screen is not available');
    }
  }

  send(data: string): void {
    this.ssh?.send(data);
    this.guac?.send(data);
  }

  reconnect(): void {
    this.ssh?.reconnect();
    this.guac?.reconnect();
  }

  relayout(): void {
    this.refit(true);
  }

  protected ctrlAltDelete(): void {
    this.guac?.sendCtrlAltDelete();
  }

  protected replyHostKey(accept: boolean, replace: boolean): void {
    this.ssh?.replyHostKey(accept, replace);
  }

  private openSearch(): void {
    this.searchOpen.set(true);
    requestAnimationFrame(() => this.searchBox()?.nativeElement.select());
  }

  protected closeSearch(): void {
    this.searchOpen.set(false);
    this.ssh?.focus();
  }

  protected find(event: Event, direction: 'next' | 'prev'): void {
    event.preventDefault();
    this.ssh?.find(this.query(), direction);
  }

  protected searchKey(event: KeyboardEvent): void {
    if (event.key === 'Escape') {
      event.preventDefault();
      this.closeSearch();
    } else if (event.key === 'Enter' && event.shiftKey) {
      this.find(event, 'prev');
    }
  }

  protected dragOver(event: DragEvent): void {
    if (!hasFiles(event)) return;
    acceptFiles(event);
    if (this.tab().protocol === 'rdp' && !this.tab().ephemeral) this.dragging.set(true);
  }

  protected dragLeave(event: DragEvent): void {
    const to = event.relatedTarget as Node | null;
    if (!to || !(event.currentTarget as HTMLElement).contains(to)) this.dragging.set(false);
  }

  protected drop(event: DragEvent): void {
    if (!hasFiles(event)) return;
    // Without this the browser would navigate away and drop every session.
    acceptFiles(event);
    this.dragging.set(false);
    this.sendFiles(Array.from(event.dataTransfer?.files ?? []));
  }

  sendFiles(files: File[]): void {
    const tab = this.tab();
    if (tab.protocol === 'ssh') {
      this.workspace.filesPanelOpen.set(true);
      toast.info('Drop files onto the SFTP panel to upload them');
    } else if (tab.protocol === 'rdp' && !tab.ephemeral) {
      void this.upload(files);
    } else {
      toast.info('File transfer is only available for SSH and saved RDP hosts');
    }
  }

  private async upload(files: File[]): Promise<void> {
    for (const file of files) {
      const id = toast.loading(`Copying ${file.name}…`);
      try {
        await api.sharedUpload(this.tab().hostId, '/', file);
        toast.success(`${file.name} is on the Vantage drive`, { id });
      } catch (e) {
        toast.error(`${file.name}: ${errorMessage(e, 'upload failed')}`, { id });
      }
    }
  }

  private async receive(name: string, data: Blob): Promise<void> {
    try {
      await saveBlobAsFile(data, name);
      toast.success(`Received ${name} from the remote desktop`);
    } catch (e) {
      toastError(e, `Could not save ${name}`);
    }
  }
}

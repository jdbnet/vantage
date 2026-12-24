import {
  ChangeDetectionStrategy,
  Component,
  DestroyRef,
  computed,
  effect,
  inject,
  input,
  output,
  signal,
  untracked,
} from '@angular/core';
import { NgIcon, provideIcons } from '@ng-icons/core';
import {
  lucideArrowUp,
  lucideDownload,
  lucideFile,
  lucideFolder,
  lucideFolderPlus,
  lucidePencil,
  lucideRefreshCw,
  lucideTrash2,
  lucideUpload,
  lucideX,
} from '@ng-icons/lucide';
import { HlmButtonImports } from '@spartan-ng/helm/button';
import { HlmProgressImports } from '@spartan-ng/helm/progress';
import { HlmSpinnerImports } from '@spartan-ng/helm/spinner';
import type { SftpEntry } from '../core/api';
import { saveRemoteFile } from '../core/download';
import { AppStore } from '../state/app.store';
import { errorMessage, toastError } from '../ui/errors';
import { fmtSize, isDir, sortEntries } from '../ui/format';
import { Prompts } from '../ui/prompts';
import { joinPath, parentPath, sftpSource, sharedSource, type PanelSource, type UploadItem } from './transfer';

/** The file list beside a session: SFTP for SSH, the Vantage drive for RDP. */
@Component({
  selector: 'app-side-panel',
  imports: [HlmButtonImports, HlmProgressImports, HlmSpinnerImports, NgIcon],
  providers: [
    provideIcons({
      lucideArrowUp,
      lucideDownload,
      lucideFile,
      lucideFolder,
      lucideFolderPlus,
      lucidePencil,
      lucideRefreshCw,
      lucideTrash2,
      lucideUpload,
      lucideX,
    }),
  ],
  changeDetection: ChangeDetectionStrategy.OnPush,
  host: {
    class: 'bg-card absolute inset-y-0 right-0 z-10 flex w-80 max-w-full min-h-0 flex-col border-l md:static',
    role: 'complementary',
    '[attr.aria-label]': 'title()',
    '(dragover)': 'dragOver($event)',
    '(dragleave)': 'dragLeave($event)',
    '(drop)': 'drop($event)',
  },
  template: `
    <div class="flex items-center gap-1 border-b px-2 py-1">
      <h2 class="flex-1 truncate text-sm font-medium">{{ title() }}</h2>
      <button hlmBtn size="icon-sm" variant="ghost" aria-label="Up one folder" [disabled]="atRoot()" (click)="up()">
        <ng-icon name="lucideArrowUp" />
      </button>
      <button hlmBtn size="icon-sm" variant="ghost" aria-label="Refresh" [disabled]="!source()" (click)="load()">
        <ng-icon name="lucideRefreshCw" />
      </button>
      <button hlmBtn size="icon-sm" variant="ghost" aria-label="New folder" [disabled]="!source()" (click)="mkdir()">
        <ng-icon name="lucideFolderPlus" />
      </button>
      <label class="hover:bg-muted focus-within:ring-ring/50 flex size-8 cursor-pointer items-center justify-center rounded-md focus-within:ring-3">
        <span class="sr-only">Upload files</span>
        <ng-icon name="lucideUpload" />
        <input type="file" multiple class="sr-only" [disabled]="!source()" (change)="pick($event)" />
      </label>
      <button hlmBtn size="icon-sm" variant="ghost" aria-label="Close panel" (click)="closed.emit()">
        <ng-icon name="lucideX" />
      </button>
    </div>

    @if (kind() === 'shared') {
      <p class="text-muted-foreground border-b px-3 py-2 text-xs">
        These files appear in Windows as the <strong>Vantage</strong> drive. To send a file back to
        this computer, copy it into the drive's <strong>Download</strong> folder.
      </p>
      @if (remoteGuacdWithoutSync()) {
        <p class="text-destructive border-b px-3 py-2 text-xs" role="alert">
          guacd is on another machine and sync is not set up, so it cannot see these files. Set a sync
          server in Settings, or run guacd on this computer.
        </p>
      }
    }

    <p class="text-muted-foreground truncate border-b px-3 py-1 font-mono text-xs">{{ path() || '~' }}</p>

    @if (error()) {
      <p class="text-destructive px-3 py-2 text-xs" role="alert">{{ error() }}</p>
    }

    <div class="relative min-h-0 flex-1 overflow-y-auto" [class.bg-muted]="dragging()">
      @if (!source()) {
        <p class="text-muted-foreground p-3 text-sm">SFTP unlocks when the shell session is ready.</p>
      } @else if (busy() && !entries().length) {
        <div class="flex justify-center p-6"><hlm-spinner /></div>
      } @else {
        <ul>
          @for (entry of entries(); track entry.filename) {
            <li class="group hover:bg-muted/60 flex items-center gap-1 px-2">
              @if (isDir(entry.st_mode)) {
                <button type="button" class="flex min-h-8 min-w-0 flex-1 items-center gap-2 text-left text-sm" (click)="enter(entry)">
                  <ng-icon name="lucideFolder" class="shrink-0" />
                  <span class="truncate">{{ entry.filename }}</span>
                </button>
              } @else {
                <span class="flex min-h-8 min-w-0 flex-1 items-center gap-2 text-sm" [title]="entry.filename">
                  <ng-icon name="lucideFile" class="text-muted-foreground shrink-0" />
                  <span class="truncate">{{ entry.filename }}</span>
                  <span class="text-muted-foreground ml-auto shrink-0 text-xs">{{ fmtSize(entry.st_size) }}</span>
                </span>
                <button hlmBtn size="icon-xs" variant="ghost" [attr.aria-label]="'Download ' + entry.filename" (click)="download(entry)">
                  <ng-icon name="lucideDownload" />
                </button>
              }
              <button hlmBtn size="icon-xs" variant="ghost" [attr.aria-label]="'Rename ' + entry.filename" (click)="rename(entry)">
                <ng-icon name="lucidePencil" />
              </button>
              <button hlmBtn size="icon-xs" variant="ghost" [attr.aria-label]="'Delete ' + entry.filename" (click)="remove(entry)">
                <ng-icon name="lucideTrash2" />
              </button>
            </li>
          } @empty {
            <li class="text-muted-foreground p-3 text-sm">Empty folder. Drop files here to upload.</li>
          }
        </ul>
      }
    </div>

    @if (uploads().length) {
      <ul class="border-t p-2" aria-label="Uploads">
        @for (item of uploads(); track item.id) {
          <li class="grid gap-1 py-1 text-xs">
            <span class="truncate">{{ item.name }} · {{ item.percent }}%</span>
            <hlm-progress [value]="item.percent" [attr.aria-label]="'Uploading ' + item.name">
              <hlm-progress-indicator />
            </hlm-progress>
          </li>
        }
      </ul>
    }
  `,
})
export class SidePanel {
  readonly kind = input.required<'sftp' | 'shared'>();
  readonly connId = input<string | null>(null);
  readonly hostId = input.required<string>();
  readonly closed = output<void>();

  private readonly prompts = inject(Prompts);
  private readonly app = inject(AppStore);

  protected readonly isDir = isDir;
  protected readonly fmtSize = fmtSize;

  protected readonly path = signal('');
  protected readonly entries = signal<SftpEntry[]>([]);
  protected readonly error = signal('');
  protected readonly busy = signal(false);
  protected readonly dragging = signal(false);
  protected readonly uploads = signal<UploadItem[]>([]);

  protected readonly title = computed(() => (this.kind() === 'sftp' ? 'SFTP' : 'Shared files'));
  protected readonly atRoot = computed(() => this.path() === '' || this.path() === '/');
  protected readonly source = computed<PanelSource | null>(() => {
    if (this.kind() === 'shared') return sharedSource(this.hostId());
    const connId = this.connId();
    return connId ? sftpSource(connId) : null;
  });
  protected readonly remoteGuacdWithoutSync = computed(() => {
    const s = this.app.settings();
    if (!this.app.desktop() || !s || s.sync_url) return false;
    return !/^(127\.|localhost|\[?::1\]?)/.test(s.guacd_addr || '127.0.0.1');
  });

  private loadSeq = 0;
  private uploadId = 0;

  constructor() {
    effect(() => {
      this.source();
      untracked(() => {
        this.path.set(this.kind() === 'shared' ? '/' : '');
        this.entries.set([]);
        void this.load();
      });
    });
    // The remote desktop writes to the drive without telling us.
    const timer = window.setInterval(() => {
      if (this.kind() === 'shared' && document.visibilityState === 'visible' && !this.busy()) {
        void this.load(true);
      }
    }, 3000);
    inject(DestroyRef).onDestroy(() => window.clearInterval(timer));
  }

  protected async load(quiet = false): Promise<void> {
    const source = this.source();
    const seq = ++this.loadSeq;
    if (!source) return;
    if (!quiet) {
      this.busy.set(true);
      this.error.set('');
    }
    try {
      const listing = await source.list(this.path());
      if (seq !== this.loadSeq) return;
      this.path.set(listing.path);
      this.entries.set(sortEntries(listing.entries ?? []));
    } catch (e) {
      if (seq === this.loadSeq && !quiet) this.error.set(errorMessage(e, 'Could not list the folder'));
    } finally {
      if (seq === this.loadSeq) this.busy.set(false);
    }
  }

  private go(path: string): void {
    this.path.set(path);
    this.entries.set([]);
    void this.load();
  }

  protected enter(entry: SftpEntry): void {
    this.go(joinPath(this.path(), entry.filename));
  }

  protected up(): void {
    this.go(parentPath(this.path()));
  }

  protected async mkdir(): Promise<void> {
    const source = this.source();
    const folder = this.path();
    const name = await this.prompts.text({ title: 'New folder', label: 'Folder name', action: 'Create' });
    if (!source || !name) return;
    await this.run(() => source.mkdir(joinPath(folder, name)), 'Could not create the folder');
  }

  protected async rename(entry: SftpEntry): Promise<void> {
    const source = this.source();
    const folder = this.path();
    const name = await this.prompts.text({ title: `Rename ${entry.filename}`, label: 'New name', value: entry.filename });
    if (!source || !name || name === entry.filename) return;
    await this.run(
      () => source.rename(joinPath(folder, entry.filename), joinPath(folder, name)),
      'Could not rename',
    );
  }

  protected async remove(entry: SftpEntry): Promise<void> {
    const source = this.source();
    const folder = this.path();
    const ok = await this.prompts.confirm({
      title: `Delete ${entry.filename}?`,
      description: isDir(entry.st_mode) ? 'Everything inside the folder is deleted too.' : 'This cannot be undone.',
      action: 'Delete',
      destructive: true,
    });
    if (!source || !ok) return;
    await this.run(() => source.remove(joinPath(folder, entry.filename)), 'Could not delete');
  }

  protected async download(entry: SftpEntry): Promise<void> {
    const source = this.source();
    if (!source) return;
    try {
      await saveRemoteFile(source.downloadUrl(joinPath(this.path(), entry.filename)), entry.filename);
    } catch (e) {
      toastError(e, 'Download failed');
    }
  }

  private async run(action: () => Promise<void>, failure: string): Promise<void> {
    try {
      await action();
    } catch (e) {
      toastError(e, failure);
    }
    await this.load();
  }

  protected pick(event: Event): void {
    const input = event.target as HTMLInputElement;
    const files = Array.from(input.files ?? []);
    input.value = '';
    void this.upload(files);
  }

  protected dragOver(event: DragEvent): void {
    if (!event.dataTransfer?.types.includes('Files')) return;
    event.preventDefault();
    this.dragging.set(true);
  }

  protected dragLeave(event: DragEvent): void {
    const to = event.relatedTarget as Node | null;
    if (!to || !(event.currentTarget as HTMLElement).contains(to)) this.dragging.set(false);
  }

  protected drop(event: DragEvent): void {
    if (!event.dataTransfer?.types.includes('Files')) return;
    event.preventDefault();
    this.dragging.set(false);
    void this.upload(Array.from(event.dataTransfer.files));
  }

  private async upload(files: File[]): Promise<void> {
    const source = this.source();
    const folder = this.path();
    if (!source) return;
    for (const file of files) {
      const id = ++this.uploadId;
      this.uploads.update((all) => [...all, { id, name: file.name, percent: 0 }]);
      try {
        await source.upload(folder, file, (loaded, total) => {
          const percent = total ? Math.round((loaded / total) * 100) : 0;
          this.uploads.update((all) => all.map((u) => (u.id === id ? { ...u, percent } : u)));
        });
      } catch (e) {
        toastError(e, `Could not upload ${file.name}`);
      } finally {
        this.uploads.update((all) => all.filter((u) => u.id !== id));
      }
    }
    await this.load();
  }
}

import { ChangeDetectionStrategy, Component, DestroyRef, effect, inject, input, output, signal, untracked } from '@angular/core';
import { DomSanitizer, type SafeResourceUrl } from '@angular/platform-browser';
import { NgIcon, provideIcons } from '@ng-icons/core';
import { lucideX } from '@ng-icons/lucide';
import { HlmButtonImports } from '@spartan-ng/helm/button';
import { apiFetch } from '../core/api';
import { errorMessage } from '../ui/errors';

export interface PreviewTarget {
  name: string;
  size: number;
  url: string;
}

type Kind = 'text' | 'image' | 'pdf' | 'audio' | 'none';

const TEXT_LIMIT = 1024 * 1024;
const BINARY_LIMIT = 50 * 1024 * 1024;
const MIME: Record<string, string> = {
  png: 'image/png',
  jpg: 'image/jpeg',
  jpeg: 'image/jpeg',
  gif: 'image/gif',
  webp: 'image/webp',
  svg: 'image/svg+xml',
  pdf: 'application/pdf',
  mp3: 'audio/mpeg',
  wav: 'audio/wav',
  ogg: 'audio/ogg',
  m4a: 'audio/mp4',
};

function extension(name: string): string {
  return name.slice(name.lastIndexOf('.') + 1).toLowerCase();
}

function kindOf(name: string): Kind {
  const ext = extension(name);
  const mime = MIME[ext];
  if (mime?.startsWith('image/')) return 'image';
  if (mime?.startsWith('audio/')) return 'audio';
  if (mime === 'application/pdf') return 'pdf';
  return /^(txt|md|json|csv|log|js|ts|vue|go|py|css|html|xml|ya?ml|sh|conf|ini|toml|env)$/.test(ext) ? 'text' : 'none';
}

@Component({
  selector: 'app-file-preview',
  imports: [HlmButtonImports, NgIcon],
  providers: [provideIcons({ lucideX })],
  changeDetection: ChangeDetectionStrategy.OnPush,
  host: {
    class: 'bg-card absolute inset-0 z-10 flex min-h-0 flex-col border-l xl:static xl:w-96',
    role: 'region',
    '[attr.aria-label]': '"Preview of " + file().name',
    '(keydown.escape)': 'closed.emit()',
  },
  template: `
    <div class="flex items-center gap-2 border-b px-3 py-1">
      <h3 class="flex-1 truncate text-sm font-medium">{{ file().name }}</h3>
      <button hlmBtn size="icon-sm" variant="ghost" aria-label="Close preview" (click)="closed.emit()">
        <ng-icon name="lucideX" />
      </button>
    </div>
    <div class="min-h-0 flex-1 overflow-auto p-3">
      @if (message()) {
        <p class="text-muted-foreground text-sm">{{ message() }}</p>
      } @else if (kind() === 'text') {
        <pre class="font-mono text-xs whitespace-pre-wrap">{{ text() }}</pre>
      } @else if (blobUrl(); as url) {
        @switch (kind()) {
          @case ('image') {
            <img [src]="url" [alt]="file().name" class="mx-auto max-w-full" />
          }
          @case ('audio') {
            <audio [src]="url" controls class="w-full"></audio>
          }
          @case ('pdf') {
            <iframe [src]="frameUrl()" [title]="file().name" class="h-full w-full border-0"></iframe>
          }
        }
      }
    </div>
  `,
})
export class FilePreview {
  readonly file = input.required<PreviewTarget>();
  readonly closed = output<void>();

  private readonly sanitizer = inject(DomSanitizer);

  protected readonly kind = signal<Kind>('none');
  protected readonly message = signal('');
  protected readonly text = signal('');
  protected readonly blobUrl = signal('');
  protected readonly frameUrl = signal<SafeResourceUrl | null>(null);
  private abort: AbortController | null = null;

  constructor() {
    effect(() => {
      const file = this.file();
      untracked(() => void this.load(file));
    });
    inject(DestroyRef).onDestroy(() => this.clear());
  }

  private clear(): void {
    this.abort?.abort();
    if (this.blobUrl()) URL.revokeObjectURL(this.blobUrl());
    this.blobUrl.set('');
    this.frameUrl.set(null);
    this.text.set('');
  }

  private async load(file: PreviewTarget): Promise<void> {
    this.clear();
    const kind = kindOf(file.name);
    this.kind.set(kind);
    if (kind === 'none') return this.message.set('No preview for this type of file.');
    if (file.size > (kind === 'text' ? TEXT_LIMIT : BINARY_LIMIT)) {
      return this.message.set('This file is too large to preview.');
    }
    this.message.set('Loading…');
    const abort = (this.abort = new AbortController());
    try {
      const res = await apiFetch(file.url, { signal: abort.signal });
      if (!res.ok) {
        const data = (await res.json().catch(() => ({}))) as { error?: string };
        return this.message.set(data.error || 'Could not load the preview');
      }
      if (kind === 'text') {
        this.text.set(await res.text());
      } else {
        // The type comes from the name, so a file can never be shown as a web page.
        const blob = new Blob([await res.arrayBuffer()], { type: MIME[extension(file.name)] });
        if (abort.signal.aborted) return;
        const url = URL.createObjectURL(blob);
        this.blobUrl.set(url);
        if (kind === 'pdf') this.frameUrl.set(this.sanitizer.bypassSecurityTrustResourceUrl(url));
      }
      this.message.set('');
    } catch (e) {
      if (!abort.signal.aborted) this.message.set(errorMessage(e, 'Could not load the preview'));
    }
  }
}

import {
  ChangeDetectionStrategy,
  Component,
  DestroyRef,
  computed,
  effect,
  inject,
  input,
  signal,
  untracked,
} from '@angular/core';
import { NgIcon, provideIcons } from '@ng-icons/core';
import {
  lucideChevronRight,
  lucideClipboardPaste,
  lucideCopy,
  lucideDownload,
  lucideFile,
  lucideFolder,
  lucideFolderPlus,
  lucideFolderUp,
  lucideHardDrive,
  lucidePencil,
  lucidePlus,
  lucideRefreshCw,
  lucideSend,
  lucideServer,
  lucideTerminal,
  lucideTrash2,
  lucideUpload,
  lucideX,
} from '@ng-icons/lucide';
import { toast } from '@spartan-ng/brain/sonner';
import { HlmButtonImports } from '@spartan-ng/helm/button';
import { HlmCheckboxImports } from '@spartan-ng/helm/checkbox';
import { HlmDialogImports } from '@spartan-ng/helm/dialog';
import { HlmDropdownMenuImports } from '@spartan-ng/helm/dropdown-menu';
import { HlmNativeSelectImports } from '@spartan-ng/helm/native-select';
import { HlmProgressImports } from '@spartan-ng/helm/progress';
import { HlmSpinnerImports } from '@spartan-ng/helm/spinner';
import {
  api,
  isDesktopShell,
  type FileTransfer,
  type HostKeyChallenge,
  type RemoteRow,
  type SftpEntry,
} from '../core/api';
import { saveRemoteFile } from '../core/download';
import { WorkspaceStore } from '../state/workspace.store';
import { errorMessage, toastError } from '../ui/errors';
import { fmtDateTime, fmtSize, isDir, sortEntries } from '../ui/format';
import { Prompts } from '../ui/prompts';
import { FilePreview, type PreviewTarget } from './file-preview';
import { RemoteDialog, trustRemoteKey } from './remote-dialog';
import {
  crumbsFor,
  downloadUrlOn,
  isActive,
  joinFile,
  listOn,
  mkdirOn,
  removeOn,
  renameOn,
  streamUrlOn,
  transferLabel,
  uploadOn,
  type FileSystemRef,
} from './systems';
import { acceptFiles, hasFiles, topNames, treeFromDrop, treeFromFiles, type UploadTree } from './upload';

const DRAG_TYPE = 'application/x-vantage-files';
type SortKey = 'name' | 'size' | 'mtime';

/** Browse this node, SSH sessions and remotes, and copy between them. */
@Component({
  selector: 'app-file-manager',
  imports: [
    FilePreview,
    HlmButtonImports,
    HlmCheckboxImports,
    HlmDialogImports,
    HlmDropdownMenuImports,
    HlmNativeSelectImports,
    HlmProgressImports,
    HlmSpinnerImports,
    NgIcon,
    RemoteDialog,
  ],
  providers: [
    provideIcons({
      lucideChevronRight,
      lucideClipboardPaste,
      lucideCopy,
      lucideDownload,
      lucideFile,
      lucideFolder,
      lucideFolderPlus,
      lucideFolderUp,
      lucideHardDrive,
      lucidePencil,
      lucidePlus,
      lucideRefreshCw,
      lucideSend,
      lucideServer,
      lucideTerminal,
      lucideTrash2,
      lucideUpload,
      lucideX,
    }),
  ],
  changeDetection: ChangeDetectionStrategy.OnPush,
  host: { class: 'flex min-h-0 flex-col md:flex-row' },
  templateUrl: './file-manager.html',
})
export class FileManager {
  readonly open = input.required<boolean>();

  private readonly workspace = inject(WorkspaceStore);
  private readonly prompts = inject(Prompts);

  protected readonly isDir = isDir;
  protected readonly fmtSize = fmtSize;
  protected readonly transferLabel = transferLabel;
  protected readonly isActive = isActive;

  private readonly localSystem: FileSystemRef = {
    id: 'local',
    kind: 'local',
    connId: '',
    label: isDesktopShell() ? 'This computer' : 'Vantage server',
  };
  protected readonly remotes = signal<RemoteRow[]>([]);
  protected readonly protocols = signal<string[]>(['s3', 'sftp', 'smb', 'webdav', 'ftp', 'nfs']);
  protected readonly systems = computed<FileSystemRef[]>(() => [
    this.localSystem,
    ...this.workspace.sshSessions().map((s) => ({ id: s.tabId, kind: 'sftp' as const, connId: s.connId, label: s.label })),
    ...this.remotes().map((r) => ({ id: 'remote:' + r.id, kind: 'remote' as const, connId: r.id, label: r.label })),
  ]);

  private readonly activeId = signal('local');
  protected readonly active = computed(() => this.systems().find((s) => s.id === this.activeId()) ?? this.localSystem);
  private readonly paths = signal<Record<string, string>>({});
  protected readonly cwd = computed(() => this.paths()[this.active().id] ?? '');
  protected readonly crumbs = computed(() => crumbsFor(this.active(), this.cwd()));

  private readonly entries = signal<SftpEntry[]>([]);
  protected readonly error = signal('');
  protected readonly busy = signal(false);
  protected readonly showHidden = signal(false);
  protected readonly sortKey = signal<SortKey>('name');
  protected readonly shown = computed(() =>
    sortEntries(
      this.entries().filter((e) => this.showHidden() || !e.filename.startsWith('.')),
      this.sortKey(),
      this.sortKey() === 'name' ? 1 : -1,
    ),
  );
  protected readonly selected = signal<ReadonlySet<string>>(new Set());
  protected readonly selection = computed(() => this.shown().filter((e) => this.selected().has(e.filename)));

  protected readonly preview = signal<PreviewTarget | null>(null);
  protected readonly transfers = signal<FileTransfer[]>([]);
  protected readonly waiting = computed(() => this.transfers().find((t) => t.state === 'waiting') ?? null);
  protected readonly applyAll = signal(false);
  private readonly clipboard = signal<{ from: string; paths: string[] } | null>(null);
  protected readonly canPaste = computed(() => this.clipboard() !== null);
  protected readonly editingRemote = signal<{ remote: RemoteRow | null } | null>(null);

  protected readonly dragging = signal(false);
  protected readonly uploads = signal<{ id: number; label: string; percent: number }[]>([]);
  /** WebKitGTK's file chooser cannot pick folders, so they can only be dragged in there. */
  protected readonly canPickFolder = !(isDesktopShell() && navigator.userAgent.includes('Linux'));

  private uploadId = 0;
  private loadSeq = 0;
  private pollTimer = 0;
  private alive = true;
  private readonly finished = new Set<string>();

  constructor() {
    effect(() => {
      if (!this.open()) return;
      untracked(() => {
        void this.loadRemotes();
        void this.load();
      });
    });
    // Fall back to the local files when the SSH session being browsed closes.
    effect(() => {
      const id = this.activeId();
      if (id !== 'local' && !this.systems().some((s) => s.id === id)) untracked(() => this.openSystem('local'));
    });
    void this.poll();
    inject(DestroyRef).onDestroy(() => {
      this.alive = false;
      window.clearTimeout(this.pollTimer);
    });
  }

  private async load(): Promise<void> {
    const seq = ++this.loadSeq;
    const sys = this.active();
    const path = this.cwd();
    this.error.set('');
    this.busy.set(true);
    try {
      const listing = await listOn(sys, path);
      if (seq !== this.loadSeq) return;
      this.paths.update((p) => ({ ...p, [sys.id]: listing.path }));
      this.entries.set(listing.entries ?? []);
    } catch (e) {
      if (seq !== this.loadSeq) return;
      this.entries.set([]);
      const key = (e as { hostKey?: HostKeyChallenge }).hostKey;
      this.error.set(errorMessage(e, 'Could not list the folder'));
      if (key) void this.trust(key);
    } finally {
      if (seq === this.loadSeq) this.busy.set(false);
    }
  }

  private async trust(key: HostKeyChallenge): Promise<void> {
    try {
      if (await trustRemoteKey(this.prompts, key)) await this.load();
    } catch (e) {
      toastError(e, 'Could not store the host key');
    }
  }

  protected refresh(): void {
    void this.load();
  }

  private reset(): void {
    this.entries.set([]);
    this.selected.set(new Set());
    this.preview.set(null);
  }

  protected openSystem(id: string): void {
    this.activeId.set(id);
    this.reset();
    void this.load();
  }

  protected go(path: string): void {
    this.paths.update((p) => ({ ...p, [this.active().id]: path }));
    this.reset();
    void this.load();
  }

  private pathOf(entry: SftpEntry): string {
    return joinFile(this.active(), this.cwd(), entry.filename);
  }

  protected openEntry(entry: SftpEntry): void {
    if (isDir(entry.st_mode)) return this.go(this.pathOf(entry));
    this.preview.set({ name: entry.filename, size: entry.st_size, url: streamUrlOn(this.active(), this.pathOf(entry)) });
  }

  protected fmtTime(unix: number): string {
    return unix ? fmtDateTime(new Date(unix * 1000).toISOString()) : '';
  }

  protected select(name: string, on: boolean): void {
    this.selected.update((current) => {
      const next = new Set(current);
      if (on) next.add(name);
      else next.delete(name);
      return next;
    });
  }

  protected selectAll(on: boolean): void {
    this.selected.set(new Set(on ? this.shown().map((e) => e.filename) : []));
  }

  protected async mkdir(): Promise<void> {
    const sys = this.active();
    const folder = this.cwd();
    const name = await this.prompts.text({ title: 'New folder', label: 'Folder name', action: 'Create' });
    if (name) await this.run(() => mkdirOn(sys, joinFile(sys, folder, name)), 'Could not create the folder');
  }

  protected async rename(entry: SftpEntry): Promise<void> {
    const sys = this.active();
    const folder = this.cwd();
    const name = await this.prompts.text({ title: `Rename ${entry.filename}`, label: 'New name', value: entry.filename });
    if (!name || name === entry.filename) return;
    await this.run(
      () => renameOn(sys, joinFile(sys, folder, entry.filename), joinFile(sys, folder, name)),
      'Could not rename',
    );
  }

  protected async remove(entries: SftpEntry[]): Promise<void> {
    const sys = this.active();
    const folder = this.cwd();
    const one = entries.length === 1 ? entries[0] : null;
    const ok = await this.prompts.confirm({
      title: one ? `Delete ${one.filename}?` : `Delete ${entries.length} items?`,
      description: entries.some((e) => isDir(e.st_mode))
        ? 'Folders are deleted with everything inside them.'
        : 'This cannot be undone.',
      action: 'Delete',
      destructive: true,
    });
    if (!ok) return;
    this.preview.set(null);
    await this.run(async () => {
      for (const entry of entries) await removeOn(sys, joinFile(sys, folder, entry.filename));
    }, 'Could not delete');
  }

  private async run(action: () => Promise<unknown>, failure: string): Promise<void> {
    try {
      await action();
    } catch (e) {
      toastError(e, failure);
    }
    this.selected.set(new Set());
    await this.load();
  }

  protected async download(entry: SftpEntry): Promise<void> {
    try {
      await saveRemoteFile(downloadUrlOn(this.active(), this.pathOf(entry)), entry.filename);
    } catch (e) {
      toastError(e, 'Download failed');
    }
  }

  private async transfer(from: FileSystemRef, filePaths: string[], to: FileSystemRef): Promise<void> {
    if (!filePaths.length) return;
    try {
      await api.createTransfer(
        filePaths.map((path) => ({ system: from.kind, conn_id: from.connId, path })),
        { system: to.kind, conn_id: to.connId, path: this.paths()[to.id] ?? '' },
      );
      toast.success(`Copying to ${to.label}`);
      this.selected.set(new Set());
      await this.poll();
    } catch (e) {
      toastError(e, 'Transfer failed');
    }
  }

  protected sendTo(entries: SftpEntry[], to: FileSystemRef): void {
    void this.transfer(this.active(), entries.map((e) => this.pathOf(e)), to);
  }

  protected copy(entries: SftpEntry[]): void {
    this.clipboard.set({ from: this.active().id, paths: entries.map((e) => this.pathOf(e)) });
    toast.info(`Copied ${entries.length === 1 ? entries[0].filename : entries.length + ' items'}. Open a folder and paste.`);
  }

  protected paste(): void {
    const clip = this.clipboard();
    if (!clip) return;
    const from = this.systems().find((s) => s.id === clip.from);
    if (!from) {
      toast.error('The session those files were copied from is closed');
      return;
    }
    void this.transfer(from, clip.paths, this.active());
  }

  protected dragStart(event: DragEvent, entry: SftpEntry): void {
    const chosen = this.selected().has(entry.filename) ? this.selection() : [entry];
    event.dataTransfer?.setData(DRAG_TYPE, JSON.stringify({ from: this.active().id, paths: chosen.map((e) => this.pathOf(e)) }));
    if (event.dataTransfer) event.dataTransfer.effectAllowed = 'copy';
  }

  protected allowDrop(event: DragEvent): void {
    if (event.dataTransfer?.types.includes(DRAG_TYPE)) event.preventDefault();
  }

  protected dropOnSystem(event: DragEvent, to: FileSystemRef): void {
    const raw = event.dataTransfer?.getData(DRAG_TYPE);
    if (!raw) return;
    event.preventDefault();
    const data = JSON.parse(raw) as { from: string; paths: string[] };
    const from = this.systems().find((s) => s.id === data.from);
    if (from && from.id !== to.id) void this.transfer(from, data.paths, to);
  }

  /** Files and folders dragged in from the computer are uploaded to the open folder. */
  protected dragFiles(event: DragEvent): void {
    if (!hasFiles(event)) return;
    acceptFiles(event);
    this.dragging.set(true);
  }

  protected dragLeave(event: DragEvent): void {
    const to = event.relatedTarget as Node | null;
    if (!to || !(event.currentTarget as HTMLElement).contains(to)) this.dragging.set(false);
  }

  protected dropFiles(event: DragEvent): void {
    if (!event.dataTransfer || !hasFiles(event)) return;
    acceptFiles(event);
    this.dragging.set(false);
    const sys = this.active();
    const folder = this.cwd();
    treeFromDrop(event.dataTransfer).then(
      (tree) => this.upload(sys, folder, tree),
      (e) => toastError(e, 'Could not read the dropped files'),
    );
  }

  protected pickFiles(event: Event): void {
    const input = event.target as HTMLInputElement;
    const files = Array.from(input.files ?? []);
    input.value = '';
    void this.upload(this.active(), this.cwd(), treeFromFiles(files));
  }

  private async upload(sys: FileSystemRef, folder: string, tree: UploadTree): Promise<void> {
    const names = topNames(tree);
    if (!names.length) return;
    if (!folder) {
      toast.error('Wait for the folder to open, then upload again');
      return;
    }
    const existing = new Set(this.entries().map((e) => e.filename));
    const clashes = names.filter((n) => existing.has(n));
    if (clashes.length) {
      const ok = await this.prompts.confirm({
        title: clashes.length === 1 ? `Replace ${clashes[0]}?` : `Replace ${clashes.length} items?`,
        description: 'Folders are merged. Files with the same name are overwritten.',
        action: 'Upload',
        destructive: true,
      });
      if (!ok) return;
    }

    const id = ++this.uploadId;
    const what = names.length === 1 ? names[0] : `${names.length} items`;
    this.uploads.update((all) => [...all, { id, label: `Uploading ${what}`, percent: 0 }]);
    const total = tree.files.reduce((sum, f) => sum + f.file.size, 0);
    const under = (relative: string) => relative.split('/').filter(Boolean).reduce((dir, part) => joinFile(sys, dir, part), folder);
    let done = 0;
    let failed = 0;
    let failure = '';

    for (const path of tree.folders) {
      try {
        await mkdirOn(sys, under(path));
      } catch (e) {
        // Usually it is there already. If not, the files inside it report why, but an empty folder cannot.
        if (!tree.files.some((f) => f.folder === path || f.folder.startsWith(path + '/'))) {
          failure ||= `${path}: ${errorMessage(e, 'could not create the folder')}`;
        }
      }
    }
    for (const [index, { folder: relative, file }] of tree.files.entries()) {
      const label = tree.files.length === 1 ? `Uploading ${file.name}` : `Uploading ${index + 1} of ${tree.files.length}: ${file.name}`;
      const progress = (loaded: number) => {
        const percent = total ? Math.min(100, Math.round(((done + loaded) / total) * 100)) : 0;
        this.uploads.update((all) => all.map((u) => (u.id === id ? { id, label, percent } : u)));
      };
      progress(0);
      try {
        await uploadOn(sys, under(relative), file, progress);
      } catch (e) {
        failed++;
        failure ||= `${file.name}: ${errorMessage(e, 'upload failed')}`;
      }
      done += file.size;
    }

    this.uploads.update((all) => all.filter((u) => u.id !== id));
    if (failed > 1) toast.error(`${failed} files failed to upload. First: ${failure}`);
    else if (failure) toast.error(failure);
    else toast.success(`Uploaded ${what} to ${sys.label}`);
    if (this.active().id === sys.id && this.cwd() === folder) await this.load();
  }

  protected remoteFor(sys: FileSystemRef): RemoteRow | null {
    return this.remotes().find((r) => r.id === sys.connId) ?? null;
  }

  protected async loadRemotes(): Promise<void> {
    try {
      this.remotes.set((await api.listRemotes()) ?? []);
      this.protocols.set(await api.remoteProtocols());
    } catch (e) {
      toastError(e, 'Could not load remotes');
    }
  }

  protected async removeRemote(sys: FileSystemRef): Promise<void> {
    const ok = await this.prompts.confirm({
      title: `Delete remote “${sys.label}”?`,
      description: 'The files on it are not touched.',
      action: 'Delete remote',
      destructive: true,
    });
    if (!ok) return;
    try {
      await api.deleteRemote(sys.connId);
    } catch (e) {
      toastError(e, 'Could not delete the remote');
    }
    await this.loadRemotes();
  }

  /** Polls quickly while something is moving and slowly otherwise. */
  private async poll(): Promise<void> {
    window.clearTimeout(this.pollTimer);
    try {
      if (document.visibilityState === 'visible') {
        const next = (await api.listTransfers()) ?? [];
        this.transfers.set(next);
        this.reloadFinished(next);
      }
    } catch {
      /* the next tick tries again */
    }
    if (!this.alive) return;
    const busy = this.transfers().some(isActive);
    window.clearTimeout(this.pollTimer);
    this.pollTimer = window.setTimeout(() => void this.poll(), busy ? 500 : 3000);
  }

  private reloadFinished(transfers: FileTransfer[]): void {
    const sys = this.active();
    const trim = (p: string) => p.replace(/[/\\]+$/, '');
    let reload = false;
    for (const t of transfers) {
      if (isActive(t) || this.finished.has(t.id)) continue;
      this.finished.add(t.id);
      const dest = t.dest;
      if (
        dest?.system === sys.kind &&
        (sys.kind === 'local' || dest.conn_id === sys.connId) &&
        trim(dest.path) === trim(this.cwd())
      ) {
        reload = true;
      }
    }
    if (reload) void this.load();
  }

  protected async cancel(id: string): Promise<void> {
    try {
      await api.cancelTransfer(id);
      await this.poll();
    } catch (e) {
      toastError(e, 'Could not cancel');
    }
  }

  protected async resolve(action: 'overwrite' | 'skip' | 'rename'): Promise<void> {
    const job = this.waiting();
    if (!job) return;
    try {
      await api.resolveTransfer(job.id, action, this.applyAll());
      this.applyAll.set(false);
      await this.poll();
    } catch (e) {
      toastError(e, 'Could not answer the transfer');
    }
  }

  protected percent(t: FileTransfer): number {
    return t.total ? Math.min(100, Math.round((t.bytes / t.total) * 100)) : 0;
  }
}

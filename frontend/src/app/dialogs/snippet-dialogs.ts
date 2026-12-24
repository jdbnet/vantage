import { ChangeDetectionStrategy, Component, OnInit, inject, input, output, signal } from '@angular/core';
import { form, FormField, required } from '@angular/forms/signals';
import { NgIcon, provideIcons } from '@ng-icons/core';
import { lucidePencil, lucidePlus, lucideTrash2 } from '@ng-icons/lucide';
import { HlmButtonImports } from '@spartan-ng/helm/button';
import { HlmDialogImports } from '@spartan-ng/helm/dialog';
import { HlmFieldImports } from '@spartan-ng/helm/field';
import { HlmInputImports } from '@spartan-ng/helm/input';
import { HlmTextareaImports } from '@spartan-ng/helm/textarea';
import { api, type SnippetRow } from '../core/api';
import { InventoryStore } from '../state/inventory.store';
import { WorkspaceStore } from '../state/workspace.store';
import { errorMessage, toastError } from '../ui/errors';
import { Prompts } from '../ui/prompts';

@Component({
  selector: 'app-snippets-dialog',
  imports: [HlmButtonImports, HlmDialogImports, NgIcon],
  providers: [provideIcons({ lucidePencil, lucidePlus, lucideTrash2 })],
  changeDetection: ChangeDetectionStrategy.OnPush,
  template: `
    <hlm-dialog state="open" (closed)="closed.emit()">
      <hlm-dialog-content *hlmDialogPortal="let ctx" class="max-h-[90dvh] overflow-y-auto">
        <hlm-dialog-header>
          <h2 hlmDialogTitle>Snippets</h2>
          <p hlmDialogDescription>Commands you can send to a session.</p>
        </hlm-dialog-header>
        <ul class="divide-y">
          @for (snippet of inventory.snippets(); track snippet.id) {
            <li class="flex items-center gap-2 py-2">
              <div class="min-w-0 flex-1">
                <p class="truncate text-sm font-medium">{{ snippet.label }}</p>
                <p class="text-muted-foreground truncate font-mono text-xs">{{ snippet.command }}</p>
              </div>
              <button hlmBtn size="icon-sm" variant="ghost" [attr.aria-label]="'Edit ' + snippet.label" (click)="workspace.openDialog({ type: 'snippet', snippet })">
                <ng-icon name="lucidePencil" />
              </button>
              <button hlmBtn size="icon-sm" variant="ghost" [attr.aria-label]="'Delete ' + snippet.label" (click)="remove(snippet)">
                <ng-icon name="lucideTrash2" />
              </button>
            </li>
          } @empty {
            <li class="text-muted-foreground py-2 text-sm">No snippets yet.</li>
          }
        </ul>
        <hlm-dialog-footer>
          <button hlmBtn (click)="workspace.openDialog({ type: 'snippet' })"><ng-icon name="lucidePlus" /> New snippet</button>
        </hlm-dialog-footer>
      </hlm-dialog-content>
    </hlm-dialog>
  `,
})
export class SnippetsDialog {
  readonly closed = output<void>();
  protected readonly inventory = inject(InventoryStore);
  protected readonly workspace = inject(WorkspaceStore);
  private readonly prompts = inject(Prompts);

  protected async remove(snippet: SnippetRow): Promise<void> {
    const ok = await this.prompts.confirm({
      title: `Delete snippet “${snippet.label}”?`,
      action: 'Delete',
      destructive: true,
    });
    if (!ok) return;
    try {
      await api.deleteSnippet(snippet.id);
    } catch (e) {
      toastError(e, 'Could not delete the snippet');
    }
    await this.inventory.refresh();
  }
}

@Component({
  selector: 'app-snippet-dialog',
  imports: [FormField, HlmButtonImports, HlmDialogImports, HlmFieldImports, HlmInputImports, HlmTextareaImports],
  changeDetection: ChangeDetectionStrategy.OnPush,
  template: `
    <hlm-dialog state="open" (closed)="closed.emit()">
      <hlm-dialog-content *hlmDialogPortal="let ctx">
        <hlm-dialog-header>
          <h2 hlmDialogTitle>{{ snippet() ? 'Edit snippet' : 'New snippet' }}</h2>
        </hlm-dialog-header>
        <form class="grid gap-4" (submit)="save($event)">
          <div hlmField>
            <label hlmFieldLabel for="sn-label">Name</label>
            <input hlmInput id="sn-label" autocomplete="off" autofocus [formField]="snippetForm.label" />
          </div>
          <div hlmField>
            <label hlmFieldLabel for="sn-command">Command</label>
            <textarea hlmTextarea id="sn-command" rows="4" class="font-mono text-xs" spellcheck="false" [formField]="snippetForm.command"></textarea>
          </div>
          @if (error()) {
            <p class="text-destructive text-sm" role="alert">{{ error() }}</p>
          }
          <hlm-dialog-footer>
            <button hlmBtn type="button" variant="outline" (click)="closed.emit()">Cancel</button>
            <button hlmBtn type="submit" [disabled]="busy() || snippetForm().invalid()">Save</button>
          </hlm-dialog-footer>
        </form>
      </hlm-dialog-content>
    </hlm-dialog>
  `,
})
export class SnippetDialog implements OnInit {
  readonly snippet = input<SnippetRow>();
  readonly closed = output<void>();
  private readonly inventory = inject(InventoryStore);

  private readonly model = signal({ label: '', command: '' });
  protected readonly snippetForm = form(this.model, (p) => {
    required(p.label);
    required(p.command);
  });
  protected readonly busy = signal(false);
  protected readonly error = signal('');

  ngOnInit(): void {
    const snippet = this.snippet();
    if (snippet) this.model.set({ label: snippet.label, command: snippet.command });
  }

  protected async save(event: Event): Promise<void> {
    event.preventDefault();
    if (this.busy() || this.snippetForm().invalid()) return;
    this.busy.set(true);
    this.error.set('');
    try {
      const snippet = this.snippet();
      if (snippet) await api.updateSnippet(snippet.id, this.model());
      else await api.createSnippet(this.model());
      this.closed.emit();
      await this.inventory.refresh();
    } catch (e) {
      this.error.set(errorMessage(e, 'Could not save the snippet'));
    } finally {
      this.busy.set(false);
    }
  }
}

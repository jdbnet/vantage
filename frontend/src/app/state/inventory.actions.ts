import { Injectable, inject, signal } from '@angular/core';
import { toast } from '@spartan-ng/brain/sonner';
import { api, type FolderRow, type HostRow } from '../core/api';
import { toastError } from '../ui/errors';
import { Prompts } from '../ui/prompts';
import { InventoryStore } from './inventory.store';
import { WorkspaceStore } from './workspace.store';

const DRAG_TYPE = 'application/x-vantage-host';

/** Changes to hosts and folders, shared by the sidebar and the folder page. */
@Injectable({ providedIn: 'root' })
export class InventoryActions {
  private readonly inventory = inject(InventoryStore);
  private readonly workspace = inject(WorkspaceStore);
  private readonly prompts = inject(Prompts);

  private readonly dragged = signal<string[]>([]);

  openFolder(id: string | null): void {
    this.inventory.openFolder(id);
    this.workspace.showHome();
  }

  async newFolder(parentId: string | null): Promise<void> {
    const label = await this.prompts.text({ title: 'New folder', label: 'Name', action: 'Create' });
    if (label) await this.change(() => api.createFolder({ label, parent_id: parentId }), 'Could not create the folder');
  }

  async renameFolder(folder: FolderRow): Promise<void> {
    const label = await this.prompts.text({ title: 'Rename folder', label: 'Name', value: folder.label });
    if (label) {
      await this.change(
        () => api.updateFolder(folder.id, { label, parent_id: folder.parent_id }),
        'Could not rename the folder',
      );
    }
  }

  async deleteFolder(folder: FolderRow): Promise<void> {
    const ok = await this.prompts.confirm({
      title: `Delete folder “${folder.label}”?`,
      description: 'No hosts are deleted. Its hosts and subfolders move to the top level.',
      action: 'Delete folder',
      destructive: true,
    });
    if (ok) await this.change(() => api.deleteFolder(folder.id), 'Could not delete the folder');
  }

  async deleteHosts(hosts: HostRow[]): Promise<void> {
    if (!hosts.length) return;
    const one = hosts.length === 1;
    const ok = await this.prompts.confirm({
      title: one ? `Delete “${hosts[0].label}”?` : `Delete ${hosts.length} hosts?`,
      description: `Any open sessions to ${one ? 'this host' : 'these hosts'} are closed.`,
      action: one ? 'Delete host' : 'Delete hosts',
      destructive: true,
    });
    if (!ok) return;
    let deleted = 0;
    for (const host of hosts) {
      try {
        await api.deleteHost(host.id);
        this.workspace.closeHostTabs(host.id);
        deleted++;
      } catch (e) {
        toastError(e, `Could not delete ${host.label}`);
      }
    }
    if (deleted) toast.success(one ? `Deleted ${hosts[0].label}` : `Deleted ${deleted} hosts`);
    await this.inventory.refresh();
  }

  async moveHosts(ids: string[], folderId: string | null): Promise<void> {
    const moving = this.inventory.hosts().filter((h) => ids.includes(h.id) && (h.folder_id ?? null) !== folderId);
    if (!moving.length) return;
    await this.change(async () => {
      for (const host of moving) await api.patchHost(host.id, { folder_id: folderId });
    }, 'Could not move the host');
  }

  /** Call from `dragstart`; `ids` is everything that moves together. */
  drag(event: DragEvent, ids: string[]): void {
    this.dragged.set(ids);
    event.dataTransfer?.setData(DRAG_TYPE, ids.join(','));
  }

  allowDrop(event: DragEvent): void {
    if (event.dataTransfer?.types.includes(DRAG_TYPE)) event.preventDefault();
  }

  drop(event: DragEvent, folderId: string | null): void {
    if (!event.dataTransfer?.types.includes(DRAG_TYPE)) return;
    event.preventDefault();
    const ids = this.dragged();
    this.dragged.set([]);
    void this.moveHosts(ids, folderId);
  }

  private async change(action: () => Promise<unknown>, failure: string): Promise<void> {
    try {
      await action();
    } catch (e) {
      toastError(e, failure);
    }
    await this.inventory.refresh();
  }
}

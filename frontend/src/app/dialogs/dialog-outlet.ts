import { ChangeDetectionStrategy, Component, inject } from '@angular/core';
import { WorkspaceStore } from '../state/workspace.store';
import { ApiKeysDialog } from './api-keys-dialog';
import { AuditDialog } from './audit-dialog';
import { HostDialog } from './host-dialog';
import { IdentitiesDialog, IdentityDialog } from './identity-dialogs';
import { QuickDialog } from './quick-dialog';
import { SettingsDialog } from './settings/settings-dialog';
import { SnippetDialog, SnippetsDialog } from './snippet-dialogs';
import { TunnelsDialog } from './tunnels-dialog';

@Component({
  selector: 'app-dialog-outlet',
  imports: [
    ApiKeysDialog,
    AuditDialog,
    HostDialog,
    IdentitiesDialog,
    IdentityDialog,
    QuickDialog,
    SettingsDialog,
    SnippetDialog,
    SnippetsDialog,
    TunnelsDialog,
  ],
  changeDetection: ChangeDetectionStrategy.OnPush,
  template: `
    @for (dialog of workspace.dialogs(); track dialog.key) {
      @switch (dialog.type) {
        @case ('host') {
          <app-host-dialog [host]="dialog.host" [copyOf]="dialog.copyOf" (closed)="workspace.closeDialog(dialog.key)" />
        }
        @case ('quick') {
          <app-quick-dialog (closed)="workspace.closeDialog(dialog.key)" />
        }
        @case ('identities') {
          <app-identities-dialog (closed)="workspace.closeDialog(dialog.key)" />
        }
        @case ('identity') {
          <app-identity-dialog [identity]="dialog.identity" (closed)="workspace.closeDialog(dialog.key)" />
        }
        @case ('snippets') {
          <app-snippets-dialog (closed)="workspace.closeDialog(dialog.key)" />
        }
        @case ('snippet') {
          <app-snippet-dialog [snippet]="dialog.snippet" (closed)="workspace.closeDialog(dialog.key)" />
        }
        @case ('settings') {
          <app-settings-dialog (closed)="workspace.closeDialog(dialog.key)" />
        }
        @case ('api-keys') {
          <app-api-keys-dialog (closed)="workspace.closeDialog(dialog.key)" />
        }
        @case ('tunnels') {
          <app-tunnels-dialog [tabId]="dialog.tabId" (closed)="workspace.closeDialog(dialog.key)" />
        }
        @case ('audit') {
          <app-audit-dialog (closed)="workspace.closeDialog(dialog.key)" />
        }
      }
    }
  `,
})
export class DialogOutlet {
  protected readonly workspace = inject(WorkspaceStore);
}

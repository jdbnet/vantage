import { ChangeDetectionStrategy, Component, inject } from '@angular/core';
import { HlmButtonImports } from '@spartan-ng/helm/button';
import { HlmToasterImports } from '@spartan-ng/helm/sonner';
import { HlmSpinnerImports } from '@spartan-ng/helm/spinner';
import { Theme } from './core/theme';
import { hasFiles } from './files/upload';
import { Login } from './auth/login';
import { Shell } from './shell/shell';
import { AppStore } from './state/app.store';
import { PromptsOutlet } from './ui/prompts';

@Component({
  selector: 'app-root',
  imports: [HlmButtonImports, HlmSpinnerImports, HlmToasterImports, Login, PromptsOutlet, Shell],
  changeDetection: ChangeDetectionStrategy.OnPush,
  host: { '(window:dragover)': 'refuseFiles($event)', '(window:drop)': 'refuseFiles($event)' },
  template: `
    @if (app.checking()) {
      <main class="flex h-dvh items-center justify-center"><hlm-spinner class="text-2xl" /></main>
    } @else if (app.offline()) {
      <main class="flex h-dvh flex-col items-center justify-center gap-4 p-6 text-center">
        <h1 class="text-lg font-semibold">Cannot reach Vantage</h1>
        <p class="text-muted-foreground text-sm">Check that the server is running.</p>
        <button hlmBtn (click)="app.load()">Try again</button>
      </main>
    } @else if (app.loggedIn()) {
      <app-shell />
    } @else {
      <app-login />
    }
    <app-prompts />
    <hlm-toaster [theme]="theme.dark() ? 'dark' : 'light'" position="bottom-right" [closeButton]="true" />
  `,
})
export class App {
  protected readonly app = inject(AppStore);
  protected readonly theme = inject(Theme);

  constructor() {
    void this.app.load();
  }

  /** A file dropped outside an upload area would otherwise replace the app, dropping every session. */
  protected refuseFiles(event: DragEvent): void {
    if (!hasFiles(event) || (event.target instanceof HTMLInputElement && event.target.type === 'file')) return;
    event.preventDefault();
    if (event.dataTransfer) event.dataTransfer.dropEffect = 'none';
  }
}

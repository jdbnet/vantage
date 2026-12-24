import {
  ApplicationConfig,
  provideBrowserGlobalErrorListeners,
  provideZonelessChangeDetection,
} from '@angular/core';
import { provideHlmSidebarConfig } from '@spartan-ng/helm/sidebar';

export const appConfig: ApplicationConfig = {
  providers: [
    provideBrowserGlobalErrorListeners(),
    provideZonelessChangeDetection(),
    // No Ctrl+B to toggle the sidebar: that keystroke belongs to tmux and remote desktops.
    provideHlmSidebarConfig({ sidebarKeyboardShortcut: '', sidebarWidth: '17rem' }),
  ],
};

import { bootstrapApplication } from '@angular/platform-browser';
import { appConfig } from './app/app.config';
import { App } from './app/app';
import { startDesktopRuntime } from './app/core/desktopBridge';

// Guacamole draws through ImageDecoder where it exists, which misrenders in
// WebKit; without it Guacamole falls back to the path that works.
if (/Apple/.test(navigator.vendor || '')) {
  Object.defineProperty(window, 'ImageDecoder', { value: undefined });
}

startDesktopRuntime();

bootstrapApplication(App, appConfig).catch((err) => console.error(err));

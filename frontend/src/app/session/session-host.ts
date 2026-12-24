import { signal } from '@angular/core';
import type { HostProtocol, Settings } from '../core/api';

export interface HostKeyPrompt {
  hostname: string;
  port: number;
  fingerprint: string;
  key_type: string;
  status: string;
  previous?: string;
}

/** What a session needs from the component showing it. */
export interface SessionHost {
  readonly hostId: () => string;
  readonly protocol: () => HostProtocol;
  readonly visible: () => boolean;
  readonly settings: () => Settings | null;
  /** Typed input, for broadcasting to other terminals. */
  broadcast(data: string): void;
  connIdChanged(prev: string | null, next: string | null): void;
  openSearch(): void;
}

/** State shared by terminal and display sessions, read by the template. */
export class SessionState {
  readonly status = signal('Connecting…');
  readonly connId = signal<string | null>(null);
  /** Set once the connection has ended, which offers a reconnect. */
  readonly ended = signal(false);
  readonly serverBackOnline = signal(false);
  /** Why the display needs a reconnect. It is never automatic: each RDP
   *  connection can raise a sign-in prompt, so the user has to ask for it. */
  readonly problem = signal('');
  readonly hostKey = signal<HostKeyPrompt | null>(null);
}

import { computed, signal } from '@angular/core';
import { wsURL } from '../core/api';

export type AiMode = 'ask' | 'read' | 'yolo';

export interface AiItem {
  id: string;
  kind: 'user' | 'assistant' | 'tool' | 'error';
  text?: string;
  tool?: 'run_command' | 'read_file' | 'write_file';
  command?: string;
  path?: string;
  before?: string;
  after?: string;
  why?: string;
  level?: 'read-only' | 'change' | 'dangerous';
  reasons?: string[];
  status?: 'pending' | 'running' | 'done' | 'failed' | 'rejected';
  output?: string;
  exit?: number;
  approval?: 'you' | 'auto' | 'rejected';
  explanation?: string;
  needs_sudo?: boolean;
}

interface AiEvent {
  type: 'state' | 'item' | 'delta' | 'error' | 'pong';
  items?: AiItem[];
  item?: AiItem;
  id?: string;
  text?: string;
  running: boolean;
  mode?: AiMode;
}

/** The assistant's chat about one SSH tab, over its own socket. */
export class AiSession {
  readonly items = signal<AiItem[]>([]);
  readonly running = signal(false);
  readonly mode = signal<AiMode>('ask');
  readonly connected = signal(false);
  readonly error = signal('');
  readonly waiting = computed(() => this.items().some((i) => i.status === 'pending'));
  private ws: WebSocket | null = null;
  private connId: string | null = null;
  private ping: number | null = null;

  /** Follows the tab's connection; a new one starts a new socket. */
  connect(connId: string | null): void {
    if (connId === this.connId && (this.ws || !connId)) return;
    this.close();
    this.connId = connId;
    if (!connId) return;
    this.error.set('');
    const ws = new WebSocket(wsURL('/ws/ai', { conn_id: connId }));
    this.ws = ws;
    ws.onopen = () => {
      this.connected.set(true);
      this.ping = window.setInterval(() => this.post({ type: 'ping' }), 30_000);
    };
    ws.onmessage = (ev) => this.receive(JSON.parse(String(ev.data)) as AiEvent);
    ws.onclose = () => {
      this.close();
      if (this.connId) this.error.set('Lost the connection to the assistant.');
    };
  }

  close(): void {
    if (this.ping !== null) clearInterval(this.ping);
    this.ping = null;
    const ws = this.ws;
    this.ws = null;
    if (ws) {
      ws.onopen = ws.onmessage = ws.onclose = null;
      ws.close();
    }
    this.connected.set(false);
    this.running.set(false);
    // Nothing can be approved once the socket has gone.
    this.items.update((items) =>
      items.map((i) => (i.status === 'pending' || i.status === 'running' ? { ...i, status: 'rejected' as const } : i)),
    );
  }

  retry(): void {
    const connId = this.connId;
    this.close();
    this.connId = null;
    this.connect(connId);
  }

  send(text: string): boolean {
    this.error.set('');
    return this.post({ type: 'send', text });
  }

  stop(): void {
    this.post({ type: 'stop' });
  }

  approve(id: string, command?: string, sudo?: string): void {
    this.post({ type: 'approve', id, command, sudo });
  }

  reject(id: string, text?: string): void {
    this.post({ type: 'reject', id, text });
  }

  setMode(mode: AiMode): void {
    this.post({ type: 'mode', mode });
  }

  clear(): void {
    this.post({ type: 'clear' });
  }

  explain(id: string): void {
    this.post({ type: 'explain', id });
  }

  private post(message: Record<string, unknown>): boolean {
    if (this.ws?.readyState !== WebSocket.OPEN) return false;
    this.ws.send(JSON.stringify(message));
    return true;
  }

  private receive(event: AiEvent): void {
    switch (event.type) {
      case 'state':
        this.items.set(event.items ?? []);
        if (event.mode) this.mode.set(event.mode);
        break;
      case 'item': {
        const item = event.item!;
        this.items.update((items) =>
          items.some((i) => i.id === item.id) ? items.map((i) => (i.id === item.id ? item : i)) : [...items, item],
        );
        break;
      }
      case 'delta':
        this.items.update((items) =>
          items.map((i) => (i.id === event.id ? { ...i, text: (i.text ?? '') + event.text } : i)),
        );
        break;
      case 'error':
        this.error.set(event.text ?? 'Something went wrong.');
        return;
      case 'pong':
        return;
    }
    this.running.set(event.running);
  }
}

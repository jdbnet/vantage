import type { HostProtocol } from '../core/api';

export function defaultPort(protocol: HostProtocol): number {
  return protocol === 'vnc' ? 5900 : protocol === 'rdp' ? 3389 : 22;
}

export function parseTags(raw: string): string[] {
  const tags = raw
    .split(',')
    .map((part) => part.trim().toLowerCase().replace(/\s+/g, ''))
    .filter(Boolean);
  return [...new Set(tags)].sort();
}

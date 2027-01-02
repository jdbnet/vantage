const jsonHeaders = { "Content-Type": "application/json" };
const SESSION_KEY = "vantage_session";

export function sessionToken(): string {
  try {
    return localStorage.getItem(SESSION_KEY) || "";
  } catch {
    return "";
  }
}

export function setSessionToken(token: string | null): void {
  try {
    if (token) localStorage.setItem(SESSION_KEY, token);
    else localStorage.removeItem(SESSION_KEY);
  } catch {
    /* ignore */
  }
}

let wsListen = "";

function isWailsOrigin(): boolean {
  const protocol = location.protocol;
  const host = location.hostname || location.host;
  return (
    protocol.startsWith("wails") ||
    host === "wails" ||
    host === "wails.localhost" ||
    host.endsWith(".wails.localhost")
  );
}

export function isDesktopShell(): boolean {
  return isWailsOrigin();
}

function normalizeListen(addr: string): string {
  let a = addr.trim();
  a = a.replace(/^https?:\/\//, "");
  if (a.startsWith(":")) {
    a = "127.0.0.1" + a;
  }
  return a;
}

export function setWsListen(addr: string, mode?: string): void {
  if ((mode === "desktop" || isWailsOrigin()) && addr) {
    wsListen = normalizeListen(addr);
    return;
  }
  if (isWailsOrigin()) {
    wsListen = "127.0.0.1:7688";
    return;
  }
  wsListen = "";
}

export function wsOrigin(): string {
  if (wsListen) {
    return "ws://" + wsListen;
  }
  if (isWailsOrigin()) {
    return "ws://127.0.0.1:7688";
  }
  const proto = location.protocol === "https:" ? "wss:" : "ws:";
  return `${proto}//${location.host}`;
}

export function wsURL(path: string, params: Record<string, string> = {}): string {
  const q = new URLSearchParams(params);
  const tok = sessionToken();
  if (tok) q.set("token", tok);
  const qs = q.toString();
  return `${wsOrigin()}${path}${qs ? `?${qs}` : ""}`;
}

export function authQuery(): string {
  const t = sessionToken();
  return t ? `token=${encodeURIComponent(t)}` : "";
}

export function withAuthQuery(url: string): string {
  const q = authQuery();
  if (!q) return url;
  return url + (url.includes("?") ? "&" : "?") + q;
}

export type HostKeyChallenge = {
  hostname: string;
  port: number;
  key_type: string;
  fingerprint: string;
  public_key: string;
  status: string;
};

export type AiSettings = {
  provider: string;
  models: Record<string, string>;
  efforts: Record<string, string>;
  options: Record<string, Record<string, string> | null>;
  base_url: string;
  has_key: boolean;
  providers: { id: string; name: string; available: boolean }[];
};

export type AiSettingsInput = {
  provider: string;
  model: string;
  effort: string;
  options: Record<string, string>;
  base_url: string;
  api_key?: string;
};

type AiChoice = { id: string; name: string };

/** What an assistant says it can run. An empty id leaves the choice to it. */
export type AiModel = {
  id: string;
  name: string;
  description?: string;
  older?: boolean;
  efforts: AiChoice[];
  default_effort?: string;
  options: { id: string; name: string; values: AiChoice[]; default: string }[];
};

export type AiRecord = {
  time: string;
  host: string;
  provider: string;
  detail: string;
  approval: "you" | "auto" | "rejected";
  exit?: number;
};

export type Tunnel = {
  id: string;
  host: string;
  remote_port: number;
  local_port: number;
};

export type RemoteRow = {
  id: string;
  label: string;
  protocol: string;
  host?: string;
  port?: number;
  bucket?: string;
  region?: string;
  path_style?: boolean;
  secure?: boolean;
  username?: string;
  sftp_key_auth?: boolean;
  has_secret?: boolean;
};

export type RemoteInput = {
  id?: string;
  label: string;
  protocol: string;
  host?: string;
  port?: number;
  bucket?: string;
  region?: string;
  path_style?: boolean;
  secure?: boolean;
  username?: string;
  sftp_key_auth?: boolean;
  secret?: string;
  passphrase?: string;
};

let onSignedOut: (() => void) | null = null;

/** Called when the server stops accepting the session, so the UI can show sign-in. */
export function setSignedOutHandler(handler: () => void): void {
  onSignedOut = handler;
}

/** Endpoints where a 401 means wrong credentials, not an expired session. */
const CREDENTIAL_PATHS = ["/api/login", "/api/setup", "/api/password", "/api/me"];

function postSettingsTest(kind: "guacd" | "shared", draft: SettingsDraft): Promise<Response> {
  return apiFetch(`/api/settings/test-${kind}`, {
    method: "POST",
    credentials: "include",
    headers: jsonHeaders,
    body: JSON.stringify(draft),
  });
}

export async function apiFetch(input: string, init: RequestInit = {}): Promise<Response> {
  const headers = new Headers(init.headers);
  const t = sessionToken();
  if (t && !headers.has("Authorization")) {
    headers.set("Authorization", "Bearer " + t);
    headers.set("X-Vantage-Session", t);
  }
  const res = await fetch(input, { ...init, credentials: "include", headers });
  if (res.status === 401 && !CREDENTIAL_PATHS.some((p) => input.startsWith(p))) {
    onSignedOut?.();
  }
  return res;
}

function authXhr(xhr: XMLHttpRequest): void {
  const t = sessionToken();
  if (t) {
    xhr.setRequestHeader("Authorization", "Bearer " + t);
    xhr.setRequestHeader("X-Vantage-Session", t);
  }
}

type UploadProgress = (loaded: number, total: number) => void;

class UploadUnreachable extends Error {}

function postFile(url: string, path: string, file: File, onProgress?: UploadProgress): Promise<void> {
  const fd = new FormData();
  // path goes first so the server can stream the file as it arrives.
  fd.set("path", path);
  fd.set("file", file);
  return new Promise((resolve, reject) => {
    const xhr = new XMLHttpRequest();
    let sent = 0;
    xhr.open("POST", url);
    xhr.withCredentials = url.startsWith("/");
    authXhr(xhr);
    xhr.upload.onprogress = (e) => {
      sent = e.loaded;
      if (e.lengthComputable) onProgress?.(e.loaded, e.total);
    };
    xhr.onload = () => {
      let data: { error?: string } = {};
      try {
        data = JSON.parse(xhr.responseText);
      } catch {
        /* ignore */
      }
      if (xhr.status >= 200 && xhr.status < 300) {
        resolve();
      } else {
        reject(new Error(data.error || xhr.statusText));
      }
    };
    xhr.onerror = () => reject(sent ? new Error("Network Error") : new UploadUnreachable("Network Error"));
    xhr.send(fd);
  });
}

// In the desktop app, file bodies go straight to the local API: the web view's
// own scheme drops or re-encodes them and reports no real progress.
async function uploadFile(apiPath: string, path: string, file: File, onProgress?: UploadProgress): Promise<void> {
  if (isDesktopShell() && sessionToken()) {
    try {
      await postFile(wsOrigin().replace(/^ws/, "http") + apiPath, path, file, onProgress);
      return;
    } catch (e) {
      if (!(e instanceof UploadUnreachable)) throw e;
    }
  }
  await postFile(apiPath, path, file, onProgress);
}

async function handle<T>(res: Response): Promise<T> {
  const data = (await res.json().catch(() => ({}))) as {
    error?: string;
    session?: string;
    host_key?: HostKeyChallenge;
  };
  if (typeof data.session === "string" && data.session) {
    setSessionToken(data.session);
  }
  if (!res.ok) {
    const err = new Error(data.error || res.statusText || "request failed") as Error & {
      hostKey?: HostKeyChallenge;
    };
    if (data.host_key) err.hostKey = data.host_key;
    throw err;
  }
  return data as T;
}

export interface VaultInfo {
  id: string;
  name: string;
  active: boolean;
}

export interface VaultState {
  ok: boolean;
  vault: VaultInfo;
  vaults: VaultInfo[];
  needs_setup: boolean;
  accent_color: string;
  switched: boolean;
}

// The server answers errors as {"error": "..."}.
async function errorText(res: Response): Promise<string> {
  const text = await res.text();
  try {
    return (JSON.parse(text) as { error?: string }).error || res.statusText;
  } catch {
    return text || res.statusText;
  }
}

export const api = {
  async me(): Promise<{
    logged_in: boolean;
    needs_setup?: boolean;
    app_version?: string;
    audit_log_enabled?: boolean;
    mode?: string;
    listen?: string;
    accent_color?: string;
  }> {
    const res = await apiFetch("/api/me", { credentials: "include" });
    const data = await handle<{
      logged_in: boolean;
      needs_setup?: boolean;
      app_version?: string;
      audit_log_enabled?: boolean;
      mode?: string;
      listen?: string;
      accent_color?: string;
    }>(res);
    setWsListen(data.listen || "", data.mode);
    return data;
  },

  async listVaults(): Promise<VaultInfo[]> {
    const res = await apiFetch("/api/vaults", { credentials: "include" });
    const data = await handle<{ vaults: VaultInfo[] }>(res);
    return data.vaults ?? [];
  },

  async createVault(name: string): Promise<VaultState> {
    const res = await apiFetch("/api/vaults", {
      method: "POST",
      credentials: "include",
      headers: jsonHeaders,
      body: JSON.stringify({ name }),
    });
    return handle<VaultState>(res);
  },

  async switchVault(id: string): Promise<VaultState> {
    const res = await apiFetch("/api/vaults/switch", {
      method: "POST",
      credentials: "include",
      headers: jsonHeaders,
      body: JSON.stringify({ id }),
    });
    return handle<VaultState>(res);
  },

  async renameVault(id: string, name: string): Promise<VaultState> {
    const res = await apiFetch(`/api/vaults/${encodeURIComponent(id)}`, {
      method: "PATCH",
      credentials: "include",
      headers: jsonHeaders,
      body: JSON.stringify({ name }),
    });
    return handle<VaultState>(res);
  },

  async removeVault(id: string, deleteFiles: boolean): Promise<VaultState> {
    const res = await apiFetch(`/api/vaults/${encodeURIComponent(id)}`, {
      method: "DELETE",
      credentials: "include",
      headers: jsonHeaders,
      body: JSON.stringify({ delete_files: deleteFiles }),
    });
    return handle<VaultState>(res);
  },

  async setup(username: string, password: string): Promise<void> {
    const res = await apiFetch("/api/setup", {
      method: "POST",
      credentials: "include",
      headers: jsonHeaders,
      body: JSON.stringify({ username, password }),
    });
    await handle(res);
  },

  async login(username: string, password: string): Promise<void> {
    const res = await apiFetch("/api/login", {
      method: "POST",
      credentials: "include",
      headers: jsonHeaders,
      body: JSON.stringify({ username, password }),
    });
    await handle(res);
  },

  async logout(): Promise<void> {
    try {
      const res = await apiFetch("/api/logout", {
        method: "POST",
        credentials: "include",
      });
      await handle(res);
    } finally {
      setSessionToken(null);
    }
  },

  async listHosts(): Promise<HostRow[]> {
    const res = await apiFetch("/api/hosts", { credentials: "include" });
    const d = await handle<{ items: HostRow[] }>(res);
    return d.items;
  },

  async pingHost(id: string): Promise<{ up: boolean; via_jump?: boolean }> {
    const res = await apiFetch(`/api/hosts/${id}/ping`, { credentials: "include" });
    return handle<{ up: boolean; via_jump?: boolean }>(res);
  },

  async pingHosts(ids: string[], signal?: AbortSignal): Promise<{
    up: Record<string, boolean>;
    via_jump?: Record<string, boolean>;
    latency_ms?: Record<string, number>;
  }> {
    const res = await apiFetch("/api/hosts/ping", {
      method: "POST",
      credentials: "include",
      headers: jsonHeaders,
      body: JSON.stringify({ ids }),
      signal,
    });
    return handle<{ up: Record<string, boolean>; via_jump?: Record<string, boolean>; latency_ms?: Record<string, number> }>(res);
  },

  async listTags(): Promise<string[]> {
    const res = await apiFetch("/api/tags", { credentials: "include" });
    const d = await handle<{ items: string[] }>(res);
    return d.items;
  },

  async listFoldersFlat(): Promise<FolderRow[]> {
    const res = await apiFetch("/api/folders", { credentials: "include" });
    const d = await handle<{ items: FolderRow[] }>(res);
    return d.items;
  },

  async createFolder(body: {
    label: string;
    parent_id?: string | null;
  }): Promise<{ id: string }> {
    const res = await apiFetch("/api/folders", {
      method: "POST",
      credentials: "include",
      headers: jsonHeaders,
      body: JSON.stringify(body),
    });
    return handle(res);
  },

  async deleteFolder(id: string): Promise<void> {
    const res = await apiFetch(`/api/folders/${id}`, {
      method: "DELETE",
      credentials: "include",
    });
    await handle(res);
  },

  async updateFolder(
    id: string,
    body: {
      label?: string;
      parent_id?: string | null;
    },
  ): Promise<void> {
    const res = await apiFetch(`/api/folders/${id}`, {
      method: "PATCH",
      credentials: "include",
      headers: jsonHeaders,
      body: JSON.stringify(body),
    });
    await handle(res);
  },

  async listIdentities(): Promise<IdentityRow[]> {
    const res = await apiFetch("/api/identities", { credentials: "include" });
    const d = await handle<{ items: IdentityRow[] }>(res);
    return d.items;
  },

  async quickConnect(body: Record<string, unknown>): Promise<{ id: string; protocol: HostProtocol; label: string }> {
    const res = await apiFetch("/api/quick-connect", {
      method: "POST",
      credentials: "include",
      headers: jsonHeaders,
      body: JSON.stringify(body),
    });
    return handle(res);
  },

  async forgetQuick(id: string): Promise<void> {
    const res = await apiFetch(`/api/quick-connect/${id}`, {
      method: "DELETE",
      credentials: "include",
    });
    if (!res.ok && res.status !== 204) {
      throw new Error(await errorText(res));
    }
  },

  async createHost(body: Record<string, unknown>): Promise<{ id: string }> {
    const res = await apiFetch("/api/hosts", {
      method: "POST",
      credentials: "include",
      headers: jsonHeaders,
      body: JSON.stringify(body),
    });
    return handle(res);
  },

  async patchHost(id: string, body: Record<string, unknown>): Promise<void> {
    const res = await apiFetch(`/api/hosts/${id}`, {
      method: "PATCH",
      credentials: "include",
      headers: jsonHeaders,
      body: JSON.stringify(body),
    });
    await handle(res);
  },

  async deleteHost(id: string): Promise<void> {
    const res = await apiFetch(`/api/hosts/${id}`, {
      method: "DELETE",
      credentials: "include",
    });
    await handle(res);
  },

  async createIdentity(body: Record<string, unknown>): Promise<{ id: string }> {
    const res = await apiFetch("/api/identities", {
      method: "POST",
      credentials: "include",
      headers: jsonHeaders,
      body: JSON.stringify(body),
    });
    return handle(res);
  },

  async updateIdentity(
    id: string,
    body: Partial<{
      label: string;
      ssh_username: string;
      password: string;
      private_key: string;
      key_passphrase: string;
      domain: string;
    }>,
  ): Promise<void> {
    const res = await apiFetch(`/api/identities/${id}`, {
      method: "PATCH",
      credentials: "include",
      headers: jsonHeaders,
      body: JSON.stringify(body),
    });
    await handle(res);
  },

  async deleteIdentity(id: string): Promise<void> {
    const res = await apiFetch(`/api/identities/${id}`, {
      method: "DELETE",
      credentials: "include",
    });
    await handle(res);
  },

  async listSnippets(): Promise<SnippetRow[]> {
    const res = await apiFetch("/api/snippets", { credentials: "include" });
    const d = await handle<{ items: SnippetRow[] }>(res);
    return d.items;
  },

  async createSnippet(body: Record<string, unknown>): Promise<{ id: string }> {
    const res = await apiFetch("/api/snippets", {
      method: "POST",
      credentials: "include",
      headers: jsonHeaders,
      body: JSON.stringify(body),
    });
    return handle(res);
  },

  async updateSnippet(
    id: string,
    body: Partial<{ label: string; command: string }>,
  ): Promise<void> {
    const res = await apiFetch(`/api/snippets/${id}`, {
      method: "PATCH",
      credentials: "include",
      headers: jsonHeaders,
      body: JSON.stringify(body),
    });
    await handle(res);
  },

  async deleteSnippet(id: string): Promise<void> {
    const res = await apiFetch(`/api/snippets/${id}`, {
      method: "DELETE",
      credentials: "include",
    });
    await handle(res);
  },

  async listConnectionAudit(limit = 200, daysBack?: number): Promise<ConnectionAuditRow[]> {
    const q = new URLSearchParams({ limit: String(limit) });
    if (daysBack !== undefined) {
      q.set("days_back", String(daysBack));
    }
    const res = await apiFetch(`/api/audit/connections?${q.toString()}`, {
      credentials: "include",
    });
    const d = await handle<{ items: ConnectionAuditRow[] }>(res);
    return d.items;
  },

  async listApiKeyScopes(): Promise<ApiKeyScopeDef[]> {
    const res = await apiFetch("/api/api-keys/scopes", { credentials: "include" });
    const d = await handle<{ items: ApiKeyScopeDef[] }>(res);
    return d.items;
  },

  async listApiKeys(): Promise<ApiKeyRow[]> {
    const res = await apiFetch("/api/api-keys", { credentials: "include" });
    const d = await handle<{ items: ApiKeyRow[] }>(res);
    return d.items;
  },

  async createApiKey(body: {
    label: string;
    scopes: string[];
    expires_at?: string | null;
  }): Promise<CreateApiKeyResponse> {
    const res = await apiFetch("/api/api-keys", {
      method: "POST",
      credentials: "include",
      headers: jsonHeaders,
      body: JSON.stringify(body),
    });
    return handle(res);
  },

  async deleteApiKey(id: string): Promise<void> {
    const res = await apiFetch(`/api/api-keys/${id}`, {
      method: "DELETE",
      credentials: "include",
    });
    await handle(res);
  },

  async getSettings(): Promise<Settings> {
    const res = await apiFetch("/api/settings", { credentials: "include" });
    return handle(res);
  },

  async patchSettings(body: Record<string, unknown>): Promise<Settings> {
    const res = await apiFetch("/api/settings", {
      method: "PATCH",
      credentials: "include",
      headers: jsonHeaders,
      body: JSON.stringify(body),
    });
    return handle(res);
  },

  /** Tries the guacd address in the form, saved or not. */
  async testGuacd(draft: SettingsDraft): Promise<CheckReport> {
    return handle(await postSettingsTest("guacd", draft));
  },

  /** Checks that Vantage and guacd can both use the RDP drive folder. */
  async testShared(draft: SettingsDraft): Promise<CheckReport> {
    return handle(await postSettingsTest("shared", draft));
  },

  async syncStatus(): Promise<SyncStatus> {
    const res = await apiFetch("/api/sync/status", { credentials: "include" });
    return handle(res);
  },

  async syncResync(): Promise<void> {
    const res = await apiFetch("/api/sync/resync", {
      method: "POST",
      credentials: "include",
    });
    await handle(res);
  },

  async inventoryHead(): Promise<{ head: number; activity: string }> {
    const res = await apiFetch("/api/inventory/head", { credentials: "include" });
    return handle(res);
  },

  async changePassword(current: string, next: string): Promise<void> {
    const res = await apiFetch("/api/password", {
      method: "POST",
      credentials: "include",
      headers: jsonHeaders,
      body: JSON.stringify({ current, new: next }),
    });
    await handle(res);
  },

  async exportInventory(): Promise<Blob> {
    const res = await apiFetch("/api/export", { credentials: "include" });
    if (!res.ok) {
      const data = (await res.json().catch(() => ({}))) as { error?: string };
      throw new Error(data.error || res.statusText);
    }
    return res.blob();
  },

  async importInventory(body: unknown): Promise<void> {
    const res = await apiFetch("/api/import", {
      method: "POST",
      credentials: "include",
      headers: jsonHeaders,
      body: JSON.stringify(body),
    });
    await handle(res);
  },

  async aiSettings(): Promise<AiSettings> {
    const res = await apiFetch("/api/ai/settings", { credentials: "include" });
    return handle<AiSettings>(res);
  },

  async saveAiSettings(body: AiSettingsInput): Promise<AiSettings> {
    const res = await apiFetch("/api/ai/settings", {
      method: "PUT",
      credentials: "include",
      headers: jsonHeaders,
      body: JSON.stringify(body),
    });
    return handle<AiSettings>(res);
  },

  async aiModels(body: AiSettingsInput): Promise<AiModel[]> {
    const res = await apiFetch("/api/ai/models", {
      method: "POST",
      credentials: "include",
      headers: jsonHeaders,
      body: JSON.stringify(body),
    });
    return (await handle<{ models: AiModel[] }>(res)).models;
  },

  async testAi(body: AiSettingsInput): Promise<void> {
    const res = await apiFetch("/api/ai/test", {
      method: "POST",
      credentials: "include",
      headers: jsonHeaders,
      body: JSON.stringify(body),
    });
    await handle<{ ok: boolean }>(res);
  },

  async aiActivity(): Promise<AiRecord[]> {
    const res = await apiFetch("/api/ai/activity", { credentials: "include" });
    const data = await handle<{ items: AiRecord[] }>(res);
    return data.items ?? [];
  },

  async listTunnels(connId: string): Promise<Tunnel[]> {
    const res = await apiFetch(`/api/tunnels/${connId}`, { credentials: "include" });
    const data = await handle<{ items: Tunnel[] }>(res);
    return data.items ?? [];
  },

  async openTunnel(connId: string, host: string, port: number): Promise<{ tunnel: Tunnel; listening: boolean }> {
    const res = await apiFetch(`/api/tunnels/${connId}`, {
      method: "POST",
      credentials: "include",
      headers: jsonHeaders,
      body: JSON.stringify({ host, port }),
    });
    return handle<{ tunnel: Tunnel; listening: boolean }>(res);
  },

  async closeTunnel(connId: string, id: string): Promise<void> {
    const res = await apiFetch(`/api/tunnels/${connId}/${id}`, {
      method: "DELETE",
      credentials: "include",
    });
    if (!res.ok) {
      throw new Error(await errorText(res));
    }
  },

  async sftpList(connId: string, path: string): Promise<{ path: string; entries: SftpEntry[] }> {
    const res = await apiFetch(`/api/sftp/${connId}/list`, {
      method: "POST",
      credentials: "include",
      headers: jsonHeaders,
      body: JSON.stringify({ path }),
    });
    return handle(res);
  },

  async sftpMkdir(connId: string, path: string): Promise<void> {
    const res = await apiFetch(`/api/sftp/${connId}/mkdir`, {
      method: "POST",
      credentials: "include",
      headers: jsonHeaders,
      body: JSON.stringify({ path }),
    });
    await handle(res);
  },

  async sftpRemove(connId: string, path: string, recursive = false): Promise<void> {
    const res = await apiFetch(`/api/sftp/${connId}/remove`, {
      method: "POST",
      credentials: "include",
      headers: jsonHeaders,
      body: JSON.stringify({ path, recursive }),
    });
    await handle(res);
  },

  async sftpRename(connId: string, oldPath: string, newPath: string): Promise<void> {
    const res = await apiFetch(`/api/sftp/${connId}/rename`, {
      method: "POST",
      credentials: "include",
      headers: jsonHeaders,
      body: JSON.stringify({ old_path: oldPath, new_path: newPath }),
    });
    await handle(res);
  },

  sftpUpload(
    connId: string,
    path: string,
    file: File,
    onProgress?: UploadProgress,
  ): Promise<void> {
    return uploadFile(`/api/sftp/${connId}/upload`, path, file, onProgress);
  },

  sftpDownloadUrl(connId: string, path: string): string {
    const q = new URLSearchParams({ path });
    return withAuthQuery(`/api/sftp/${connId}/download?${q}`);
  },

  async sharedList(hostId: string, path: string): Promise<{ path: string; entries: SftpEntry[] }> {
    const res = await apiFetch(`/api/shared/${hostId}/list`, {
      method: "POST",
      credentials: "include",
      headers: jsonHeaders,
      body: JSON.stringify({ path }),
    });
    return handle(res);
  },

  async sharedMkdir(hostId: string, path: string): Promise<void> {
    const res = await apiFetch(`/api/shared/${hostId}/mkdir`, {
      method: "POST",
      credentials: "include",
      headers: jsonHeaders,
      body: JSON.stringify({ path }),
    });
    await handle(res);
  },

  async sharedRemove(hostId: string, path: string, recursive = false): Promise<void> {
    const res = await apiFetch(`/api/shared/${hostId}/remove`, {
      method: "POST",
      credentials: "include",
      headers: jsonHeaders,
      body: JSON.stringify({ path, recursive }),
    });
    await handle(res);
  },

  async sharedRename(hostId: string, oldPath: string, newPath: string): Promise<void> {
    const res = await apiFetch(`/api/shared/${hostId}/rename`, {
      method: "POST",
      credentials: "include",
      headers: jsonHeaders,
      body: JSON.stringify({ old_path: oldPath, new_path: newPath }),
    });
    await handle(res);
  },

  sharedUpload(
    hostId: string,
    path: string,
    file: File,
    onProgress?: UploadProgress,
  ): Promise<void> {
    return uploadFile(`/api/shared/${hostId}/upload`, path, file, onProgress);
  },

  sharedDownloadUrl(hostId: string, path: string): string {
    const q = new URLSearchParams({ path });
    return withAuthQuery(`/api/shared/${hostId}/download?${q}`);
  },

  async localList(path: string): Promise<{ path: string; entries: SftpEntry[] }> {
    const res = await apiFetch("/api/local/list", {
      method: "POST",
      credentials: "include",
      headers: jsonHeaders,
      body: JSON.stringify({ path }),
    });
    return handle(res);
  },

  localUpload(path: string, file: File, onProgress?: UploadProgress): Promise<void> {
    return uploadFile("/api/local/upload", path, file, onProgress);
  },

  async localMkdir(path: string): Promise<void> {
    const res = await apiFetch("/api/local/mkdir", {
      method: "POST",
      credentials: "include",
      headers: jsonHeaders,
      body: JSON.stringify({ path }),
    });
    await handle(res);
  },

  async localRename(oldPath: string, newPath: string): Promise<void> {
    const res = await apiFetch("/api/local/rename", {
      method: "POST",
      credentials: "include",
      headers: jsonHeaders,
      body: JSON.stringify({ old_path: oldPath, new_path: newPath }),
    });
    await handle(res);
  },

  async localRemove(path: string): Promise<void> {
    const res = await apiFetch("/api/local/remove", {
      method: "POST",
      credentials: "include",
      headers: jsonHeaders,
      body: JSON.stringify({ path }),
    });
    await handle(res);
  },

  localDownloadUrl(path: string): string {
    const q = new URLSearchParams({ path });
    return withAuthQuery(`/api/local/download?${q}`);
  },

  localStreamUrl(path: string): string {
    const q = new URLSearchParams({ path });
    return withAuthQuery(`/api/local/stream?${q}`);
  },

  sftpStreamUrl(connId: string, path: string): string {
    const q = new URLSearchParams({ path });
    return withAuthQuery(`/api/sftp/${connId}/stream?${q}`);
  },

  async listRemotes(): Promise<RemoteRow[]> {
    const res = await apiFetch("/api/remotes", { credentials: "include" });
    const data = await handle<{ items: RemoteRow[] }>(res);
    return data.items || [];
  },

  async remoteProtocols(): Promise<string[]> {
    const res = await apiFetch("/api/remotes/protocols", { credentials: "include" });
    const data = await handle<{ protocols: string[] }>(res);
    return data.protocols || [];
  },

  async createRemote(body: RemoteInput): Promise<string> {
    const res = await apiFetch("/api/remotes", {
      method: "POST",
      credentials: "include",
      headers: jsonHeaders,
      body: JSON.stringify(body),
    });
    const data = await handle<{ id: string }>(res);
    return data.id;
  },

  async updateRemote(id: string, body: RemoteInput): Promise<void> {
    const res = await apiFetch(`/api/remotes/${id}`, {
      method: "PUT",
      credentials: "include",
      headers: jsonHeaders,
      body: JSON.stringify(body),
    });
    await handle(res);
  },

  async deleteRemote(id: string): Promise<void> {
    const res = await apiFetch(`/api/remotes/${id}`, { method: "DELETE", credentials: "include" });
    await handle(res);
  },

  async testRemote(body: RemoteInput): Promise<void> {
    const res = await apiFetch("/api/remotes/test", {
      method: "POST",
      credentials: "include",
      headers: jsonHeaders,
      body: JSON.stringify(body),
    });
    await handle(res);
  },

  async trustHostKey(body: HostKeyChallenge): Promise<void> {
    const res = await apiFetch("/api/remotes/host-key", {
      method: "POST",
      credentials: "include",
      headers: jsonHeaders,
      body: JSON.stringify(body),
    });
    await handle(res);
  },

  async remoteList(id: string, path: string): Promise<{ path: string; entries: SftpEntry[] }> {
    const res = await apiFetch(`/api/remotes/${id}/list`, {
      method: "POST",
      credentials: "include",
      headers: jsonHeaders,
      body: JSON.stringify({ path }),
    });
    return handle(res);
  },

  remoteUpload(id: string, path: string, file: File, onProgress?: UploadProgress): Promise<void> {
    return uploadFile(`/api/remotes/${id}/upload`, path, file, onProgress);
  },

  async remoteMkdir(id: string, path: string): Promise<void> {
    const res = await apiFetch(`/api/remotes/${id}/mkdir`, {
      method: "POST",
      credentials: "include",
      headers: jsonHeaders,
      body: JSON.stringify({ path }),
    });
    await handle(res);
  },

  async remoteRename(id: string, from: string, to: string): Promise<void> {
    const res = await apiFetch(`/api/remotes/${id}/rename`, {
      method: "POST",
      credentials: "include",
      headers: jsonHeaders,
      body: JSON.stringify({ from, to }),
    });
    await handle(res);
  },

  async remoteRemove(id: string, path: string): Promise<void> {
    const res = await apiFetch(`/api/remotes/${id}/remove`, {
      method: "POST",
      credentials: "include",
      headers: jsonHeaders,
      body: JSON.stringify({ path }),
    });
    await handle(res);
  },

  remoteStreamUrl(id: string, path: string): string {
    const q = new URLSearchParams({ path });
    return withAuthQuery(`/api/remotes/${id}/stream?${q}`);
  },

  async createTransfer(
    sources: { system: string; conn_id: string; path: string }[],
    dest: { system: string; conn_id: string; path: string },
  ): Promise<string> {
    const res = await apiFetch("/api/files/transfers", {
      method: "POST",
      credentials: "include",
      headers: jsonHeaders,
      body: JSON.stringify({ sources, dest }),
    });
    const data = await handle<{ id: string }>(res);
    return data.id;
  },

  async listTransfers(): Promise<FileTransfer[]> {
    const res = await apiFetch("/api/files/transfers", { credentials: "include" });
    const data = await handle<{ transfers: FileTransfer[] }>(res);
    return data.transfers || [];
  },

  async cancelTransfer(id: string): Promise<void> {
    const res = await apiFetch(`/api/files/transfers/${id}/cancel`, {
      method: "POST",
      credentials: "include",
    });
    await handle(res);
  },

  async resolveTransfer(id: string, action: string, applyAll: boolean): Promise<void> {
    const res = await apiFetch(`/api/files/transfers/${id}/resolve`, {
      method: "POST",
      credentials: "include",
      headers: jsonHeaders,
      body: JSON.stringify({ action, apply_all: applyAll }),
    });
    await handle(res);
  },

  async cancelSessionTransfers(connId: string): Promise<void> {
    const res = await apiFetch(`/api/files/sessions/${connId}/cancel`, {
      method: "POST",
      credentials: "include",
    });
    await handle(res);
  },
};

export interface FolderRow {
  id: string;
  label: string;
  parent_id: string | null;
}

export type HostProtocol = "ssh" | "vnc" | "rdp";

export interface HostRow {
  id: string;
  folder_id: string | null;
  label: string;
  hostname: string;
  port: number;
  protocol: HostProtocol;
  identity_id: string | null;
  jump_host_id: string | null;
  jump_host_label?: string | null;
  identity_label: string;
  identity_auth_type: string;
  ssh_username?: string;
  folder_label?: string | null;
  last_connected_at?: string | null;
  tags?: string[];
}

export interface IdentityRow {
  id: string;
  label: string;
  auth_type: string;
  ssh_username?: string;
}

export interface SnippetRow {
  id: string;
  label: string;
  command: string;
}

export interface SftpEntry {
  filename: string;
  st_mode: number;
  st_size: number;
  st_mtime: number;
}

export interface FileTransfer {
  id: string;
  state: string;
  bytes: number;
  total: number;
  started?: string;
  error?: string;
  conflict?: string;
  sources?: { system: string; conn_id: string; path: string }[];
  dest?: { system: string; conn_id: string; path: string };
}

export interface ConnectionAuditRow {
  id: number;
  host_id: string | null;
  host_label: string;
  hostname: string;
  port: number;
  jump_host_id: string | null;
  started_at: string;
  ended_at: string | null;
  duration_seconds: number | null;
}

export interface ApiKeyScopeDef {
  id: string;
  label: string;
  description: string;
}

export interface ApiKeyRow {
  id: string;
  label: string;
  key_prefix: string;
  scopes: string[];
  expires_at: string | null;
  last_used_at: string | null;
  revoked_at: string | null;
  created_at: string;
  expired: boolean;
  active: boolean;
}

export interface CreateApiKeyResponse {
  id: string;
  label: string;
  key_prefix: string;
  scopes: string[];
  expires_at: string | null;
  key: string;
}

export interface SyncStatus {
  enabled: boolean;
  configured: boolean;
  vault_locked: boolean;
  connected: boolean;
  last_success_at: string | null;
  last_error: string;
  last_error_at: string | null;
}

export type CheckStatus = "pass" | "warn" | "fail";

export interface SettingsCheck {
  id: string;
  label: string;
  status: CheckStatus;
  detail: string;
}

export interface CheckReport {
  ok: boolean;
  checks: SettingsCheck[];
}

export interface SettingsDraft {
  guacd_addr?: string;
  shared_files_dir?: string;
  guacd_drive_path?: string;
}

export interface Settings {
  /** uid:gid the server runs as; empty where that does not apply. */
  run_as?: string;
  listen_addr: string;
  guacd_addr: string;
  terminal_theme: string;
  terminal_font_family: string;
  terminal_font_size: number;
  display_color_depth: number;
  display_width: number;
  display_height: number;
  accent_color: string;
  shared_files_dir: string;
  guacd_drive_path: string;
  sync_url: string;
  sync_api_key_set: boolean;
  audit_log_enabled: boolean;
  replica_id: string;
  mode: string;
}

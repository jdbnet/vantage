<script setup lang="ts">
import { onMounted, onUnmounted, ref, watch, nextTick, computed } from "vue";
import { Folder, FolderPlus, KeyRound, Pencil, Plug, Plus, Trash2, Radio, ChevronDown, Settings, SquareArrowOutUpRight, Maximize2, Files } from "@lucide/vue";
import {
  api,
  type HostRow,
  type IdentityRow,
  type FolderRow,
  type ConnectionAuditRow,
  type ApiKeyRow,
  type ApiKeyScopeDef,
  type SnippetRow,
  type HostProtocol,
  type Settings as AppSettings,
  type SyncStatus,
  type VaultState,
  withAuthQuery,
} from "@/api";
import LoginForm from "@/components/LoginForm.vue";
import VaultSwitcher from "@/components/VaultSwitcher.vue";
import TabContent from "@/components/TabContent.vue";
import FileManager from "@/components/FileManager.vue";
import TagInput from "@/components/TagInput.vue";
import SnippetForm from "@/components/SnippetForm.vue";
import { applyAccent, DEFAULT_ACCENT, normalizeAccent } from "@/theme";
import { openPopout, type PopoutHandle } from "@/popout";
import { saveRemoteFile } from "@/download";
import { desktopPopoutSupported } from "@/desktopBridge";

interface TabItem {
  id: string;
  hostId: string;
  protocol: HostProtocol;
  label: string;
  ephemeral?: boolean;
}

const loggedIn = ref(false);
const checking = ref(true);
const appVersion = ref("unknown");
const auditLogEnabled = ref(false);
const identities = ref<IdentityRow[]>([]);
const allHosts = ref<HostRow[]>([]);
const allFolders = ref<FolderRow[]>([]);
const allTags = ref<string[]>([]);
const browseFolders = ref<FolderRow[]>([]);
const browseHosts = ref<HostRow[]>([]);
const breadcrumb = ref<{ id: string; label: string }[]>([]);
const searchActive = ref(false);
const currentFolderId = ref<string | null>(null);
const searchQuery = ref("");
const searchInput = ref<HTMLInputElement | null>(null);
const tabs = ref<TabItem[]>([]);
const activePanes = ref<string[]>([]);
const draggedTabId = ref<string | null>(null);
const popouts = ref<Record<string, PopoutHandle>>({});
const tabMenu = ref<{ id: string; x: number; y: number } | null>(null);
const popoutErr = ref("");
const popoutSupported = ref(false);
const tabFullscreen = ref<Record<string, boolean>>({});

const sessionFullscreen = computed(() =>
  activePanes.value.some((id) => !popouts.value[id] && tabFullscreen.value[id]),
);

function primaryTabId(): string | null {
  return activePanes.value.find((id) => !popouts.value[id]) ?? null;
}

function primaryTabRef() {
  const id = primaryTabId();
  return id ? tabRefs.value[id] : null;
}

async function toggleSessionFullscreen() {
  const tab = primaryTabRef();
  if (tab?.toggleFullscreen) await tab.toggleFullscreen();
}

function onTabFullscreenChange(tabId: string, on: boolean) {
  tabFullscreen.value = { ...tabFullscreen.value, [tabId]: on };
  if (!on) {
    void nextTick(() => {
      tabRefs.value[tabId]?.relayout?.();
    });
  }
}

const broadcastMode = ref(false);
const tabRefs = ref<Record<string, any>>({});
function setTabRef(el: any, id: string) {
  if (el) tabRefs.value[id] = el;
  else delete tabRefs.value[id];
}

function handleBroadcast(data: string, sourceId: string) {
  if (!broadcastMode.value) return;
  for (const paneId of activePanes.value) {
    if (paneId !== sourceId && tabRefs.value[paneId]) {
      tabRefs.value[paneId].sendData(data);
    }
  }
}

const snippets = ref<SnippetRow[]>([]);
const showSnippetsMenu = ref(false);
const showSnippetForm = ref(false);
const editingSnippet = ref<SnippetRow | null>(null);
const snippetsButtonRef = ref<HTMLElement | null>(null);
const snippetsMenuRef = ref<HTMLElement | null>(null);

function closeSnippetsMenu(e: MouseEvent) {
  if (
    showSnippetsMenu.value &&
    !snippetsButtonRef.value?.contains(e.target as Node) &&
    !snippetsMenuRef.value?.contains(e.target as Node)
  ) {
    showSnippetsMenu.value = false;
  }
}

onMounted(() => {
  document.addEventListener("click", closeSnippetsMenu);
  document.addEventListener("keydown", onAppKeydown);
  document.addEventListener("click", closeTabMenu);
  void desktopPopoutSupported().then((ok) => {
    popoutSupported.value = ok;
  });
});

onUnmounted(() => {
  document.removeEventListener("click", closeSnippetsMenu);
  document.removeEventListener("keydown", onAppKeydown);
  document.removeEventListener("click", closeTabMenu);
  stopHostPingLoop();
  stopSyncStatusLoop();
  closeAllPopouts();
});

async function loadSnippets() {
  try {
    snippets.value = await api.listSnippets();
  } catch (err: any) {
    loadErr.value = err.message;
  }
}

function runSnippet(command: string) {
  showSnippetsMenu.value = false;
  const targetPanes = broadcastMode.value ? activePanes.value : [activePanes.value[0]];
  for (const paneId of targetPanes) {
    if (paneId && tabRefs.value[paneId]) {
      tabRefs.value[paneId].sendData(command + "\r");
    }
  }
}

async function saveSnippet(data: { label: string; command: string }) {
  try {
    if (editingSnippet.value) {
      await api.updateSnippet(editingSnippet.value.id, data);
    } else {
      await api.createSnippet(data);
    }
    showSnippetForm.value = false;
    await loadSnippets();
  } catch (err: any) {
    alert(err.message);
  }
}

async function deleteSnippet(id: string) {
  if (!confirm("Are you sure you want to delete this snippet?")) return;
  try {
    await api.deleteSnippet(id);
    await loadSnippets();
  } catch (err: any) {
    alert(err.message);
  }
}

function openEditSnippet(s?: SnippetRow) {
  showSnippetsMenu.value = false;
  editingSnippet.value = s || null;
  showSnippetForm.value = true;
}

function onTabDragStart(id: string) {
  draggedTabId.value = id;
}

function onTabDrop(targetId: string) {
  if (!draggedTabId.value || draggedTabId.value === targetId) return;
  const from = tabs.value.findIndex((t) => t.id === draggedTabId.value);
  const to = tabs.value.findIndex((t) => t.id === targetId);
  if (from === -1 || to === -1) return;
  const [t] = tabs.value.splice(from, 1);
  tabs.value.splice(to, 0, t);
  draggedTabId.value = null;
}

function onTabDragEnd() {
  draggedTabId.value = null;
}

function onSplitDrop() {
  if (!draggedTabId.value || activePanes.value.includes(draggedTabId.value) || popouts.value[draggedTabId.value]) {
    draggedTabId.value = null;
    return;
  }
  if (activePanes.value.length >= 2) {
    activePanes.value = [activePanes.value[0], draggedTabId.value];
  } else if (activePanes.value.length === 1) {
    activePanes.value.push(draggedTabId.value);
  } else {
    activePanes.value = [draggedTabId.value];
  }
  draggedTabId.value = null;
}

function isDesktop() {
  return appMode.value === "desktop" || appSettings.value?.mode === "desktop";
}

function popoutTarget(id: string): HTMLElement | undefined {
  return popouts.value[id]?.mount;
}

let tabMenuIgnoreClick = false;

function closeTabMenu() {
  if (tabMenuIgnoreClick) {
    tabMenuIgnoreClick = false;
    return;
  }
  tabMenu.value = null;
}

function onTabContext(e: MouseEvent, id: string) {
  if (!isDesktop() || !popoutSupported.value) return;
  e.preventDefault();
  tabMenuIgnoreClick = true;
  tabMenu.value = { id, x: e.clientX, y: e.clientY };
}

function closePopoutWindow(id: string) {
  const h = popouts.value[id];
  if (!h) return;
  const next = { ...popouts.value };
  delete next[id];
  popouts.value = next;
  try {
    h.close();
  } catch {
    /* ignore */
  }
}

function closeAllPopouts() {
  for (const id of Object.keys(popouts.value)) {
    closePopoutWindow(id);
  }
}

function dockTab(id: string, closeWindow = true) {
  closeTabMenu();
  if (!popouts.value[id]) return;
  if (closeWindow) {
    closePopoutWindow(id);
  } else {
    const next = { ...popouts.value };
    delete next[id];
    popouts.value = next;
  }
  activePanes.value = [id];
  void nextTick(() => {
    tabRefs.value[id]?.relayout?.();
  });
}

function popOutTab(id: string) {
  closeTabMenu();
  popoutErr.value = "";
  if (!isDesktop() || !popoutSupported.value || popouts.value[id]) return;
  const tab = tabs.value.find((t) => t.id === id);
  if (!tab) return;
  const handle = openPopout({
    name: "vantage-popout-" + id,
    title: "Vantage - " + tab.label,
    onClose: () => dockTab(id, false),
  });
  if (!handle) {
    popoutErr.value = "Could not open a pop-out window. Pop-ups may be blocked.";
    return;
  }
  popouts.value = { ...popouts.value, [id]: handle };
  activePanes.value = activePanes.value.filter((p) => p !== id);
  if (activePanes.value.length === 0) {
    const other = tabs.value.find((t) => t.id !== id && !popouts.value[t.id]);
    if (other) activePanes.value = [other.id];
  }
  void nextTick(() => {
    tabRefs.value[id]?.relayout?.();
  });
}

function onTabClick(id: string) {
  if (popouts.value[id]) {
    dockTab(id);
    return;
  }
  activePanes.value = [id];
}

const loadErr = ref("");
const HOST_SORT_KEY = "vantage_host_sort";

function loadHostSort(): "name" | "last_connected" {
  try {
    const v = localStorage.getItem(HOST_SORT_KEY);
    if (v === "last_connected" || v === "name") return v;
  } catch {
    /* ignore */
  }
  return "name";
}

const hostSortOrder = ref<"name" | "last_connected">(loadHostSort());
watch(hostSortOrder, (v) => {
  try {
    localStorage.setItem(HOST_SORT_KEY, v);
  } catch {
    /* ignore */
  }
});
/** Narrow viewports: slide-over hosts panel; md+ sidebar stays visible */
const sidebarOpen = ref(true);
const hostUp = ref<Record<string, boolean | undefined>>({});
const hostViaJump = ref<Record<string, boolean>>({});
let hostPingTimer = 0;
let hostPingGen = 0;
let hostPingAbort: AbortController | null = null;
const HOST_PING_CHUNK = 8;
let inventoryHeadTimer = 0;
const lastInventoryHead = ref(-1);
let syncStatusTimer = 0;
const syncStatus = ref<SyncStatus | null>(null);
const syncResyncBusy = ref(false);

let searchDebounceTimer = 0;

const showIdentityForm = ref(false);
const showIdentities = ref(false);
const showEditIdentity = ref(false);
const showHostForm = ref(false);
const showQuick = ref(false);
const quickErr = ref("");
const quickBusy = ref(false);
const quickForm = ref({
  protocol: "ssh" as HostProtocol,
  auth_type: "password" as "password" | "publickey" | "identity",
  identity_id: "",
  jump_host_id: "" as string,
  hostname: "",
  port: 22,
  ssh_username: "",
  password: "",
  private_key: "",
  key_passphrase: "",
});
const showFolderForm = ref(false);
const showEditHost = ref(false);
const showAuditLog = ref(false);
const showApiKeys = ref(false);
const showSftpPanel = ref(false);
const showFileManager = ref(false);
const sshSessions = ref<{ tabId: string; connId: string; label: string }[]>([]);
const showSettings = ref(false);
const appMode = ref("");
const appSettings = ref<AppSettings | null>(null);
const settingsBusy = ref(false);
const settingsErr = ref("");
const settingsForm = ref({
  listen_addr: "",
  guacd_addr: "",
  shared_files_dir: "",
  guacd_drive_path: "",
  terminal_theme: "default",
  terminal_font_family: "DM Mono, ui-monospace, monospace",
  terminal_font_size: 14,
  accent_color: DEFAULT_ACCENT,
  sync_url: "",
  sync_api_key: "",
  audit_log_enabled: false,
});

watch(
  () =>
    showSettings.value
      ? settingsForm.value.accent_color
      : appSettings.value?.accent_color,
  (hex) => applyAccent(hex),
);

function onAccentPicker(ev: Event) {
  const el = ev.target;
  if (el instanceof HTMLInputElement) {
    settingsForm.value.accent_color = el.value;
  }
}

const passwordForm = ref({
  current: "",
  next: "",
  confirm: "",
});
const passwordBusy = ref(false);
const passwordErr = ref("");
const backupErr = ref("");
const importFile = ref<HTMLInputElement | null>(null);
function toggleSftp() {
  showSftpPanel.value = !showSftpPanel.value;
}

function onSessionReady(tabId: string, connId: string) {
  const label = tabs.value.find((t) => t.id === tabId)?.label || "SSH";
  sshSessions.value = [
    ...sshSessions.value.filter((s) => s.tabId !== tabId),
    { tabId, connId, label },
  ];
}

function onSessionEnded(tabId: string, connId: string) {
  sshSessions.value = sshSessions.value.filter((s) => s.tabId !== tabId);
  void api.cancelSessionTransfers(connId);
}

function filesPanelLabel(): string | null {
  const t = tabs.value.find((tab) => activePanes.value.includes(tab.id));
  if (!t) return null;
  if (t.protocol === "ssh") return "SFTP";
  if (t.ephemeral) return null;
  if (t.protocol === "rdp") return "Shared files";
  return null;
}
const auditLoading = ref(false);
const auditErr = ref("");
const auditRows = ref<ConnectionAuditRow[]>([]);
const auditShowAll = ref(false);
const apiKeysLoading = ref(false);
const apiKeysErr = ref("");
const apiKeyRows = ref<ApiKeyRow[]>([]);
const apiKeyScopes = ref<ApiKeyScopeDef[]>([]);
const apiKeyForm = ref({
  label: "",
  scopes: [] as string[],
  expires_at: "",
});
const apiKeyCreating = ref(false);
const apiKeyCreateErr = ref("");
const createdApiKey = ref("");
const deleteIdentityErr = ref("");
const deleteIdentityErrId = ref<string | null>(null);
const newFolderLabel = ref("");
const showEditFolder = ref(false);
const editFolderForm = ref({
  id: "",
  label: "",
  parent_id: null as string | null,
});
const identityForm = ref({
  label: "",
  auth_type: "password" as "password" | "publickey",
  ssh_username: "",
  password: "",
  private_key: "",
  key_passphrase: "",
});
const editIdentityForm = ref({
  id: "",
  label: "",
  auth_type: "password" as "password" | "publickey",
  ssh_username: "",
  password: "",
  private_key: "",
  key_passphrase: "",
});
const hostForm = ref({
  label: "",
  hostname: "",
  port: 22,
  protocol: "ssh" as HostProtocol,
  tags: "",
  use_inline_identity: false,
  identity_id: "" as string,
  auth_type: "password" as "password" | "publickey",
  ssh_username: "",
  password: "",
  private_key: "",
  key_passphrase: "",
  jump_host_id: null as string | null,
});
const editHostForm = ref({
  id: "",
  label: "",
  hostname: "",
  port: 22,
  protocol: "ssh" as HostProtocol,
  tags: "",
  use_inline_identity: false,
  identity_id: "",
  auth_type: "password" as "password" | "publickey",
  ssh_username: "",
  password: "",
  private_key: "",
  key_passphrase: "",
  folder_id: null as string | null,
  jump_host_id: null as string | null,
});

function folderOptionLabel(id: string | null): string {
  if (id == null) return "(root)";
  const byId = new Map<string, { id: string; label: string; parent_id: string | null }>();
  for (const f of allFolders.value) byId.set(f.id, f);
  for (const f of browseFolders.value) byId.set(f.id, f);
  for (const b of breadcrumb.value) {
    if (!byId.has(b.id)) {
      byId.set(b.id, { id: b.id, label: b.label, parent_id: null });
    }
  }
  const parts: string[] = [];
  let cur: string | null | undefined = id;
  const guard = new Set<string>();
  while (cur != null && !guard.has(cur)) {
    guard.add(cur);
    const f = byId.get(cur);
    if (!f) break;
    parts.unshift(f.label);
    cur = f.parent_id;
  }
  return parts.join(" / ") || `#${id}`;
}

function parseTagsInput(raw: string): string[] {
  const seen = new Set<string>();
  const tags: string[] = [];
  for (const part of raw.split(",")) {
    const name = part.trim().toLowerCase().replace(/\s+/g, "");
    if (!name || seen.has(name)) continue;
    seen.add(name);
    tags.push(name);
  }
  return tags.sort();
}

function getSortedBrowseHosts(): HostRow[] {
  const hosts = [...browseHosts.value];
  if (hostSortOrder.value === "last_connected") {
    // Sort by last_connected_at descending (most recent first), with never-connected at end
    return hosts.sort((a, b) => {
      const aTime = a.last_connected_at ? new Date(a.last_connected_at).getTime() : 0;
      const bTime = b.last_connected_at ? new Date(b.last_connected_at).getTime() : 0;
      return bTime - aTime;
    });
  }
  // Sort alphabetically by label
  return hosts.sort((a, b) => a.label.localeCompare(b.label));
}

let browseSeq = 0;

async function refreshBrowse() {
  const seq = ++browseSeq;
  try {
    const d = await api.browse(currentFolderId.value, searchQuery.value);
    // A later search or folder change has taken over.
    if (seq !== browseSeq) return;
    browseFolders.value = d.folders;
    browseHosts.value = d.hosts;
    breadcrumb.value = d.breadcrumb;
    searchActive.value = d.search_active;
    void scanSidebarHosts();
    await noteInventoryHead();
  } catch (e) {
    loadErr.value = e instanceof Error ? e.message : "Browse failed";
  }
}

async function scanSidebarHosts() {
  if (!loggedIn.value) return;
  const ids = browseHosts.value.map((h) => h.id);
  if (!ids.length) return;
  const gen = ++hostPingGen;
  hostPingAbort?.abort();
  const ac = new AbortController();
  hostPingAbort = ac;
  try {
    for (let i = 0; i < ids.length; i += HOST_PING_CHUNK) {
      if (gen !== hostPingGen) return;
      const chunk = ids.slice(i, i + HOST_PING_CHUNK);
      const { up, via_jump } = await api.pingHosts(chunk, ac.signal);
      if (gen !== hostPingGen) return;
      const next: Record<string, boolean | undefined> = { ...hostUp.value };
      const nextVia: Record<string, boolean> = { ...hostViaJump.value };
      for (const id of chunk) {
        next[id] = up[id] === true;
        nextVia[id] = via_jump?.[id] === true;
      }
      hostUp.value = next;
      hostViaJump.value = nextVia;
      await new Promise<void>((resolve) => setTimeout(resolve, 0));
    }
  } catch {
    /* ignore aborted and failed scans */
  }
}

function startHostPingLoop() {
  stopHostPingLoop();
  hostPingTimer = window.setInterval(() => {
    void scanSidebarHosts();
  }, 30000);
  startInventoryHeadLoop();
}

function stopHostPingLoop() {
  if (hostPingTimer) {
    window.clearInterval(hostPingTimer);
    hostPingTimer = 0;
  }
  hostPingGen++;
  hostPingAbort?.abort();
  hostPingAbort = null;
  stopInventoryHeadLoop();
}

async function noteInventoryHead() {
  try {
    const { head } = await api.inventoryHead();
    lastInventoryHead.value = head;
  } catch {
    /* ignore */
  }
}

async function pollInventoryHead() {
  if (!loggedIn.value) return;
  try {
    const { head } = await api.inventoryHead();
    if (head === lastInventoryHead.value) return;
    lastInventoryHead.value = head;
    await refreshData();
  } catch {
    /* ignore */
  }
}

function startInventoryHeadLoop() {
  stopInventoryHeadLoop();
  inventoryHeadTimer = window.setInterval(() => {
    void pollInventoryHead();
  }, 2500);
}

function stopInventoryHeadLoop() {
  if (inventoryHeadTimer) {
    window.clearInterval(inventoryHeadTimer);
    inventoryHeadTimer = 0;
  }
}

function hostUpClass(id: string): string {
  const v = hostUp.value[id];
  if (v === true) return "bg-emerald-500";
  if (v === false) return "bg-red-500";
  return "bg-slate-500";
}

function hostUpTitle(id: string): string {
  const v = hostUp.value[id];
  const via = hostViaJump.value[id] === true;
  if (v === true) return via ? "Up (via jump)" : "Up";
  if (v === false) return via ? "Jump host down" : "Down";
  return "Checking host";
}

function onSearchInput() {
  window.clearTimeout(searchDebounceTimer);
  searchDebounceTimer = window.setTimeout(() => {
    void refreshBrowse();
  }, 300);
}

function goToFolder(id: string | null) {
  currentFolderId.value = id;
  searchQuery.value = "";
  void refreshBrowse();
}

function searchByTag(tag: string) {
  searchQuery.value = `tag:${tag}`;
  void refreshBrowse();
}

async function refreshData() {
  loadErr.value = "";
  try {
    identities.value = await api.listIdentities();
    allHosts.value = await api.listHosts();
    allFolders.value = await api.listFoldersFlat();
    allTags.value = await api.listTags();
    appSettings.value = await api.getSettings();
    if (appSettings.value.mode) {
      appMode.value = appSettings.value.mode;
    }
    await loadSnippets();
    if (!hostForm.value.identity_id && identities.value.length) {
      hostForm.value.identity_id = identities.value[0].id;
    }
    await refreshBrowse();
  } catch (e) {
    loadErr.value = e instanceof Error ? e.message : "Failed to load data";
  }
}

onMounted(async () => {
  try {
    const m = await api.me();
    loggedIn.value = m.logged_in;
    applyAccent(m.accent_color);
    if (m.mode) {
      appMode.value = m.mode;
    }
    if (m.app_version) {
      appVersion.value = m.app_version;
    }
    if (m.audit_log_enabled !== undefined) {
      auditLogEnabled.value = m.audit_log_enabled;
    }
    if (loggedIn.value) {
      await refreshData();
      startHostPingLoop();
    }
  } catch {
    loggedIn.value = false;
  } finally {
    checking.value = false;
  }
});

async function onLoggedIn() {
  try {
    const m = await api.me();
    if (m.mode) appMode.value = m.mode;
    applyAccent(m.accent_color);
  } catch {
    /* still load inventory */
  }
  loggedIn.value = true;
  await refreshData();
  startHostPingLoop();
}

async function vaultHasOpenWork(): Promise<boolean> {
  if (
    tabs.value.length > 0 ||
    Object.keys(popouts.value).length > 0 ||
    showFileManager.value ||
    showSftpPanel.value
  ) {
    return true;
  }
  try {
    const transfers = await api.listTransfers();
    return transfers.some((t) => t.state === "running" || t.state === "waiting");
  } catch {
    return false;
  }
}

function releaseVaultWork() {
  closeAllPopouts();
  tabs.value = [];
  activePanes.value = [];
  sshSessions.value = [];
  showFileManager.value = false;
  showSftpPanel.value = false;
  showSettings.value = false;
}

function resetSettingsForm() {
  settingsForm.value = {
    listen_addr: "",
    guacd_addr: "",
    shared_files_dir: "",
    guacd_drive_path: "",
    terminal_theme: "default",
    terminal_font_family: "DM Mono, ui-monospace, monospace",
    terminal_font_size: 14,
    accent_color: DEFAULT_ACCENT,
    sync_url: "",
    sync_api_key: "",
    audit_log_enabled: false,
  };
}

function onVaultSwitched(state: VaultState) {
  applyAccent(state.accent_color);
  releaseVaultWork();
  showIdentityForm.value = false;
  showIdentities.value = false;
  showEditIdentity.value = false;
  showHostForm.value = false;
  showQuick.value = false;
  showFolderForm.value = false;
  showEditHost.value = false;
  showEditFolder.value = false;
  showAuditLog.value = false;
  showApiKeys.value = false;
  showSnippetsMenu.value = false;
  showSnippetForm.value = false;
  allHosts.value = [];
  allFolders.value = [];
  allTags.value = [];
  browseFolders.value = [];
  browseHosts.value = [];
  breadcrumb.value = [];
  identities.value = [];
  snippets.value = [];
  appSettings.value = null;
  hostUp.value = {};
  resetSettingsForm();
  stopHostPingLoop();
  stopSyncStatusLoop();
  loggedIn.value = false;
}

async function logout() {
  await api.logout();
  releaseVaultWork();
  allHosts.value = [];
  loggedIn.value = false;
  hostUp.value = {};
  stopHostPingLoop();
  stopSyncStatusLoop();
}

function fmtDate(ts: string | null): string {
  if (!ts) return "In progress";
  const d = new Date(ts);
  return Number.isNaN(d.getTime()) ? ts : d.toLocaleString();
}

function fmtDuration(totalSeconds: number | null): string {
  if (totalSeconds == null) return "In progress";
  const s = Math.max(0, Math.floor(totalSeconds));
  const h = Math.floor(s / 3600);
  const m = Math.floor((s % 3600) / 60);
  const sec = s % 60;
  if (h > 0) return `${h}h ${m}m ${sec}s`;
  if (m > 0) return `${m}m ${sec}s`;
  return `${sec}s`;
}

async function openAuditLog() {
  showAuditLog.value = true;
  auditShowAll.value = false;
  auditLoading.value = true;
  auditErr.value = "";
  try {
    auditRows.value = await api.listConnectionAudit(250, 7);
  } catch (e) {
    auditErr.value = e instanceof Error ? e.message : "Failed to load audit log";
  } finally {
    auditLoading.value = false;
  }
}

async function loadAllAuditLog() {
  auditShowAll.value = true;
  auditLoading.value = true;
  auditErr.value = "";
  try {
    auditRows.value = await api.listConnectionAudit(500);
  } catch (e) {
    auditErr.value = e instanceof Error ? e.message : "Failed to load audit log";
  } finally {
    auditLoading.value = false;
  }
}

function resetApiKeyForm() {
  apiKeyForm.value = {
    label: "",
    scopes: apiKeyScopes.value.some((s) => s.id === "read:hosts")
      ? ["read:hosts"]
      : [],
    expires_at: "",
  };
  apiKeyCreateErr.value = "";
  createdApiKey.value = "";
}

function toggleApiKeyScope(scopeId: string) {
  const scopes = apiKeyForm.value.scopes;
  const idx = scopes.indexOf(scopeId);
  if (idx >= 0) {
    apiKeyForm.value.scopes = scopes.filter((s) => s !== scopeId);
  } else {
    apiKeyForm.value.scopes = [...scopes, scopeId];
  }
}

async function openApiKeys() {
  showApiKeys.value = true;
  apiKeysLoading.value = true;
  apiKeysErr.value = "";
  resetApiKeyForm();
  try {
    if (!apiKeyScopes.value.length) {
      apiKeyScopes.value = await api.listApiKeyScopes();
      resetApiKeyForm();
    }
    apiKeyRows.value = await api.listApiKeys();
  } catch (e) {
    apiKeysErr.value = e instanceof Error ? e.message : "Failed to load API keys";
  } finally {
    apiKeysLoading.value = false;
  }
}

async function refreshApiKeys() {
  apiKeysLoading.value = true;
  apiKeysErr.value = "";
  try {
    apiKeyRows.value = await api.listApiKeys();
  } catch (e) {
    apiKeysErr.value = e instanceof Error ? e.message : "Failed to load API keys";
  } finally {
    apiKeysLoading.value = false;
  }
}

async function submitApiKey() {
  apiKeyCreating.value = true;
  apiKeyCreateErr.value = "";
  createdApiKey.value = "";
  try {
    const body: {
      label: string;
      scopes: string[];
      expires_at?: string | null;
    } = {
      label: apiKeyForm.value.label.trim(),
      scopes: apiKeyForm.value.scopes,
    };
    if (apiKeyForm.value.expires_at) {
      body.expires_at = new Date(apiKeyForm.value.expires_at).toISOString();
    }
    const created = await api.createApiKey(body);
    createdApiKey.value = created.key;
    apiKeyForm.value = {
      label: "",
      scopes: apiKeyScopes.value.some((s) => s.id === "read:hosts")
        ? ["read:hosts"]
        : [],
      expires_at: "",
    };
    await refreshApiKeys();
  } catch (e) {
    apiKeyCreateErr.value = e instanceof Error ? e.message : "Failed to create API key";
  } finally {
    apiKeyCreating.value = false;
  }
}

async function deleteApiKey(id: string, label: string) {
  if (!confirm(`Delete API key "${label}"? This cannot be undone.`)) return;
  apiKeysErr.value = "";
  try {
    await api.deleteApiKey(id);
    await refreshApiKeys();
  } catch (e) {
    apiKeysErr.value = e instanceof Error ? e.message : "Failed to delete API key";
  }
}

async function copyCreatedApiKey() {
  if (!createdApiKey.value) return;
  try {
    await navigator.clipboard.writeText(createdApiKey.value);
  } catch {
    /* clipboard may be unavailable */
  }
}

function apiKeyStatus(row: ApiKeyRow): string {
  if (row.revoked_at) return "Revoked";
  if (row.expired) return "Expired";
  return "Active";
}

function fmtScopes(scopes: string[]): string {
  return scopes.join(", ");
}

function defaultPort(p: HostProtocol): number {
  if (p === "vnc") return 5900;
  if (p === "rdp") return 3389;
  return 22;
}

function onProtocolChange(form: { protocol: HostProtocol; port: number; auth_type: "password" | "publickey" }) {
  form.port = defaultPort(form.protocol);
  if (form.protocol !== "ssh") {
    form.auth_type = "password";
  }
}

function credUsernameLabel(protocol: HostProtocol): string {
  if (protocol === "rdp") return "Username";
  if (protocol === "vnc") return "Username (optional)";
  return "SSH username";
}

async function openSettings() {
  showSettings.value = true;
  settingsErr.value = "";
  try {
    const st = await api.getSettings();
    appSettings.value = st;
    if (st.mode) appMode.value = st.mode;
    passwordForm.value = { current: "", next: "", confirm: "" };
    passwordErr.value = "";
    backupErr.value = "";
    settingsForm.value = {
      listen_addr: st.listen_addr,
      guacd_addr: st.guacd_addr,
      shared_files_dir: st.shared_files_dir,
      guacd_drive_path: st.guacd_drive_path,
      terminal_theme: st.terminal_theme,
      terminal_font_family: st.terminal_font_family,
      terminal_font_size: st.terminal_font_size,
      accent_color: normalizeAccent(st.accent_color),
      sync_url: st.sync_url,
      sync_api_key: "",
      audit_log_enabled: st.audit_log_enabled,
    };
  } catch (e) {
    settingsErr.value = e instanceof Error ? e.message : "Failed to load settings";
  }
}

async function submitSettings() {
  settingsBusy.value = true;
  settingsErr.value = "";
  try {
    const body: Record<string, unknown> = { ...settingsForm.value };
    body.accent_color = normalizeAccent(settingsForm.value.accent_color);
    if (!settingsForm.value.sync_api_key) delete body.sync_api_key;
    delete body.display_width;
    delete body.display_height;
    delete body.display_color_depth;
    if (appMode.value === "desktop" || appSettings.value?.mode === "desktop") {
      delete body.shared_files_dir;
      delete body.guacd_drive_path;
      delete body.listen_addr;
    }
    appSettings.value = await api.patchSettings(body);
    settingsForm.value.sync_api_key = "";
    showSettings.value = false;
    await refreshData();
  } catch (e) {
    settingsErr.value = e instanceof Error ? e.message : "Failed to save settings";
  } finally {
    settingsBusy.value = false;
  }
}

async function loadSyncStatus() {
  try {
    syncStatus.value = await api.syncStatus();
  } catch {
    /* ignore */
  }
}

function startSyncStatusLoop() {
  stopSyncStatusLoop();
  void loadSyncStatus();
  syncStatusTimer = window.setInterval(() => {
    void loadSyncStatus();
  }, 2000);
}

function stopSyncStatusLoop() {
  if (syncStatusTimer) {
    window.clearInterval(syncStatusTimer);
    syncStatusTimer = 0;
  }
}

function syncStatusLabel(s: SyncStatus | null): string {
  if (!s || !s.enabled) return "Not available";
  if (!s.configured) return "Idle (not configured)";
  if (s.vault_locked) return "Waiting for vault";
  const errNewer =
    Boolean(s.last_error) &&
    Boolean(s.last_error_at) &&
    (!s.last_success_at || s.last_error_at > s.last_success_at);
  if (errNewer) return s.last_error;
  if (s.ws_connected) return "Connected";
  if (s.last_success_at) return "Syncing";
  return "Syncing";
}

async function forceResync() {
  syncResyncBusy.value = true;
  try {
    await api.syncResync();
    await loadSyncStatus();
    await refreshData();
  } catch (e) {
    settingsErr.value = e instanceof Error ? e.message : "Resync failed";
  } finally {
    syncResyncBusy.value = false;
  }
}

watch(showSettings, (open) => {
  if (open && (appMode.value === "desktop" || appSettings.value?.mode === "desktop")) {
    startSyncStatusLoop();
  } else {
    stopSyncStatusLoop();
  }
});

async function submitPassword() {
  passwordErr.value = "";
  if (passwordForm.value.next !== passwordForm.value.confirm) {
    passwordErr.value = "New passwords do not match";
    return;
  }
  passwordBusy.value = true;
  try {
    await api.changePassword(passwordForm.value.current, passwordForm.value.next);
    passwordForm.value = { current: "", next: "", confirm: "" };
  } catch (e) {
    passwordErr.value = e instanceof Error ? e.message : "Failed to change password";
  } finally {
    passwordBusy.value = false;
  }
}

async function downloadBackup() {
  backupErr.value = "";
  if (
    !confirm(
      "The backup file includes identity secrets in plaintext. Download anyway?",
    )
  ) {
    return;
  }
  try {
    await saveRemoteFile(withAuthQuery("/api/export"), "vantage-backup.json");
  } catch (e) {
    backupErr.value = e instanceof Error ? e.message : "Export failed";
  }
}

async function onImportBackup(ev: Event) {
  backupErr.value = "";
  const input = ev.target as HTMLInputElement;
  const file = input.files?.[0];
  input.value = "";
  if (!file) return;
  if (
    !confirm(
      "Import merges by id. The file includes identity secrets. Continue?",
    )
  ) {
    return;
  }
  try {
    const text = await file.text();
    const body = JSON.parse(text) as unknown;
    await api.importInventory(body);
    await refreshData();
  } catch (e) {
    backupErr.value = e instanceof Error ? e.message : "Import failed";
  }
}

function isShortcutTypingTarget(el: EventTarget | null): boolean {
  if (!(el instanceof HTMLElement)) return false;
  const tag = el.tagName;
  if (tag === "TEXTAREA" && el.classList.contains("xterm-helper-textarea")) {
    return false;
  }
  if (tag === "INPUT" || tag === "SELECT" || tag === "TEXTAREA" || el.isContentEditable) {
    return true;
  }
  return false;
}

function onAppKeydown(e: KeyboardEvent) {
  if (!loggedIn.value) return;
  if (!e.ctrlKey || !e.shiftKey || e.altKey || e.metaKey) return;
  if (isShortcutTypingTarget(e.target)) return;
  const k = e.key.toLowerCase();
  if (k === "w") {
    e.preventDefault();
    const id = activePanes.value[0];
    if (id) closeTab(id);
  } else if (k === "k") {
    e.preventDefault();
    sidebarOpen.value = true;
    searchInput.value?.focus();
    searchInput.value?.select();
  } else if (k === "r") {
    e.preventDefault();
    const id = activePanes.value[0];
    if (id) tabRefs.value[id]?.reconnect?.();
  }
}

function openTab(h: HostRow) {
  const id = crypto.randomUUID();
  tabs.value.push({ id, hostId: h.id, protocol: h.protocol || "ssh", label: h.label });
  activePanes.value = [id];
  if (window.matchMedia("(max-width: 767px)").matches) {
    sidebarOpen.value = false;
  }
}

function openQuick() {
  quickErr.value = "";
  quickForm.value = {
    protocol: "ssh",
    auth_type: "password",
    identity_id: identities.value[0]?.id || "",
    jump_host_id: "",
    hostname: "",
    port: 22,
    ssh_username: "",
    password: "",
    private_key: "",
    key_passphrase: "",
  };
  showQuick.value = true;
}

async function submitQuick() {
  const f = quickForm.value;
  quickErr.value = "";
  quickBusy.value = true;
  try {
    const useIdentity = f.auth_type === "identity";
    const useKey = f.protocol === "ssh" && f.auth_type === "publickey";
    const res = await api.quickConnect({
      protocol: f.protocol,
      hostname: f.hostname.trim(),
      port: Number(f.port) || defaultPort(f.protocol),
      ssh_username: useIdentity ? "" : f.ssh_username.trim(),
      password: useIdentity || useKey ? "" : f.password,
      private_key: useKey ? f.private_key : "",
      key_passphrase: useKey ? f.key_passphrase : "",
      identity_id: useIdentity ? f.identity_id : "",
      jump_host_id: f.protocol === "ssh" ? f.jump_host_id : "",
    });
    const id = crypto.randomUUID();
    tabs.value.push({
      id,
      hostId: res.id,
      protocol: res.protocol,
      label: res.label,
      ephemeral: true,
    });
    activePanes.value = [id];
    showQuick.value = false;
    if (window.matchMedia("(max-width: 767px)").matches) {
      sidebarOpen.value = false;
    }
  } catch (e) {
    quickErr.value = e instanceof Error ? e.message : "Could not connect";
  } finally {
    quickBusy.value = false;
  }
}

function toggleSidebar() {
  sidebarOpen.value = !sidebarOpen.value;
}

function closeTab(id: string) {
  const tab = tabs.value.find((t) => t.id === id);
  closePopoutWindow(id);
  tabs.value = tabs.value.filter((t) => t.id !== id);
  activePanes.value = activePanes.value.filter((p) => p !== id);
  if (activePanes.value.length === 0 && tabs.value.length) {
    activePanes.value = [tabs.value[tabs.value.length - 1].id];
  }
  if (tab?.ephemeral && tab.hostId.startsWith("q-")) {
    void api.forgetQuick(tab.hostId);
  }
}

function openIdentities() {
  showIdentities.value = true;
  deleteIdentityErr.value = "";
}

function openNewIdentity() {
  identityForm.value = {
    label: "",
    auth_type: "password",
    ssh_username: "",
    password: "",
    private_key: "",
    key_passphrase: "",
  };
  showIdentityForm.value = true;
}

async function submitIdentity() {
  const f = identityForm.value;
  const body: Record<string, unknown> = {
    label: f.label.trim(),
    auth_type: f.auth_type,
    ssh_username: f.ssh_username.trim(),
  };
  if (f.auth_type === "password") body.password = f.password;
  else {
    body.private_key = f.private_key;
    if (f.key_passphrase) body.key_passphrase = f.key_passphrase;
  }
  await api.createIdentity(body);
  showIdentityForm.value = false;
  identityForm.value = {
    label: "",
    auth_type: "password",
    ssh_username: "",
    password: "",
    private_key: "",
    key_passphrase: "",
  };
  await refreshData();
}

async function openEditIdentity(i: IdentityRow) {
  editIdentityForm.value = {
    id: i.id,
    label: i.label,
    auth_type: i.auth_type,
    ssh_username: i.ssh_username || "",
    password: "",
    private_key: "",
    key_passphrase: "",
  };
  showEditIdentity.value = true;
}

async function submitEditIdentity() {
  const f = editIdentityForm.value;
  const body: Partial<{
    label: string;
    ssh_username: string;
    password: string;
    private_key: string;
    key_passphrase: string;
  }> = {
    label: f.label.trim(),
  };
  if (f.ssh_username.trim()) body.ssh_username = f.ssh_username.trim();
  if (f.auth_type === "password" && f.password) body.password = f.password;
  else if (f.auth_type === "publickey") {
    if (f.private_key) body.private_key = f.private_key;
    // A new key replaces the old passphrase. Otherwise blank means keep it.
    if (f.private_key || f.key_passphrase) body.key_passphrase = f.key_passphrase;
  }
  await api.updateIdentity(f.id, body);
  showEditIdentity.value = false;
  editIdentityForm.value = {
    id: "",
    label: "",
    auth_type: "password",
    ssh_username: "",
    password: "",
    private_key: "",
    key_passphrase: "",
  };
  await refreshData();
}

async function submitHost() {
  const f = hostForm.value;
  const body: Record<string, unknown> = {
    label: f.label.trim(),
    hostname: f.hostname.trim(),
    port: Number(f.port) || defaultPort(f.protocol),
    protocol: f.protocol || "ssh",
    folder_id: currentFolderId.value,
    jump_host_id: f.jump_host_id,
  };
  
  if (f.use_inline_identity) {
    body.use_inline_identity = true;
    body.auth_type = f.auth_type;
    body.ssh_username = f.ssh_username.trim();
    if (f.auth_type === "password") {
      body.password = f.password;
    } else {
      body.private_key = f.private_key;
      if (f.key_passphrase) {
        body.key_passphrase = f.key_passphrase;
      }
    }
  } else {
    body.identity_id = f.identity_id;
  }

  const tags = parseTagsInput(f.tags);
  if (tags.length) {
    body.tags = tags;
  }
  
  await api.createHost(body);
  showHostForm.value = false;
  hostForm.value = {
    label: "",
    hostname: "",
    port: 22,
    protocol: "ssh",
    tags: "",
    use_inline_identity: false,
    identity_id: hostForm.value.identity_id,
    auth_type: "password",
    ssh_username: "",
    password: "",
    private_key: "",
    key_passphrase: "",
    jump_host_id: null,
  };
  await refreshData();
}

async function submitFolder() {
  const l = newFolderLabel.value.trim();
  if (!l) return;
  await api.createFolder({ label: l, parent_id: currentFolderId.value });
  newFolderLabel.value = "";
  showFolderForm.value = false;
  await refreshData();
}

function openEditFolder(f: FolderRow) {
  editFolderForm.value = {
    id: f.id,
    label: f.label,
    parent_id: f.parent_id,
  };
  showEditFolder.value = true;
}

async function submitEditFolder() {
  const f = editFolderForm.value;
  await api.updateFolder(f.id, {
    label: f.label.trim(),
    parent_id: f.parent_id,
  });
  showEditFolder.value = false;
  await refreshData();
}

function openEditHost(h: HostRow) {
  const hasInlineIdentity = h.identity_id === null;
  editHostForm.value = {
    id: h.id,
    label: h.label,
    hostname: h.hostname,
    port: h.port,
    protocol: h.protocol || "ssh",
    tags: (h.tags || []).join(", "),
    use_inline_identity: hasInlineIdentity,
    identity_id: h.identity_id || "",
    auth_type: (h.identity_auth_type as "password" | "publickey") || "password",
    ssh_username: hasInlineIdentity ? h.ssh_username || "" : "",
    password: "",
    private_key: "",
    key_passphrase: "",
    folder_id: h.folder_id,
    jump_host_id: h.jump_host_id,
  };
  showEditHost.value = true;
}

async function submitEditHost() {
  const f = editHostForm.value;
  const body: Record<string, unknown> = {
    label: f.label.trim(),
    hostname: f.hostname.trim(),
    port: Number(f.port) || defaultPort(f.protocol),
    protocol: f.protocol || "ssh",
    folder_id: f.folder_id,
    jump_host_id: f.jump_host_id,
  };
  
  if (f.use_inline_identity) {
    body.use_inline_identity = true;
    body.auth_type = f.auth_type;
    body.ssh_username = f.ssh_username.trim();
    if (f.auth_type === "password") {
      body.password = f.password;
    } else {
      body.private_key = f.private_key;
      if (f.key_passphrase) {
        body.key_passphrase = f.key_passphrase;
      }
    }
  } else {
    body.identity_id = f.identity_id;
  }

  body.tags = parseTagsInput(f.tags);
  
  await api.patchHost(f.id, body);
  showEditHost.value = false;
  allHosts.value = await api.listHosts();
  await refreshBrowse();
}

async function deleteFolderRow(id: string) {
  if (
    !confirm(
      "Delete this folder and all subfolders? Hosts in those folders become unfiled (root).",
    )
  )
    return;
  await api.deleteFolder(id);
  if (currentFolderId.value === id) {
    currentFolderId.value = null;
  }
  await refreshData();
}

async function deleteHostRow(id: string) {
  if (!confirm("Remove this host entry?")) return;
  await api.deleteHost(id);
  allHosts.value = allHosts.value.filter((h) => h.id !== id);
  for (const t of tabs.value.filter((tab) => tab.hostId === id)) {
    closePopoutWindow(t.id);
  }
  tabs.value = tabs.value.filter((t) => t.hostId !== id);
  activePanes.value = activePanes.value.filter(p => tabs.value.some(t => t.id === p));
  if (activePanes.value.length === 0 && tabs.value.length) {
    activePanes.value = [tabs.value[tabs.value.length - 1].id];
  }
  await refreshBrowse();
}

async function deleteIdentityRow(id: string) {
  if (!confirm("Remove this identity?")) return;
  deleteIdentityErr.value = "";
  try {
    await api.deleteIdentity(id);
    await refreshData();
  } catch (e) {
    deleteIdentityErr.value = e instanceof Error ? e.message : "Failed to delete identity";
    deleteIdentityErrId.value = id;
  }
}
</script>

<template>
  <div v-if="checking" class="flex min-h-screen items-center justify-center text-slate-500">
    Loading…
  </div>
  <LoginForm v-else-if="!loggedIn" @logged-in="onLoggedIn" />
  <div v-else class="flex h-screen min-h-0 flex-col bg-surface font-sans">
    <header
      v-show="!sessionFullscreen"
      class="flex shrink-0 items-center justify-between border-b border-slate-800 bg-surface-raised px-3 py-1.5 md:px-4"
    >
      <div class="flex min-w-0 items-center gap-2">
        <button
          type="button"
          class="flex h-8 w-8 shrink-0 items-center justify-center rounded-md text-slate-300 hover:bg-slate-800 hover:text-white"
          aria-controls="hosts-sidebar"
          :aria-expanded="sidebarOpen"
          aria-label="Toggle hosts menu"
          @click="toggleSidebar"
        >
          <span class="sr-only">Menu</span>
          <svg
            class="h-5 w-5"
            fill="none"
            stroke="currentColor"
            stroke-width="2"
            viewBox="0 0 24 24"
            aria-hidden="true"
          >
            <path
              stroke-linecap="round"
              stroke-linejoin="round"
              d="M4 6h16M4 12h16M4 18h16"
            />
          </svg>
        </button>
        <div class="flex items-center gap-2 truncate">
<span class="truncate text-sm font-medium tracking-tight text-white">Vantage</span>
          <span class="truncate text-xs text-slate-400">{{ appVersion }}</span>
        </div>
      </div>
      <div class="flex items-center gap-2">
        <button
          v-if="activePanes.length > 1"
          type="button"
          class="hidden h-8 items-center rounded-md border px-3 text-xs md:inline-flex"
          :class="broadcastMode ? 'border-accent bg-accent/10 text-accent' : 'border-slate-800 text-slate-400 hover:border-slate-700 hover:text-white'"
          @click="broadcastMode = !broadcastMode"
          title="Broadcast input to all visible terminals"
        >
          <span class="flex items-center gap-2">
            <Radio class="h-3.5 w-3.5" />
            Broadcast
          </span>
        </button>
        <div class="relative hidden md:block">
          <button
            ref="snippetsButtonRef"
            type="button"
            class="inline-flex h-8 items-center gap-1 rounded-md px-3 text-xs text-slate-300 hover:bg-slate-800 hover:text-white"
            @click="showSnippetsMenu = !showSnippetsMenu"
          >
            Snippets
            <ChevronDown class="h-3 w-3" />
          </button>
          <div
            v-if="showSnippetsMenu"
            ref="snippetsMenuRef"
            class="absolute right-0 top-full z-50 mt-2 w-64 overflow-hidden rounded-md border border-slate-700 bg-surface-raised shadow-xl"
          >
            <div class="max-h-64 overflow-y-auto p-1">
              <div v-if="snippets.length === 0" class="p-3 text-center text-xs text-slate-500">
                No snippets saved.
              </div>
              <div
                v-for="s in snippets"
                :key="s.id"
                class="flex items-center justify-between group rounded-lg px-2 py-1.5 hover:bg-slate-800"
              >
                <button
                  type="button"
                  class="flex-1 text-left text-sm text-white truncate"
                  @click="runSnippet(s.command)"
                  :title="s.command"
                >
                  {{ s.label }}
                </button>
                <div class="flex items-center gap-1 opacity-0 group-hover:opacity-100 transition-opacity">
                  <button type="button" class="text-slate-400 hover:text-white p-1" @click="openEditSnippet(s)">
                    <Pencil class="h-3 w-3" />
                  </button>
                  <button type="button" class="text-red-400 hover:text-red-300 p-1" @click="deleteSnippet(s.id)">
                    <Trash2 class="h-3 w-3" />
                  </button>
                </div>
              </div>
            </div>
            <div class="border-t border-slate-700 p-1">
              <button
                type="button"
                class="w-full rounded-lg px-2 py-1.5 text-left text-xs text-slate-400 hover:bg-slate-800 hover:text-white"
                @click="openEditSnippet()"
              >
                + Add new snippet...
              </button>
            </div>
          </div>
        </div>
        <button
          type="button"
          class="inline-flex h-8 items-center gap-1 rounded-md px-3 text-xs"
          :class="showFileManager ? 'bg-slate-800 text-white' : 'text-slate-400 hover:bg-slate-800 hover:text-white'"
          @click="showFileManager = !showFileManager"
        >
          <Files class="h-3.5 w-3.5" />
          Files
        </button>
        <button
          v-if="filesPanelLabel()"
          type="button"
          class="inline-flex h-8 items-center rounded-md px-3 text-xs"
          :class="showSftpPanel ? 'bg-slate-800 text-white' : 'text-slate-400 hover:bg-slate-800 hover:text-white'"
          @click="toggleSftp"
        >
          {{ filesPanelLabel() }}
        </button>
        <button
          type="button"
          class="hidden h-8 items-center rounded-md px-3 text-xs text-slate-300 hover:bg-slate-800 hover:text-white md:inline-flex"
          @click="openSettings"
        >
          <span class="inline-flex items-center gap-1"><Settings class="h-3.5 w-3.5" /> Settings</span>
        </button>
        <button
          v-if="appMode !== 'desktop' && appSettings?.mode !== 'desktop'"
          type="button"
          class="hidden h-8 items-center rounded-md px-3 text-xs text-slate-300 hover:bg-slate-800 hover:text-white md:inline-flex"
          @click="openApiKeys"
        >
          API keys
        </button>
        <button
          v-if="auditLogEnabled"
          type="button"
          class="hidden h-8 items-center rounded-md px-3 text-xs text-slate-300 hover:bg-slate-800 hover:text-white md:inline-flex"
          @click="openAuditLog"
        >
          Connection audit
        </button>
        <button
          type="button"
          class="inline-flex h-8 items-center rounded-md px-3 text-xs text-slate-300 hover:bg-slate-800 hover:text-white"
          @click="logout"
        >
          Sign out
        </button>
      </div>
    </header>
    <div class="relative flex min-h-0 flex-1">
      <div
        v-show="sidebarOpen && !sessionFullscreen"
        class="fixed inset-0 top-14 z-30 bg-black/50 md:hidden"
        aria-hidden="true"
        @click="sidebarOpen = false"
      />
      <aside
        v-show="!sessionFullscreen"
        id="hosts-sidebar"
        class="flex w-72 shrink-0 flex-col border-r border-white/10 bg-zinc-950/40 transition-all duration-200 ease-out max-md:fixed max-md:bottom-0 max-md:left-0 max-md:top-14 max-md:z-40 max-md:max-h-[calc(100dvh-3.5rem)] max-md:bg-zinc-950 max-md:shadow-2xl md:relative"
        :class="
          sidebarOpen
            ? 'max-md:translate-x-0 md:translate-x-0 md:w-72 md:opacity-100'
            : 'max-md:-translate-x-full md:-translate-x-full md:w-0 md:opacity-0 md:border-r-0 md:overflow-hidden'
        "
      >
        <div class="border-b border-white/10 p-3">
          <div class="text-sm font-medium tracking-tight text-white">Hosts</div>
          <label for="host-search" class="sr-only">Search hosts</label>
          <input
            id="host-search"
            ref="searchInput"
            v-model="searchQuery"
            type="search"
            placeholder="Search hosts"
            class="mt-3 h-8 w-full rounded-md border border-white/10 bg-black/30 px-2.5 text-xs text-white placeholder:text-slate-500 focus:border-accent focus:outline-none focus:ring-1 focus:ring-accent"
            @input="onSearchInput"
          >
          <p
            v-if="searchActive && searchQuery.trim()"
            class="mt-1 text-[10px] text-slate-500"
          >
            Matches in
            {{
              currentFolderId == null
                ? searchQuery.trim().toLowerCase().startsWith("tag:")
                  ? "all folders (tag search)"
                  : "all folders"
                : "this folder and below"
            }}
          </p>
          <nav class="mt-2 flex flex-wrap items-center gap-1 text-[11px] text-slate-400">
            <button
              type="button"
              class="rounded px-1.5 py-0.5 hover:bg-slate-800 hover:text-white"
              @click="goToFolder(null)"
            >
              Home
            </button>
            <template v-for="c in breadcrumb" :key="c.id">
              <span class="text-slate-600">/</span>
              <button
                type="button"
                class="rounded px-1.5 py-0.5 hover:bg-slate-800 hover:text-white"
                @click="goToFolder(c.id)"
              >
                {{ c.label }}
              </button>
            </template>
          </nav>
          <div class="mt-3 flex flex-wrap justify-center gap-1.5">
            <button
              type="button"
              class="inline-flex h-7 items-center gap-1 rounded-md bg-accent px-2.5 text-xs font-medium text-slate-950 hover:bg-accent-muted"
              @click="showHostForm = true"
            >
              <Plus class="h-3.5 w-3.5" aria-hidden="true" />
              Add host
            </button>
            <button
              type="button"
              class="inline-flex h-7 items-center gap-1 rounded-md border border-white/10 bg-white/5 px-2.5 text-xs font-medium text-zinc-200 hover:bg-white/10"
              @click="showFolderForm = true"
            >
              <FolderPlus class="h-3.5 w-3.5" aria-hidden="true" />
              New folder
            </button>
            <button
              type="button"
              class="inline-flex h-7 items-center gap-1 rounded-md border border-white/10 bg-white/5 px-2.5 text-xs font-medium text-zinc-200 hover:bg-white/10"
              @click="openQuick"
            >
              <Plug class="h-3.5 w-3.5" aria-hidden="true" />
              Quick connect
            </button>
            <button
              type="button"
              class="inline-flex h-7 items-center gap-1 rounded-md border border-white/10 bg-white/5 px-2.5 text-xs font-medium text-zinc-200 hover:bg-white/10"
              @click="openIdentities"
            >
              <KeyRound class="h-3.5 w-3.5" aria-hidden="true" />
              Identities
            </button>
          </div>
        </div>
        <div class="min-h-0 flex-1 overflow-auto p-2">
          <p v-if="loadErr" class="mb-2 text-xs text-red-400">{{ loadErr }}</p>
          <ul v-if="!searchActive" class="mb-3 space-y-1">
            <li
              v-for="f in browseFolders"
              :key="'f' + f.id"
              class="group flex items-center justify-between gap-1 rounded-md px-2 py-1.5 hover:bg-white/5"
            >
              <button
                type="button"
                class="min-w-0 flex-1 truncate text-left text-sm text-zinc-200 hover:text-white"
                @click="goToFolder(f.id)"
              >
                <span class="inline-flex items-center gap-1.5">
                  <Folder class="h-4 w-4 shrink-0 text-accent" aria-hidden="true" />
                  <span>{{ f.label }}</span>
                </span>
              </button>
              <div class="flex gap-1 shrink-0">
                <button
                  type="button"
                  class="text-slate-400/70 hover:text-slate-300"
                  title="Rename folder"
                  @click="openEditFolder(f)"
                >
                  <Pencil class="h-3 w-3" aria-hidden="true" />
                </button>
                <button
                  type="button"
                  class="text-red-400/70 hover:text-red-400"
                  title="Delete folder"
                  @click="deleteFolderRow(f.id)"
                >
                  <Trash2 class="h-3 w-3" aria-hidden="true" />
                </button>
              </div>
            </li>
          </ul>
          <div v-if="browseHosts.length" class="mb-2 flex items-center justify-between px-2">
            <label for="app-1" class="text-[11px] text-slate-500">Sort</label>
            <select id="app-1"
              v-model="hostSortOrder"
              class="h-7 rounded-md border border-white/10 bg-black/30 px-2 text-xs text-zinc-200"
            >
              <option value="name">Name</option>
              <option value="last_connected">Last connected</option>
            </select>
          </div>
          <ul class="space-y-2">
            <li
              v-for="h in getSortedBrowseHosts()"
              :key="'h' + h.id"
              class="rounded-lg border border-white/10 bg-black/35 p-2.5"
            >
              <div class="flex items-start gap-2">
                <button
                  type="button"
                  class="flex min-w-0 flex-1 items-center gap-2 text-left text-sm font-medium text-white hover:text-accent"
                  @click="openTab(h)"
                >
                  <span
                    class="inline-block h-2 w-2 shrink-0 rounded-full"
                    :class="hostUpClass(h.id)"
                    :title="hostUpTitle(h.id)"
                    :aria-label="hostUpTitle(h.id)"
                  />
                  <span class="min-w-0 truncate">{{ h.label }}</span>
                </button>
                <div class="flex shrink-0 gap-1">
                  <button
                    type="button"
                    class="rounded p-1 text-slate-400 hover:bg-white/10 hover:text-white"
                    title="Edit host"
                    @click="openEditHost(h)"
                  >
                    <Pencil class="h-3 w-3" aria-hidden="true" />
                  </button>
                  <button
                    type="button"
                    class="rounded p-1 text-slate-400 hover:bg-white/10 hover:text-red-400"
                    title="Delete host"
                    @click="deleteHostRow(h.id)"
                  >
                    <Trash2 class="h-3 w-3" aria-hidden="true" />
                  </button>
                </div>
              </div>
              <div class="mt-1 truncate pl-4 font-mono text-[10px] text-slate-400">
                {{ h.hostname }}:{{ h.port }} · {{ (h.protocol || "ssh").toUpperCase() }} · <span class="text-accent/80">{{ h.identity_label }}</span><span v-if="h.ssh_username"> · {{ h.ssh_username }}</span>
              </div>
              <p
                v-if="h.jump_host_id"
                class="mt-0.5 truncate pl-4 text-[10px] text-slate-500"
              >
                via {{ h.jump_host_label || `#${h.jump_host_id}` }}
              </p>
              <div
                v-if="h.tags?.length"
                class="mt-1.5 flex flex-wrap gap-1 pl-4"
              >
                <button
                  v-for="tag in h.tags"
                  :key="tag"
                  type="button"
                  class="rounded-md border border-accent/30 bg-accent/10 px-1.5 py-0.5 text-[10px] text-accent hover:bg-accent/20"
                  :title="`Search tag:${tag}`"
                  @click.stop="searchByTag(tag)"
                >
                  {{ tag }}
                </button>
              </div>
              <p
                v-if="searchActive"
                class="mt-0.5 truncate pl-4 text-[10px] text-slate-500"
              >
                {{ folderOptionLabel(h.folder_id) }}
              </p>
            </li>
          </ul>
          <p
            v-if="!browseFolders.length && !browseHosts.length && !loadErr"
            class="py-4 text-center text-xs text-slate-500"
          >
            {{
              searchActive
                ? "No hosts match."
                : "Empty folder - add a host or subfolder."
            }}
          </p>
        </div>
        <div v-if="appMode === 'desktop'" class="shrink-0 border-t border-white/10 p-2">
          <VaultSwitcher
            :has-open-work="vaultHasOpenWork"
            :release-work="releaseVaultWork"
            @switched="onVaultSwitched"
          />
        </div>
      </aside>
      <main class="flex min-h-0 min-w-0 flex-1 flex-col">
        <FileManager
          v-show="showFileManager"
          class="min-h-0 flex-1"
          :sessions="sshSessions"
          :open="showFileManager"
        />
        <div v-show="!showFileManager" class="flex min-h-0 flex-1 flex-col">
        <div
          v-if="!tabs.length"
          class="flex flex-1 items-center justify-center text-sm text-slate-500"
        >
          Select a host to open a tab, or add one from the sidebar.
        </div>
        <template v-else>
          <p v-if="popoutErr" class="shrink-0 px-3 py-1 text-xs text-red-400">{{ popoutErr }}</p>
          <div
            v-show="!sessionFullscreen"
            class="flex shrink-0 items-stretch border-b border-slate-800 bg-surface-raised px-2 pt-2"
          >
            <div class="flex min-w-0 flex-1 gap-1 overflow-x-auto">
              <button
                v-for="t in tabs"
                :key="t.id"
                type="button"
                draggable="true"
                @dragstart="onTabDragStart(t.id)"
                @dragover.prevent
                @drop="onTabDrop(t.id)"
                @dragend="onTabDragEnd"
                class="flex items-center gap-2 rounded-t-lg border border-b-0 px-3 py-2 text-sm transition-colors"
                :class="[
                  popouts[t.id]
                    ? 'border-slate-700/80 bg-slate-900 text-slate-300'
                    : activePanes.includes(t.id)
                      ? 'border-slate-700 bg-surface text-white'
                      : 'border-transparent bg-transparent text-slate-400 hover:text-white',
                  draggedTabId && draggedTabId !== t.id ? 'hover:bg-slate-800/50' : ''
                ]"
                @click="onTabClick(t.id)"
                @contextmenu="onTabContext($event, t.id)"
              >
                <SquareArrowOutUpRight v-if="popouts[t.id]" class="h-3 w-3 shrink-0 text-slate-500" />
                {{ t.label }}
                <span
                  class="rounded px-1 text-slate-500 hover:bg-slate-800 hover:text-white"
                  @click.stop="closeTab(t.id)"
                >×</span>
              </button>
            </div>
            <button
              v-if="primaryTabId()"
              type="button"
              class="mb-0.5 ml-2 shrink-0 self-center rounded-lg border border-slate-700 bg-surface px-2.5 py-2 text-slate-300 hover:bg-slate-800 hover:text-white"
              title="Fullscreen"
              @click="toggleSessionFullscreen"
            >
              <Maximize2 class="h-4 w-4" />
            </button>
          </div>
          <div
            v-if="tabMenu"
            class="fixed z-[80] min-w-[9rem] rounded-lg border border-slate-700 bg-surface-raised py-1 text-sm shadow-xl"
            :style="{ left: tabMenu.x + 'px', top: tabMenu.y + 'px' }"
            @click.stop
          >
            <button
              v-if="popoutSupported && !popouts[tabMenu.id]"
              type="button"
              class="block w-full px-3 py-1.5 text-left text-slate-200 hover:bg-slate-800"
              @click="popOutTab(tabMenu.id)"
            >
              Pop out
            </button>
            <button
              v-else
              type="button"
              class="block w-full px-3 py-1.5 text-left text-slate-200 hover:bg-slate-800"
              @click="dockTab(tabMenu.id)"
            >
              Pop in
            </button>
          </div>
          <div
            class="relative min-h-0 flex-1 flex flex-row gap-2"
            :class="sessionFullscreen ? 'p-0 gap-0' : 'p-2 md:p-3'"
          >
            <div
              v-for="t in tabs"
              v-show="activePanes.includes(t.id) && !popouts[t.id]"
              :key="t.id"
              class="flex-1 min-w-0 h-full"
            >
              <Teleport :disabled="!popoutTarget(t.id)" :to="popoutTarget(t.id) || 'body'">
                <TabContent
                  :ref="(el) => setTabRef(el, t.id)"
                  :host-id="t.hostId"
                  :protocol="t.protocol || 'ssh'"
                  :visible="activePanes.includes(t.id) || !!popouts[t.id]"
                  :show-sftp="showSftpPanel && activePanes.includes(t.id) && !popouts[t.id]"
                  :popped-out="!!popouts[t.id]"
                  :settings="appSettings"
                  @broadcast-data="(data: string) => handleBroadcast(data, t.id)"
                  @fullscreen-change="(on: boolean) => onTabFullscreenChange(t.id, on)"
                  @session-ready="(connId: string) => onSessionReady(t.id, connId)"
                  @session-ended="(connId: string) => onSessionEnded(t.id, connId)"
                />
              </Teleport>
            </div>
            
            <div 
              v-if="draggedTabId && activePanes.length === 1 && !activePanes.includes(draggedTabId)"
              class="absolute inset-y-2 right-2 md:inset-y-3 md:right-3 w-[calc(50%-0.25rem)] z-50 flex items-center justify-center rounded-lg border-2 border-dashed border-accent bg-accent/10 backdrop-blur-[2px] transition-all"
              @dragover.prevent
              @drop="onSplitDrop"
            >
              <span class="font-medium text-accent">Drop to split side-by-side</span>
            </div>
          </div>
        </template>
        </div>
      </main>
    </div>

    <SnippetForm
      v-if="showSnippetForm"
      :snippet="editingSnippet"
      @save="saveSnippet"
      @cancel="showSnippetForm = false"
    />

    <div
      v-if="showApiKeys"
      class="vantage-modal fixed inset-0 z-50 flex items-center justify-center bg-black/60 p-4"
    >
      <div
        class="max-h-[90vh] w-full max-w-4xl overflow-auto rounded-xl border border-slate-800 bg-surface-raised p-6 shadow-xl"
      >
        <div class="flex items-center justify-between gap-3">
          <h2 class="text-lg font-semibold text-white">API keys</h2>
          <button
            type="button"
            class="rounded-lg px-3 py-1.5 text-xs text-slate-400 hover:bg-slate-800 hover:text-white"
            @click="showApiKeys = false"
          >
            Close
          </button>
        </div>
        <p class="mt-1 text-xs text-slate-500">
          Create keys for external systems. Send
          <code class="text-slate-400">Authorization: Bearer &lt;key&gt;</code>
          on API requests. For WebSocket terminals, append
          <code class="text-slate-400">?token=&lt;key&gt;</code>.
        </p>

        <form class="mt-5 rounded-lg border border-slate-800 bg-surface-overlay/40 p-4" @submit.prevent="submitApiKey">
          <h3 class="text-sm font-medium text-white">Create key</h3>
          <label for="app-2" class="mt-3 block text-xs uppercase text-slate-500">Label</label>
          <input id="app-2"
            v-model="apiKeyForm.label"
            required
            maxlength="255"
            placeholder="CI deploy, monitoring, …"
            class="mt-1 w-full rounded border border-slate-700 bg-surface-overlay px-2 py-1.5 text-sm"
          />
          <p class="mt-3 text-xs uppercase text-slate-500">Scopes</p>
          <div class="mt-2 space-y-2">
            <label
              v-for="scope in apiKeyScopes"
              :key="scope.id"
              class="flex cursor-pointer items-start gap-2 rounded border border-slate-800 px-3 py-2 hover:border-slate-700"
            >
              <input
                type="checkbox"
                class="mt-0.5"
                :checked="apiKeyForm.scopes.includes(scope.id)"
                @change="toggleApiKeyScope(scope.id)"
              />
              <span>
                <span class="block text-sm text-slate-200">{{ scope.label }}</span>
                <span class="block text-xs text-slate-500">{{ scope.description }}</span>
              </span>
            </label>
          </div>
          <label for="app-3" class="mt-3 block text-xs uppercase text-slate-500">Expiry (optional)</label>
          <input id="app-3"
            v-model="apiKeyForm.expires_at"
            type="datetime-local"
            class="mt-1 w-full rounded border border-slate-700 bg-surface-overlay px-2 py-1.5 text-sm"
          />
          <p v-if="apiKeyCreateErr" class="mt-3 text-xs text-red-400">{{ apiKeyCreateErr }}</p>
          <div
            v-if="createdApiKey"
            class="mt-3 rounded border border-amber-900/60 bg-amber-950/30 p-3"
          >
            <p class="text-xs text-amber-200">
              Copy this key now - it will not be shown again.
            </p>
            <div class="mt-2 flex items-center gap-2">
              <code class="min-w-0 flex-1 break-all rounded bg-surface-overlay px-2 py-1 text-[11px] text-slate-200">
                {{ createdApiKey }}
              </code>
              <button
                type="button"
                class="shrink-0 rounded bg-slate-800 px-2 py-1 text-xs hover:bg-slate-700"
                @click="copyCreatedApiKey"
              >
                Copy
              </button>
            </div>
          </div>
          <button
            type="submit"
            class="mt-4 rounded-lg bg-accent px-3 py-1.5 text-xs font-medium text-slate-950 hover:bg-accent-muted disabled:opacity-50"
            :disabled="apiKeyCreating || !apiKeyForm.scopes.length"
          >
            {{ apiKeyCreating ? "Creating…" : "Create key" }}
          </button>
        </form>

        <p v-if="apiKeysErr" class="mt-4 text-xs text-red-400">{{ apiKeysErr }}</p>
        <p v-else-if="apiKeysLoading" class="mt-4 text-xs text-slate-400">Loading…</p>
        <div v-else class="mt-4 overflow-x-auto">
          <table class="min-w-full text-left text-xs">
            <thead class="text-slate-500">
              <tr class="border-b border-slate-800">
                <th class="px-2 py-2 font-medium">Label</th>
                <th class="px-2 py-2 font-medium">Prefix</th>
                <th class="px-2 py-2 font-medium">Scopes</th>
                <th class="px-2 py-2 font-medium">Expires</th>
                <th class="px-2 py-2 font-medium">Last used</th>
                <th class="px-2 py-2 font-medium">Status</th>
                <th class="px-2 py-2 font-medium"></th>
              </tr>
            </thead>
            <tbody>
              <tr
                v-for="row in apiKeyRows"
                :key="row.id"
                class="border-b border-slate-900/80 text-slate-300"
              >
                <td class="px-2 py-2">{{ row.label }}</td>
                <td class="px-2 py-2 font-mono text-[11px]">{{ row.key_prefix }}…</td>
                <td class="px-2 py-2">{{ fmtScopes(row.scopes) }}</td>
                <td class="px-2 py-2">{{ row.expires_at ? fmtDate(row.expires_at) : "Never" }}</td>
                <td class="px-2 py-2">{{ row.last_used_at ? fmtDate(row.last_used_at) : "Never" }}</td>
                <td class="px-2 py-2">{{ apiKeyStatus(row) }}</td>
                <td class="px-2 py-2 text-right">
                  <button
                    type="button"
                    class="rounded px-2 py-1 text-red-400 hover:bg-slate-800"
                    @click="deleteApiKey(row.id, row.label)"
                  >
                    Delete
                  </button>
                </td>
              </tr>
              <tr v-if="!apiKeyRows.length">
                <td class="px-2 py-4 text-center text-slate-500" colspan="7">
                  No API keys yet.
                </td>
              </tr>
            </tbody>
          </table>
        </div>
      </div>
    </div>

    <div
      v-if="showAuditLog"
      class="vantage-modal fixed inset-0 z-50 flex items-center justify-center bg-black/60 p-4"
    >
      <div
        class="max-h-[90vh] w-full max-w-4xl overflow-auto rounded-xl border border-slate-800 bg-surface-raised p-6 shadow-xl"
      >
        <div class="flex items-center justify-between gap-3">
          <h2 class="text-lg font-semibold text-white">Connection audit</h2>
          <div class="flex gap-2">
            <button
              v-if="!auditShowAll"
              type="button"
              class="rounded-lg bg-slate-800 px-3 py-1.5 text-xs hover:bg-slate-700"
              @click="loadAllAuditLog"
            >
              Show all
            </button>
            <button
              type="button"
              class="rounded-lg px-3 py-1.5 text-xs text-slate-400 hover:bg-slate-800 hover:text-white"
              @click="showAuditLog = false"
            >
              Close
            </button>
          </div>
        </div>
        <p class="mt-1 text-xs text-slate-500">
          Recent SSH sessions from the last 7 days and how long they lasted.
        </p>
        <p v-if="auditErr" class="mt-3 text-xs text-red-400">{{ auditErr }}</p>
        <p v-else-if="auditLoading" class="mt-3 text-xs text-slate-400">
          Loading…
        </p>
        <div v-else class="mt-4 overflow-x-auto">
          <table class="min-w-full text-left text-xs">
            <thead class="text-slate-500">
              <tr class="border-b border-slate-800">
                <th class="px-2 py-2 font-medium">Host</th>
                <th class="px-2 py-2 font-medium">Address</th>
                <th class="px-2 py-2 font-medium">Started</th>
                <th class="px-2 py-2 font-medium">Ended</th>
                <th class="px-2 py-2 font-medium">Duration</th>
              </tr>
            </thead>
            <tbody>
              <tr
                v-for="r in auditRows"
                :key="r.id"
                class="border-b border-slate-900/80 text-slate-300"
              >
                <td class="px-2 py-2">
                  <div class="truncate">{{ r.host_label }}</div>
                  <div
                    v-if="r.jump_host_id"
                    class="truncate text-[10px] text-slate-500"
                  >
                    via #{{ r.jump_host_id }}
                  </div>
                </td>
                <td class="px-2 py-2 font-mono text-[11px]">
                  {{ r.hostname }}:{{ r.port }}
                </td>
                <td class="px-2 py-2">{{ fmtDate(r.started_at) }}</td>
                <td class="px-2 py-2">{{ fmtDate(r.ended_at) }}</td>
                <td class="px-2 py-2">{{ fmtDuration(r.duration_seconds) }}</td>
              </tr>
              <tr v-if="!auditRows.length">
                <td class="px-2 py-4 text-center text-slate-500" colspan="5">
                  No connection sessions yet.
                </td>
              </tr>
            </tbody>
          </table>
        </div>
      </div>
    </div>

    <div
      v-if="showIdentities"
      class="vantage-modal fixed inset-0 z-50 flex items-center justify-center bg-black/60 p-4"
      @click.self="showIdentities = false"
    >
      <div class="flex max-h-[90vh] w-full max-w-lg flex-col overflow-hidden rounded-xl border border-slate-800 bg-surface-raised shadow-xl">
        <div class="flex items-center justify-between border-b border-slate-800 px-6 py-4">
          <h2 class="text-lg font-semibold text-white">Identities</h2>
          <button
            type="button"
            class="rounded-lg bg-accent px-3 py-1.5 text-sm font-medium text-slate-950 hover:bg-accent-muted"
            @click="openNewIdentity"
          >
            Add identity
          </button>
        </div>
        <div class="min-h-0 flex-1 overflow-auto p-4">
          <p v-if="deleteIdentityErr" class="mb-3 text-sm text-red-400">
            {{ deleteIdentityErr }}
            <button
              type="button"
              class="ml-2 underline hover:text-red-300"
              @click="deleteIdentityErr = ''"
            >
              Dismiss
            </button>
          </p>
          <p v-if="!identities.length" class="py-8 text-center text-sm text-slate-500">
            No saved identities yet.
          </p>
          <ul v-else class="space-y-1">
            <li
              v-for="i in identities"
              :key="i.id"
              class="flex items-center justify-between gap-2 rounded-lg border border-slate-800 bg-surface-overlay px-3 py-2"
            >
              <div class="min-w-0">
                <div class="truncate text-sm text-white">{{ i.label }}</div>
                <div class="text-[11px] text-slate-500">
                  {{ i.auth_type === "publickey" ? "SSH private key" : "Password" }}
                  <span v-if="i.ssh_username"> · {{ i.ssh_username }}</span>
                </div>
              </div>
              <div class="flex shrink-0 gap-1">
                <button
                  type="button"
                  class="rounded p-1.5 text-slate-400 hover:bg-slate-800 hover:text-white"
                  title="Edit identity"
                  @click="openEditIdentity(i)"
                >
                  <Pencil class="h-4 w-4" aria-hidden="true" />
                </button>
                <button
                  type="button"
                  class="rounded p-1.5 text-red-400/70 hover:bg-slate-800 hover:text-red-400"
                  title="Delete identity"
                  @click="deleteIdentityRow(i.id)"
                >
                  <Trash2 class="h-4 w-4" aria-hidden="true" />
                </button>
              </div>
            </li>
          </ul>
        </div>
        <div class="border-t border-slate-800 px-6 py-3 text-right">
          <button
            type="button"
            class="rounded-lg px-4 py-2 text-sm text-slate-400 hover:bg-slate-800"
            @click="showIdentities = false"
          >
            Close
          </button>
        </div>
      </div>
    </div>

    <div
      v-if="showIdentityForm"
      class="vantage-modal fixed inset-0 z-[60] flex items-center justify-center bg-black/60 p-4"
    >
      <form
        class="max-h-[90vh] w-full max-w-lg overflow-auto rounded-xl border border-slate-800 bg-surface-raised p-6 shadow-xl"
        @submit.prevent="submitIdentity"
      >
        <h2 class="text-lg font-semibold text-white">New identity</h2>
        <label for="app-4" class="mt-4 block text-xs uppercase text-slate-500">Label</label>
        <input id="app-4"
          v-model="identityForm.label"
          required
          class="mt-1 w-full rounded border border-slate-700 bg-surface-overlay px-2 py-1.5 text-sm"
        />
        <label for="app-5" class="mt-3 block text-xs uppercase text-slate-500">Auth</label>
        <select id="app-5"
          v-model="identityForm.auth_type"
          class="mt-1 w-full rounded border border-slate-700 bg-surface-overlay px-2 py-1.5 text-sm"
        >
          <option value="password">Password</option>
          <option value="publickey">SSH private key</option>
        </select>
        <label for="app-6" class="mt-3 block text-xs uppercase text-slate-500">Username</label>
        <input id="app-6"
          v-model="identityForm.ssh_username"
          required
          autocomplete="off"
          class="mt-1 w-full rounded border border-slate-700 bg-surface-overlay px-2 py-1.5 text-sm"
        />
        <template v-if="identityForm.auth_type === 'password'">
          <label for="app-7" class="mt-3 block text-xs uppercase text-slate-500">Password</label>
          <input id="app-7"
            v-model="identityForm.password"
            type="password"
            required
            class="mt-1 w-full rounded border border-slate-700 bg-surface-overlay px-2 py-1.5 text-sm"
          />
        </template>
        <template v-else>
          <label for="app-8" class="mt-3 block text-xs uppercase text-slate-500">Private key (PEM)</label>
          <textarea id="app-8"
            v-model="identityForm.private_key"
            required
            rows="6"
            class="mt-1 w-full rounded border border-slate-700 bg-surface-overlay px-2 py-1.5 font-mono text-xs"
          />
          <label for="app-9" class="mt-3 block text-xs uppercase text-slate-500">Key passphrase (optional)</label>
          <input id="app-9"
            v-model="identityForm.key_passphrase"
            type="password"
            class="mt-1 w-full rounded border border-slate-700 bg-surface-overlay px-2 py-1.5 text-sm"
          />
        </template>
        <div class="mt-6 flex justify-end gap-2">
          <button
            type="button"
            class="rounded-lg px-4 py-2 text-sm text-slate-400 hover:bg-slate-800"
            @click="showIdentityForm = false"
          >
            Cancel
          </button>
          <button
            type="submit"
            class="rounded-lg bg-accent px-4 py-2 text-sm font-medium text-slate-950"
          >
            Save
          </button>
        </div>
      </form>
    </div>

    <div
      v-if="showEditIdentity"
      class="vantage-modal fixed inset-0 z-[60] flex items-center justify-center bg-black/60 p-4"
    >
      <form
        class="max-h-[90vh] w-full max-w-lg overflow-auto rounded-xl border border-slate-800 bg-surface-raised p-6 shadow-xl"
        @submit.prevent="submitEditIdentity"
      >
        <h2 class="text-lg font-semibold text-white">Edit identity</h2>
        <label for="app-10" class="mt-4 block text-xs uppercase text-slate-500">Label</label>
        <input id="app-10"
          v-model="editIdentityForm.label"
          required
          class="mt-1 w-full rounded border border-slate-700 bg-surface-overlay px-2 py-1.5 text-sm"
        />
        <p class="mt-3 block text-xs font-medium tracking-[0.01em] text-[#a1a1aa]">Auth type</p>
        <div class="mt-1 rounded border border-slate-700 bg-surface-overlay px-2 py-1.5 text-sm text-slate-400">
          {{ editIdentityForm.auth_type }}
        </div>
        <p class="mt-1 text-[10px] text-slate-500">Auth type cannot be changed</p>
        <label for="app-11" class="mt-3 block text-xs uppercase text-slate-500">Username</label>
        <input id="app-11"
          v-model="editIdentityForm.ssh_username"
          placeholder="Leave empty to keep unchanged"
          autocomplete="off"
          class="mt-1 w-full rounded border border-slate-700 bg-surface-overlay px-2 py-1.5 text-sm"
        />
        <template v-if="editIdentityForm.auth_type === 'password'">
          <label for="app-12" class="mt-3 block text-xs uppercase text-slate-500">Password (optional)</label>
          <input id="app-12"
            v-model="editIdentityForm.password"
            type="password"
            placeholder="Leave empty to keep current password"
            class="mt-1 w-full rounded border border-slate-700 bg-surface-overlay px-2 py-1.5 text-sm"
          />
        </template>
        <template v-else>
          <label for="app-13" class="mt-3 block text-xs uppercase text-slate-500">Private key (PEM, optional)</label>
          <textarea id="app-13"
            v-model="editIdentityForm.private_key"
            placeholder="Leave empty to keep current key"
            rows="6"
            class="mt-1 w-full rounded border border-slate-700 bg-surface-overlay px-2 py-1.5 font-mono text-xs"
          />
          <label for="app-14" class="mt-3 block text-xs uppercase text-slate-500">Key passphrase (optional)</label>
          <input id="app-14"
            v-model="editIdentityForm.key_passphrase"
            type="password"
            placeholder="Leave empty to remove passphrase"
            class="mt-1 w-full rounded border border-slate-700 bg-surface-overlay px-2 py-1.5 text-sm"
          />
        </template>
        <div class="mt-6 flex justify-end gap-2">
          <button
            type="button"
            class="rounded-lg px-4 py-2 text-sm text-slate-400 hover:bg-slate-800"
            @click="showEditIdentity = false"
          >
            Cancel
          </button>
          <button
            type="submit"
            class="rounded-lg bg-accent px-4 py-2 text-sm font-medium text-slate-950"
          >
            Save
          </button>
        </div>
      </form>
    </div>

    <div
      v-if="showQuick"
      class="vantage-modal fixed inset-0 z-50 flex items-center justify-center bg-black/60 p-4"
    >
      <form
        class="max-h-[90vh] w-full max-w-md overflow-auto rounded-xl border border-slate-800 bg-surface-raised p-6 shadow-xl"
        @submit.prevent="submitQuick"
      >
        <h2 class="text-lg font-semibold text-white">Quick connect</h2>
        <p class="mt-1 text-xs text-slate-500">This connection is not saved.</p>
        <label for="app-15" class="mt-4 block text-xs uppercase text-slate-500">Protocol</label>
        <select id="app-15"
          v-model="quickForm.protocol"
          class="mt-1 w-full rounded border border-slate-700 bg-surface-overlay px-2 py-1.5 text-sm"
          @change="quickForm.port = defaultPort(quickForm.protocol); if (quickForm.protocol !== 'ssh' && quickForm.auth_type === 'publickey') quickForm.auth_type = 'password'"
        >
          <option value="ssh">SSH</option>
          <option value="vnc">VNC</option>
          <option value="rdp">RDP</option>
        </select>
        <label for="app-16" class="mt-3 block text-xs uppercase text-slate-500">Hostname or IP</label>
        <input id="app-16" v-model="quickForm.hostname" required class="mt-1 w-full rounded border border-slate-700 bg-surface-overlay px-2 py-1.5 text-sm" />
        <label for="app-17" class="mt-3 block text-xs uppercase text-slate-500">Port</label>
        <input id="app-17" v-model.number="quickForm.port" type="number" required class="mt-1 w-full rounded border border-slate-700 bg-surface-overlay px-2 py-1.5 text-sm" />
        <template v-if="quickForm.auth_type !== 'identity'">
          <label for="app-18" class="mt-3 block text-xs uppercase text-slate-500">{{ credUsernameLabel(quickForm.protocol) }}</label>
          <input id="app-18" v-model="quickForm.ssh_username" :required="quickForm.protocol !== 'vnc'" class="mt-1 w-full rounded border border-slate-700 bg-surface-overlay px-2 py-1.5 text-sm" />
        </template>
        <label for="app-19" class="mt-3 block text-xs uppercase text-slate-500">Auth type</label>
        <select id="app-19" v-model="quickForm.auth_type" class="mt-1 w-full rounded border border-slate-700 bg-surface-overlay px-2 py-1.5 text-sm">
          <option value="identity">Saved identity</option>
          <option value="password">Password</option>
          <option v-if="quickForm.protocol === 'ssh'" value="publickey">Private key</option>
        </select>
        <template v-if="quickForm.auth_type === 'identity'">
          <label for="app-20" class="mt-3 block text-xs uppercase text-slate-500">Identity</label>
          <select id="app-20" v-model="quickForm.identity_id" required class="mt-1 w-full rounded border border-slate-700 bg-surface-overlay px-2 py-1.5 text-sm">
            <option v-if="identities.length === 0" value="" disabled>No saved identities</option>
            <option v-for="i in identities" :key="i.id" :value="i.id">
              {{ i.label }}{{ i.ssh_username ? ` (${i.ssh_username})` : "" }} ({{ i.auth_type }})
            </option>
          </select>
        </template>
        <template v-else-if="quickForm.protocol !== 'ssh' || quickForm.auth_type === 'password'">
          <label for="app-21" class="mt-3 block text-xs uppercase text-slate-500">Password</label>
          <input id="app-21" v-model="quickForm.password" type="password" :required="quickForm.protocol === 'rdp' || (quickForm.protocol === 'ssh' && quickForm.auth_type === 'password')" class="mt-1 w-full rounded border border-slate-700 bg-surface-overlay px-2 py-1.5 text-sm" />
        </template>
        <template v-else>
          <label for="app-22" class="mt-3 block text-xs uppercase text-slate-500">Private key</label>
          <textarea id="app-22" v-model="quickForm.private_key" required rows="4" class="mt-1 w-full rounded border border-slate-700 bg-surface-overlay px-2 py-1.5 font-mono text-xs" placeholder="-----BEGIN PRIVATE KEY-----" />
          <label for="app-23" class="mt-3 block text-xs uppercase text-slate-500">Key passphrase (optional)</label>
          <input id="app-23" v-model="quickForm.key_passphrase" type="password" class="mt-1 w-full rounded border border-slate-700 bg-surface-overlay px-2 py-1.5 text-sm" />
        </template>
        <template v-if="quickForm.protocol === 'ssh'">
          <label for="app-24" class="mt-3 block text-xs uppercase text-slate-500">Jump host (optional)</label>
          <select id="app-24" v-model="quickForm.jump_host_id" class="mt-1 w-full rounded border border-slate-700 bg-surface-overlay px-2 py-1.5 text-sm">
            <option value="">None (direct)</option>
            <option v-for="h in allHosts.filter((x) => x.protocol === 'ssh')" :key="h.id" :value="h.id">
              {{ h.label }} ({{ h.hostname }}:{{ h.port }})
            </option>
          </select>
        </template>
        <p v-if="quickErr" class="mt-3 text-sm text-red-400">{{ quickErr }}</p>
        <div class="mt-5 flex justify-end gap-2">
          <button type="button" class="rounded-md px-3 py-1.5 text-sm text-slate-300 hover:bg-white/10" @click="showQuick = false">Cancel</button>
          <button type="submit" class="rounded-md bg-accent px-3 py-1.5 text-sm font-medium text-slate-950 hover:bg-accent-muted" :disabled="quickBusy">
            {{ quickBusy ? "Connecting…" : "Connect" }}
          </button>
        </div>
      </form>
    </div>

    <div
      v-if="showHostForm"
      class="vantage-modal fixed inset-0 z-50 flex items-center justify-center bg-black/60 p-4"
    >
      <form
        class="w-full max-w-md rounded-xl border border-slate-800 bg-surface-raised p-6 shadow-xl"
        @submit.prevent="submitHost"
      >
        <h2 class="text-lg font-semibold text-white">New host</h2>
        <p class="mt-1 text-xs text-slate-500">
          Folder: {{ folderOptionLabel(currentFolderId) }}
        </p>
        <label for="app-25" class="mt-4 block text-xs uppercase text-slate-500">Label</label>
        <input id="app-25"
          v-model="hostForm.label"
          required
          class="mt-1 w-full rounded border border-slate-700 bg-surface-overlay px-2 py-1.5 text-sm"
        />
        <label for="app-26" class="mt-3 block text-xs uppercase text-slate-500">Protocol</label>
        <select id="app-26"
          v-model="hostForm.protocol"
          class="mt-1 w-full rounded border border-slate-700 bg-surface-overlay px-2 py-1.5 text-sm"
          @change="onProtocolChange(hostForm)"
        >
          <option value="ssh">SSH</option>
          <option value="vnc">VNC</option>
          <option value="rdp">RDP</option>
        </select>
        <label for="app-27" class="mt-3 block text-xs uppercase text-slate-500">Hostname or IP</label>
        <input id="app-27"
          v-model="hostForm.hostname"
          required
          class="mt-1 w-full rounded border border-slate-700 bg-surface-overlay px-2 py-1.5 text-sm"
        />
        <label for="app-28" class="mt-3 block text-xs uppercase text-slate-500">Port</label>
        <input id="app-28"
          v-model.number="hostForm.port"
          type="number"
          min="1"
          max="65535"
          class="mt-1 w-full rounded border border-slate-700 bg-surface-overlay px-2 py-1.5 text-sm"
        />
        <label for="app-29" class="mt-3 block text-xs uppercase text-slate-500">Tags</label>
        <TagInput id="app-29" v-model="hostForm.tags" :suggestions="allTags" />
        <p class="mt-1 text-[10px] text-slate-500">
          Comma-separated. Search with
          <code class="text-slate-400">tag:name</code>.
        </p>
        <p class="mt-3 block text-xs font-medium tracking-[0.01em] text-[#a1a1aa]">Credentials</p>
        <div class="mt-1 flex gap-2">
          <label class="flex items-center gap-2 cursor-pointer">
            <input
              type="radio"
              :checked="!hostForm.use_inline_identity"
              @change="hostForm.use_inline_identity = false"
              class="w-4 h-4"
            />
            <span class="text-sm">Saved identity</span>
          </label>
          <label class="flex items-center gap-2 cursor-pointer">
            <input
              type="radio"
              :checked="hostForm.use_inline_identity"
              @change="hostForm.use_inline_identity = true"
              class="w-4 h-4"
            />
            <span class="text-sm">One-time</span>
          </label>
        </div>
        <div v-if="!hostForm.use_inline_identity" class="mt-3">
          <label for="app-30" class="block text-xs uppercase text-slate-500">Identity</label>
          <select id="app-30"
            v-model="hostForm.identity_id"
            required
            class="mt-1 w-full rounded border border-slate-700 bg-surface-overlay px-2 py-1.5 text-sm"
          >
            <option v-for="i in identities" :key="i.id" :value="i.id">
              {{ i.label }}{{ i.ssh_username ? ` (${i.ssh_username})` : "" }} ({{ i.auth_type }})
            </option>
          </select>
        </div>
        <div v-else class="mt-3 space-y-3">
          <div v-if="hostForm.protocol === 'ssh'">
            <label for="app-31" class="block text-xs uppercase text-slate-500">Auth type</label>
            <select id="app-31"
              v-model="hostForm.auth_type"
              class="mt-1 w-full rounded border border-slate-700 bg-surface-overlay px-2 py-1.5 text-sm"
            >
              <option value="password">Password</option>
              <option value="publickey">Public key</option>
            </select>
          </div>
          <div>
            <label for="app-32" class="block text-xs uppercase text-slate-500">{{ credUsernameLabel(hostForm.protocol) }}</label>
            <input id="app-32"
              v-model="hostForm.ssh_username"
              :required="hostForm.protocol !== 'vnc'"
              class="mt-1 w-full rounded border border-slate-700 bg-surface-overlay px-2 py-1.5 text-sm"
            />
          </div>
          <div v-if="hostForm.auth_type === 'password' || hostForm.protocol !== 'ssh'">
            <label for="app-33" class="block text-xs uppercase text-slate-500">Password</label>
            <input id="app-33"
              v-model="hostForm.password"
              type="password"
              required
              class="mt-1 w-full rounded border border-slate-700 bg-surface-overlay px-2 py-1.5 text-sm"
            />
          </div>
          <div v-else-if="hostForm.protocol === 'ssh'">
            <label for="app-34" class="block text-xs uppercase text-slate-500">Private key</label>
            <textarea id="app-34"
              v-model="hostForm.private_key"
              required
              rows="4"
              class="mt-1 w-full rounded border border-slate-700 bg-surface-overlay px-2 py-1.5 text-sm font-mono text-xs"
              placeholder="-----BEGIN PRIVATE KEY-----"
            />
            <label for="app-35" class="mt-2 block text-xs uppercase text-slate-500">Key passphrase (optional)</label>
            <input id="app-35"
              v-model="hostForm.key_passphrase"
              type="password"
              class="mt-1 w-full rounded border border-slate-700 bg-surface-overlay px-2 py-1.5 text-sm"
            />
          </div>
        </div>
        <label for="app-36" v-if="hostForm.protocol === 'ssh'" class="mt-3 block text-xs uppercase text-slate-500">Jump host (optional)</label>
        <select id="app-36"
          v-if="hostForm.protocol === 'ssh'"
          class="mt-1 w-full rounded border border-slate-700 bg-surface-overlay px-2 py-1.5 text-sm"
          :value="hostForm.jump_host_id === null ? '' : String(hostForm.jump_host_id)"
          @change="
            hostForm.jump_host_id =
              ($event.target as HTMLSelectElement).value === ''
                ? null
                : ($event.target as HTMLSelectElement).value
          "
        >
          <option value="">None (direct)</option>
          <option v-for="h in allHosts" :key="h.id" :value="String(h.id)">
            {{ h.label }} ({{ h.hostname }}:{{ h.port }})
          </option>
        </select>
        <div class="mt-6 flex justify-end gap-2">
          <button
            type="button"
            class="rounded-lg px-4 py-2 text-sm text-slate-400 hover:bg-slate-800"
            @click="showHostForm = false"
          >
            Cancel
          </button>
          <button
            type="submit"
            class="rounded-lg bg-accent px-4 py-2 text-sm font-medium text-slate-950"
            :disabled="!hostForm.use_inline_identity && !identities.length"
          >
            Save
          </button>
        </div>
      </form>
    </div>

    <div
      v-if="showFolderForm"
      class="vantage-modal fixed inset-0 z-50 flex items-center justify-center bg-black/60 p-4"
    >
      <form
        class="w-full max-w-sm rounded-xl border border-slate-800 bg-surface-raised p-6 shadow-xl"
        @submit.prevent="submitFolder"
      >
        <h2 class="text-lg font-semibold text-white">New folder</h2>
        <p class="mt-1 text-xs text-slate-500">
          Inside: {{ folderOptionLabel(currentFolderId) }}
        </p>
        <label for="app-37" class="mt-4 block text-xs uppercase text-slate-500">Name</label>
        <input id="app-37"
          v-model="newFolderLabel"
          required
          class="mt-1 w-full rounded border border-slate-700 bg-surface-overlay px-2 py-1.5 text-sm"
        >
        <div class="mt-6 flex justify-end gap-2">
          <button
            type="button"
            class="rounded-lg px-4 py-2 text-sm text-slate-400 hover:bg-slate-800"
            @click="showFolderForm = false"
          >
            Cancel
          </button>
          <button
            type="submit"
            class="rounded-lg bg-accent px-4 py-2 text-sm font-medium text-slate-950"
          >
            Create
          </button>
        </div>
      </form>
    </div>

    <div
      v-if="showEditFolder"
      class="vantage-modal fixed inset-0 z-50 flex items-center justify-center bg-black/60 p-4"
    >
      <form
        class="w-full max-w-sm rounded-xl border border-slate-800 bg-surface-raised p-6 shadow-xl"
        @submit.prevent="submitEditFolder"
      >
        <h2 class="text-lg font-semibold text-white">Rename folder</h2>
        <label for="app-38" class="mt-4 block text-xs uppercase text-slate-500">Name</label>
        <input id="app-38"
          v-model="editFolderForm.label"
          required
          class="mt-1 w-full rounded border border-slate-700 bg-surface-overlay px-2 py-1.5 text-sm"
        >
        <div class="mt-6 flex justify-end gap-2">
          <button
            type="button"
            class="rounded-lg px-4 py-2 text-sm text-slate-400 hover:bg-slate-800"
            @click="showEditFolder = false"
          >
            Cancel
          </button>
          <button
            type="submit"
            class="rounded-lg bg-accent px-4 py-2 text-sm font-medium text-slate-950"
          >
            Save
          </button>
        </div>
      </form>
    </div>

    <div
      v-if="showEditHost"
      class="vantage-modal fixed inset-0 z-50 flex items-center justify-center bg-black/60 p-4"
    >
      <form
        class="max-h-[90vh] w-full max-w-md overflow-auto rounded-xl border border-slate-800 bg-surface-raised p-6 shadow-xl"
        @submit.prevent="submitEditHost"
      >
        <h2 class="text-lg font-semibold text-white">Edit host</h2>
        <label for="app-39" class="mt-4 block text-xs uppercase text-slate-500">Label</label>
        <input id="app-39"
          v-model="editHostForm.label"
          required
          class="mt-1 w-full rounded border border-slate-700 bg-surface-overlay px-2 py-1.5 text-sm"
        >
        <label for="app-40" class="mt-3 block text-xs uppercase text-slate-500">Protocol</label>
        <select id="app-40"
          v-model="editHostForm.protocol"
          class="mt-1 w-full rounded border border-slate-700 bg-surface-overlay px-2 py-1.5 text-sm"
          @change="onProtocolChange(editHostForm)"
        >
          <option value="ssh">SSH</option>
          <option value="vnc">VNC</option>
          <option value="rdp">RDP</option>
        </select>
        <label for="app-41" class="mt-3 block text-xs uppercase text-slate-500">Hostname or IP</label>
        <input id="app-41"
          v-model="editHostForm.hostname"
          required
          class="mt-1 w-full rounded border border-slate-700 bg-surface-overlay px-2 py-1.5 text-sm"
        >
        <label for="app-42" class="mt-3 block text-xs uppercase text-slate-500">Port</label>
        <input id="app-42"
          v-model.number="editHostForm.port"
          type="number"
          min="1"
          max="65535"
          class="mt-1 w-full rounded border border-slate-700 bg-surface-overlay px-2 py-1.5 text-sm"
        >
        <label for="app-43" class="mt-3 block text-xs uppercase text-slate-500">Tags</label>
        <TagInput id="app-43" v-model="editHostForm.tags" :suggestions="allTags" />
        <p class="mt-1 text-[10px] text-slate-500">
          Comma-separated. Search with
          <code class="text-slate-400">tag:name</code>.
        </p>
        <label for="app-44" class="mt-3 block text-xs uppercase text-slate-500">Folder</label>
        <select id="app-44"
          class="mt-1 w-full rounded border border-slate-700 bg-surface-overlay px-2 py-1.5 text-sm"
          :value="editHostForm.folder_id === null ? '' : String(editHostForm.folder_id)"
          @change="
            editHostForm.folder_id =
              ($event.target as HTMLSelectElement).value === ''
                ? null
                : ($event.target as HTMLSelectElement).value
          "
        >
          <option value="">(root)</option>
          <option
            v-for="f in allFolders"
            :key="f.id"
            :value="String(f.id)"
          >
            {{ folderOptionLabel(f.id) }}
          </option>
        </select>
        <p class="mt-3 block text-xs font-medium tracking-[0.01em] text-[#a1a1aa]">Credentials</p>
        <div class="mt-1 flex gap-2">
          <label class="flex items-center gap-2 cursor-pointer">
            <input
              type="radio"
              :checked="!editHostForm.use_inline_identity"
              @change="editHostForm.use_inline_identity = false"
              class="w-4 h-4"
            />
            <span class="text-sm">Saved identity</span>
          </label>
          <label class="flex items-center gap-2 cursor-pointer">
            <input
              type="radio"
              :checked="editHostForm.use_inline_identity"
              @change="editHostForm.use_inline_identity = true"
              class="w-4 h-4"
            />
            <span class="text-sm">One-time</span>
          </label>
        </div>
        <div v-if="!editHostForm.use_inline_identity" class="mt-3">
          <label for="app-45" class="block text-xs uppercase text-slate-500">Identity</label>
          <select id="app-45"
            v-model="editHostForm.identity_id"
            required
            class="mt-1 w-full rounded border border-slate-700 bg-surface-overlay px-2 py-1.5 text-sm"
          >
            <option v-for="i in identities" :key="i.id" :value="i.id">
              {{ i.label }}{{ i.ssh_username ? ` (${i.ssh_username})` : "" }} ({{ i.auth_type }})
            </option>
          </select>
        </div>
        <div v-else class="mt-3 space-y-3">
          <div v-if="editHostForm.protocol === 'ssh'">
            <label for="app-46" class="block text-xs uppercase text-slate-500">Auth type</label>
            <select id="app-46"
              v-model="editHostForm.auth_type"
              class="mt-1 w-full rounded border border-slate-700 bg-surface-overlay px-2 py-1.5 text-sm"
            >
              <option value="password">Password</option>
              <option value="publickey">Public key</option>
            </select>
          </div>
          <div>
            <label for="app-47" class="block text-xs uppercase text-slate-500">{{ credUsernameLabel(editHostForm.protocol) }}</label>
            <input id="app-47"
              v-model="editHostForm.ssh_username"
              :required="editHostForm.protocol !== 'vnc'"
              class="mt-1 w-full rounded border border-slate-700 bg-surface-overlay px-2 py-1.5 text-sm"
            />
          </div>
          <div v-if="editHostForm.auth_type === 'password' || editHostForm.protocol !== 'ssh'">
            <label for="app-48" class="block text-xs uppercase text-slate-500">Password</label>
            <input id="app-48"
              v-model="editHostForm.password"
              type="password"
              class="mt-1 w-full rounded border border-slate-700 bg-surface-overlay px-2 py-1.5 text-sm"
            />
          </div>
          <div v-else-if="editHostForm.protocol === 'ssh'">
            <label for="app-49" class="block text-xs uppercase text-slate-500">Private key</label>
            <textarea id="app-49"
              v-model="editHostForm.private_key"
              rows="4"
              class="mt-1 w-full rounded border border-slate-700 bg-surface-overlay px-2 py-1.5 text-sm font-mono text-xs"
              placeholder="-----BEGIN PRIVATE KEY-----"
            />
            <label for="app-50" class="mt-2 block text-xs uppercase text-slate-500">Key passphrase (optional)</label>
            <input id="app-50"
              v-model="editHostForm.key_passphrase"
              type="password"
              class="mt-1 w-full rounded border border-slate-700 bg-surface-overlay px-2 py-1.5 text-sm"
            />
          </div>
        </div>
        <label for="app-51" v-if="editHostForm.protocol === 'ssh'" class="mt-3 block text-xs uppercase text-slate-500">Jump host (optional)</label>
        <select id="app-51"
          v-if="editHostForm.protocol === 'ssh'"
          class="mt-1 w-full rounded border border-slate-700 bg-surface-overlay px-2 py-1.5 text-sm"
          :value="editHostForm.jump_host_id === null ? '' : String(editHostForm.jump_host_id)"
          @change="
            editHostForm.jump_host_id =
              ($event.target as HTMLSelectElement).value === ''
                ? null
                : ($event.target as HTMLSelectElement).value
          "
        >
          <option value="">None (direct)</option>
          <option
            v-for="h in allHosts.filter((x) => x.id !== editHostForm.id)"
            :key="h.id"
            :value="String(h.id)"
          >
            {{ h.label }} ({{ h.hostname }}:{{ h.port }})
          </option>
        </select>
        <div class="mt-6 flex justify-end gap-2">
          <button
            type="button"
            class="rounded-lg px-4 py-2 text-sm text-slate-400 hover:bg-slate-800"
            @click="showEditHost = false"
          >
            Cancel
          </button>
          <button
            type="submit"
            class="rounded-lg bg-accent px-4 py-2 text-sm font-medium text-slate-950"
          >
            Save
          </button>
        </div>
      </form>
    </div>

    <div
      v-if="showSettings"
      class="vantage-modal fixed inset-0 z-50 flex items-center justify-center bg-black/60 p-4"
    >
      <form
        class="flex max-h-[90vh] w-full max-w-lg flex-col overflow-hidden rounded-xl border border-slate-800 bg-surface-raised p-6 shadow-xl"
        @submit.prevent="submitSettings"
      >
        <div class="min-h-0 flex-1 overflow-y-auto">
        <h2 class="text-lg font-semibold text-white">Settings</h2>
        <p class="mt-1 text-xs text-slate-500">All configuration is stored on this node.</p>
        <template v-if="appMode !== 'desktop' && appSettings?.mode !== 'desktop'">
          <label for="app-52" class="mt-4 block text-xs uppercase text-slate-500">Listen address</label>
          <input id="app-52" v-model="settingsForm.listen_addr" class="mt-1 w-full rounded border border-slate-700 bg-surface-overlay px-2 py-1.5 text-sm" />
        </template>
        <label for="app-53" class="mt-4 block text-xs uppercase text-slate-500">guacd address</label>
        <input id="app-53" v-model="settingsForm.guacd_addr" placeholder="127.0.0.1:4822" class="mt-1 w-full rounded border border-slate-700 bg-surface-overlay px-2 py-1.5 text-sm" />
        <template v-if="appMode !== 'desktop' && appSettings?.mode !== 'desktop'">
          <label for="app-54" class="mt-3 block text-xs uppercase text-slate-500">Shared files directory</label>
          <input id="app-54" v-model="settingsForm.shared_files_dir" class="mt-1 w-full rounded border border-slate-700 bg-surface-overlay px-2 py-1.5 text-sm" />
          <p class="mt-1 text-[11px] text-slate-500">
            Folder on this node (default `/data/shared`). RDP sessions share it as the Vantage drive. Leave **Drive path inside guacd** blank when guacd has that same path mounted.
          </p>
          <label for="app-55" class="mt-3 block text-xs uppercase text-slate-500">Drive path inside guacd</label>
          <input id="app-55" v-model="settingsForm.guacd_drive_path" placeholder="same as shared files directory" class="mt-1 w-full rounded border border-slate-700 bg-surface-overlay px-2 py-1.5 text-sm" />
          <p class="mt-1 text-[11px] text-slate-500">
            Path guacd opens for the RDP drive. guacamole/guacd is UID 1000 and must have this folder mounted. Leave blank if vantaged and guacd share the same filesystem path. The Download folder inside the drive is created by guacd for browser file transfer and is not synced.
          </p>
        </template>
        <label for="app-56" class="mt-3 block text-xs uppercase text-slate-500">Terminal theme</label>
        <select id="app-56" v-model="settingsForm.terminal_theme" class="mt-1 w-full rounded border border-slate-700 bg-surface-overlay px-2 py-1.5 text-sm">
          <option value="default">Default dark</option>
          <option value="light">Light</option>
          <option value="solarized">Solarized</option>
        </select>
        <label for="app-57" class="mt-3 block text-xs uppercase text-slate-500">Terminal font</label>
        <input id="app-57" v-model="settingsForm.terminal_font_family" class="mt-1 w-full rounded border border-slate-700 bg-surface-overlay px-2 py-1.5 text-sm" />
        <label for="app-58" class="mt-3 block text-xs uppercase text-slate-500">Font size</label>
        <input id="app-58" v-model.number="settingsForm.terminal_font_size" type="number" min="8" max="32" class="mt-1 w-full rounded border border-slate-700 bg-surface-overlay px-2 py-1.5 text-sm" />
        <label for="app-59" class="mt-3 block text-xs uppercase text-slate-500">Accent colour</label>
        <div class="mt-1 flex items-center gap-2">
          <label for="accent-picker" class="sr-only">Pick accent colour</label>
          <input id="accent-picker"
            type="color"
            aria-label="Pick accent colour"
            :value="normalizeAccent(settingsForm.accent_color)"
            class="h-9 w-12 cursor-pointer rounded border border-slate-700 bg-surface-overlay"
            @input="onAccentPicker"
          />
          <input id="app-59"
            v-model="settingsForm.accent_color"
            class="min-w-0 flex-1 rounded border border-slate-700 bg-surface-overlay px-2 py-1.5 font-mono text-sm"
            placeholder="#1ebe8a"
          />
          <button
            type="button"
            class="rounded border border-slate-700 px-2 py-1.5 text-xs text-slate-400 hover:bg-slate-800 hover:text-white"
            @click="settingsForm.accent_color = DEFAULT_ACCENT"
          >
            Default
          </button>
        </div>
        <template v-if="appMode === 'desktop' || appSettings?.mode === 'desktop'">
          <label for="app-60" class="mt-3 block text-xs uppercase text-slate-500">Sync server URL</label>
          <input id="app-60" v-model="settingsForm.sync_url" placeholder="https://vantage.example" class="mt-1 w-full rounded border border-slate-700 bg-surface-overlay px-2 py-1.5 text-sm" />
          <p class="mt-1 text-[11px] text-slate-500">Optional. Leave blank to use this app by itself. Set this to a vantaged URL to sync inventory and shared files. Shared files live in this app's data folder. RDP through a remote guacd uses vantaged's shared folder so the guest matches the web UI.</p>
          <label for="app-61" class="mt-3 block text-xs uppercase text-slate-500">Sync API key</label>
          <input id="app-61" v-model="settingsForm.sync_api_key" type="password" :placeholder="appSettings?.sync_api_key_set ? 'Set (leave blank to keep)' : 'Paste API key from vantaged'" class="mt-1 w-full rounded border border-slate-700 bg-surface-overlay px-2 py-1.5 text-sm" />
          <p class="mt-2 text-xs text-slate-400">
            Status:
            <span :class="syncStatus?.last_error && syncStatus.last_error_at && (!syncStatus.last_success_at || syncStatus.last_error_at > syncStatus.last_success_at) ? 'text-red-400' : 'text-slate-300'">
              {{ syncStatusLabel(syncStatus) }}
            </span>
          </p>
          <p v-if="syncStatus?.last_success_at" class="mt-0.5 text-[11px] text-slate-500">
            Last success: {{ fmtDate(syncStatus.last_success_at) }}
          </p>
          <button
            type="button"
            class="mt-2 rounded-lg bg-slate-800 px-3 py-1.5 text-sm hover:bg-slate-700 disabled:opacity-50"
            :disabled="syncResyncBusy || !syncStatus?.configured"
            @click="forceResync"
          >
            {{ syncResyncBusy ? "Resyncing…" : "Force resync" }}
          </button>
        </template>
        <label class="mt-3 flex items-center gap-2 text-sm">
          <input v-model="settingsForm.audit_log_enabled" type="checkbox" />
          Connection audit log
        </label>
        <div class="mt-6 border-t border-slate-800 pt-4">
          <h3 class="text-sm font-medium text-white">Inventory backup</h3>
          <p class="mt-1 text-[11px] text-slate-500">
            Export includes folders, hosts, identities, remotes, snippets, tags, and known hosts. Secrets are written in plaintext.
          </p>
          <div class="mt-3 flex flex-wrap gap-2">
            <button type="button" class="rounded-lg bg-slate-800 px-3 py-1.5 text-sm hover:bg-slate-700" @click="downloadBackup">
              Download backup
            </button>
            <label class="cursor-pointer rounded-lg bg-slate-800 px-3 py-1.5 text-sm hover:bg-slate-700">
              Import file
              <input ref="importFile" type="file" accept="application/json" class="hidden" @change="onImportBackup" />
            </label>
          </div>
          <p v-if="backupErr" class="mt-2 text-sm text-red-400">{{ backupErr }}</p>
        </div>
        <div class="mt-6 border-t border-slate-800 pt-4">
          <h3 class="text-sm font-medium text-white">Change password</h3>
          <label for="app-62" class="mt-3 block text-xs uppercase text-slate-500">Current password</label>
          <input id="app-62" v-model="passwordForm.current" type="password" class="mt-1 w-full rounded border border-slate-700 bg-surface-overlay px-2 py-1.5 text-sm" autocomplete="current-password" />
          <label for="app-63" class="mt-3 block text-xs uppercase text-slate-500">New password</label>
          <input id="app-63" v-model="passwordForm.next" type="password" class="mt-1 w-full rounded border border-slate-700 bg-surface-overlay px-2 py-1.5 text-sm" autocomplete="new-password" />
          <label for="app-64" class="mt-3 block text-xs uppercase text-slate-500">Confirm new password</label>
          <input id="app-64" v-model="passwordForm.confirm" type="password" class="mt-1 w-full rounded border border-slate-700 bg-surface-overlay px-2 py-1.5 text-sm" autocomplete="new-password" />
          <p v-if="passwordErr" class="mt-2 text-sm text-red-400">{{ passwordErr }}</p>
          <button
            type="button"
            class="mt-3 rounded-lg bg-slate-800 px-3 py-1.5 text-sm hover:bg-slate-700"
            :disabled="passwordBusy"
            @click="submitPassword"
          >
            {{ passwordBusy ? "Updating…" : "Update password" }}
          </button>
        </div>
        </div>
        <div class="mt-4 shrink-0 border-t border-slate-800 pt-4">
          <p v-if="settingsErr" class="mb-3 text-sm text-red-400">{{ settingsErr }}</p>
          <div class="flex justify-end gap-2">
            <button type="button" class="rounded-lg px-4 py-2 text-sm text-slate-400 hover:bg-slate-800" @click="showSettings = false">Cancel</button>
            <button type="submit" :disabled="settingsBusy" class="rounded-lg bg-accent px-4 py-2 text-sm font-medium text-slate-950">
              {{ settingsBusy ? "Saving…" : "Save" }}
            </button>
          </div>
        </div>
      </form>
    </div>
  </div>
</template>

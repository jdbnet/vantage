<script setup lang="ts">
import { computed, onMounted, onUnmounted, ref } from "vue";
import { ChevronDown, Pencil, Plus, Trash2, Vault } from "@lucide/vue";
import { api, setSessionToken, type VaultInfo, type VaultState } from "@/api";
import { applyAccent } from "@/theme";

const props = defineProps<{
  hasOpenWork?: () => Promise<boolean>;
  releaseWork?: () => void;
}>();

const emit = defineEmits<{
  switched: [state: VaultState];
}>();

const vaults = ref<VaultInfo[]>([]);
const menuOpen = ref(false);
const err = ref("");
const busy = ref(false);
const root = ref<HTMLElement | null>(null);

const nameOpen = ref(false);
const nameMode = ref<"add" | "rename">("add");
const nameValue = ref("");

const removeOpen = ref(false);
const deleteOpen = ref(false);
const confirmOpen = ref(false);
let confirmResolve: ((ok: boolean) => void) | null = null;

const active = computed(() => vaults.value.find((v) => v.active) ?? null);
const canRemove = computed(() => vaults.value.length > 1);

function message(e: unknown): string {
  return e instanceof Error ? e.message : "Vault change failed";
}

async function load() {
  try {
    vaults.value = await api.listVaults();
  } catch (e) {
    vaults.value = [];
    err.value = message(e);
  }
}

function onDocClick(e: MouseEvent) {
  if (menuOpen.value && root.value && !root.value.contains(e.target as Node)) {
    menuOpen.value = false;
  }
}

onMounted(() => {
  document.addEventListener("click", onDocClick);
  void load();
});

onUnmounted(() => {
  document.removeEventListener("click", onDocClick);
  answerConfirm(false);
});

function askConfirm(): Promise<boolean> {
  confirmOpen.value = true;
  return new Promise((resolve) => {
    confirmResolve = resolve;
  });
}

function answerConfirm(ok: boolean) {
  confirmOpen.value = false;
  const resolve = confirmResolve;
  confirmResolve = null;
  resolve?.(ok);
}

async function ensureClosed(): Promise<boolean> {
  if (!props.hasOpenWork) return true;
  let openWork = false;
  try {
    openWork = await props.hasOpenWork();
  } catch {
    openWork = false;
  }
  if (openWork) {
    const ok = await askConfirm();
    if (!ok) return false;
  }
  props.releaseWork?.();
  return true;
}

function finish(state: VaultState) {
  vaults.value = state.vaults?.length ? state.vaults : vaults.value;
  if (!state.switched) return;
  applyAccent(state.accent_color);
  emit("switched", state);
}

async function switchTo(id: string) {
  if (busy.value) return;
  menuOpen.value = false;
  if (active.value?.id === id) return;
  if (!(await ensureClosed())) return;
  busy.value = true;
  err.value = "";
  try {
    setSessionToken(null);
    finish(await api.switchVault(id));
  } catch (e) {
    err.value = message(e);
    await load();
  } finally {
    busy.value = false;
  }
}

function startAdd() {
  err.value = "";
  nameMode.value = "add";
  nameValue.value = "";
  menuOpen.value = false;
  nameOpen.value = true;
}

function startRename() {
  if (!active.value) return;
  err.value = "";
  nameMode.value = "rename";
  nameValue.value = active.value.name;
  menuOpen.value = false;
  nameOpen.value = true;
}

function startRemove() {
  if (!canRemove.value || !active.value) return;
  err.value = "";
  deleteOpen.value = false;
  menuOpen.value = false;
  removeOpen.value = true;
}

async function submitName() {
  const name = nameValue.value.trim();
  if (!name || busy.value) return;
  if (nameMode.value === "rename") {
    if (!active.value) return;
    busy.value = true;
    err.value = "";
    try {
      const state = await api.renameVault(active.value.id, name);
      vaults.value = state.vaults?.length ? state.vaults : vaults.value;
      nameOpen.value = false;
    } catch (e) {
      err.value = message(e);
    } finally {
      busy.value = false;
    }
    return;
  }
  if (!(await ensureClosed())) return;
  busy.value = true;
  err.value = "";
  try {
    setSessionToken(null);
    finish(await api.createVault(name));
    nameOpen.value = false;
  } catch (e) {
    err.value = message(e);
  } finally {
    busy.value = false;
  }
}

async function unlist() {
  if (!active.value || busy.value || !canRemove.value) return;
  const switching = active.value.active;
  if (switching && !(await ensureClosed())) return;
  busy.value = true;
  err.value = "";
  try {
    if (switching) setSessionToken(null);
    finish(await api.removeVault(active.value.id, false));
    removeOpen.value = false;
  } catch (e) {
    err.value = message(e);
  } finally {
    busy.value = false;
  }
}

async function destroyFiles() {
  if (!active.value || busy.value || !canRemove.value) return;
  if (!(await ensureClosed())) return;
  busy.value = true;
  err.value = "";
  try {
    setSessionToken(null);
    finish(await api.removeVault(active.value.id, true));
    deleteOpen.value = false;
    removeOpen.value = false;
  } catch (e) {
    err.value = message(e);
  } finally {
    busy.value = false;
  }
}
</script>

<template>
  <div ref="root" class="relative">
    <button
      type="button"
      class="flex w-full items-center gap-2 rounded-md px-2 py-1.5 text-left text-sm text-slate-300 hover:bg-white/5"
      :aria-expanded="menuOpen"
      aria-haspopup="menu"
      @click.stop="menuOpen = !menuOpen"
    >
      <Vault class="h-4 w-4 shrink-0 text-slate-400" />
      <span class="min-w-0 flex-1 truncate">{{ active?.name || "Vault" }}</span>
      <ChevronDown class="h-4 w-4 shrink-0 text-slate-500" />
    </button>
    <div
      v-if="menuOpen"
      class="absolute bottom-full left-0 z-50 mb-2 w-full overflow-hidden rounded-md border border-slate-700 bg-surface-raised shadow-xl"
      role="menu"
    >
      <div class="max-h-64 overflow-y-auto p-1">
        <button
          v-for="v in vaults"
          :key="v.id"
          type="button"
          class="flex w-full items-center rounded-lg px-2 py-1.5 text-left text-sm"
          :class="v.active ? 'text-accent' : 'text-white hover:bg-slate-800'"
          role="menuitem"
          @click="switchTo(v.id)"
        >
          <span class="min-w-0 flex-1 truncate">{{ v.name }}</span>
        </button>
      </div>
      <div class="border-t border-white/10 p-1">
        <button
          type="button"
          class="flex w-full items-center gap-2 rounded-lg px-2 py-1.5 text-left text-sm text-slate-300 hover:bg-slate-800"
          @click="startAdd"
        >
          <Plus class="h-3.5 w-3.5" />
          Add vault
        </button>
        <button
          type="button"
          class="flex w-full items-center gap-2 rounded-lg px-2 py-1.5 text-left text-sm text-slate-300 hover:bg-slate-800 disabled:opacity-40"
          :disabled="!active"
          @click="startRename"
        >
          <Pencil class="h-3.5 w-3.5" />
          Rename
        </button>
        <button
          type="button"
          class="flex w-full items-center gap-2 rounded-lg px-2 py-1.5 text-left text-sm text-slate-300 hover:bg-slate-800 disabled:cursor-not-allowed disabled:opacity-40"
          :disabled="!canRemove"
          @click="startRemove"
        >
          <Trash2 class="h-3.5 w-3.5" />
          Remove
        </button>
      </div>
    </div>
    <p v-if="err && !nameOpen && !removeOpen" class="px-2 pt-1 text-xs text-red-400">{{ err }}</p>

    <Teleport to="body">
      <div
        v-if="nameOpen"
        class="vantage-modal fixed inset-0 z-[70] flex items-center justify-center bg-black/60 p-4"
        @click.self="nameOpen = false"
      >
        <form
          class="w-full max-w-sm rounded-xl border border-slate-800 bg-surface-raised p-6 shadow-xl"
          @submit.prevent="submitName"
        >
          <h2 class="text-lg font-semibold text-white">{{ nameMode === "add" ? "Add vault" : "Rename vault" }}</h2>
          <label for="vault-1" class="mt-4 block text-xs uppercase text-slate-500">Name</label>
          <input id="vault-1"
            v-model="nameValue"
            maxlength="64"
            required
            class="mt-1 w-full rounded border border-slate-700 bg-surface-overlay px-2 py-1.5 text-sm text-white outline-none focus:border-accent focus:ring-1 focus:ring-accent"
          />
          <p v-if="err" class="mt-2 text-sm text-red-400">{{ err }}</p>
          <div class="mt-4 flex justify-end gap-2">
            <button
              type="button"
              class="rounded-md px-3 py-1.5 text-sm text-slate-300 hover:bg-slate-800"
              @click="nameOpen = false"
            >
              Cancel
            </button>
            <button
              type="submit"
              class="rounded-md bg-accent px-3 py-1.5 text-sm font-medium text-slate-950 disabled:opacity-50"
              :disabled="busy"
            >
              {{ nameMode === "add" ? "Add" : "Rename" }}
            </button>
          </div>
        </form>
      </div>

      <div
        v-if="removeOpen"
        class="vantage-modal fixed inset-0 z-[70] flex items-center justify-center bg-black/60 p-4"
        @click.self="removeOpen = false"
      >
        <div class="w-full max-w-sm rounded-xl border border-slate-800 bg-surface-raised p-6 shadow-xl">
          <h2 class="text-lg font-semibold text-white">Remove {{ active?.name }}</h2>
          <p class="mt-2 text-sm text-slate-400">Remove this vault from the list. Its files stay on disk.</p>
          <p v-if="err" class="mt-2 text-sm text-red-400">{{ err }}</p>
          <div class="mt-4 flex flex-wrap justify-end gap-2">
            <button
              type="button"
              class="rounded-md px-3 py-1.5 text-sm text-slate-300 hover:bg-slate-800"
              @click="removeOpen = false"
            >
              Cancel
            </button>
            <button
              type="button"
              class="rounded-md px-3 py-1.5 text-sm text-red-300 hover:bg-slate-800"
              @click="deleteOpen = true"
            >
              Delete files
            </button>
            <button
              type="button"
              class="rounded-md bg-accent px-3 py-1.5 text-sm font-medium text-slate-950 disabled:opacity-50"
              :disabled="busy"
              @click="unlist"
            >
              Remove from list
            </button>
          </div>
        </div>
      </div>

      <div
        v-if="deleteOpen"
        class="vantage-modal fixed inset-0 z-[80] flex items-center justify-center bg-black/60 p-4"
      >
        <div class="w-full max-w-sm rounded-xl border border-slate-800 bg-surface-raised p-6 shadow-xl">
          <h2 class="text-lg font-semibold text-white">Delete files</h2>
          <p class="mt-2 text-sm text-slate-400">
            Delete {{ active?.name }}'s files from disk? This cannot be undone.
          </p>
          <div class="mt-4 flex justify-end gap-2">
            <button
              type="button"
              class="rounded-md px-3 py-1.5 text-sm text-slate-300 hover:bg-slate-800"
              @click="deleteOpen = false"
            >
              Cancel
            </button>
            <button
              type="button"
              class="rounded-md bg-red-500 px-3 py-1.5 text-sm font-medium text-white disabled:opacity-50"
              :disabled="busy"
              @click="destroyFiles"
            >
              Delete files
            </button>
          </div>
        </div>
      </div>

      <div
        v-if="confirmOpen"
        class="vantage-modal fixed inset-0 z-[90] flex items-center justify-center bg-black/60 p-4"
      >
        <div class="w-full max-w-sm rounded-xl border border-slate-800 bg-surface-raised p-6 shadow-xl">
          <h2 class="text-lg font-semibold text-white">Switch vault</h2>
          <p class="mt-2 text-sm text-slate-400">
            Switching vaults closes open sessions, file transfers, and file manager connections.
          </p>
          <div class="mt-4 flex justify-end gap-2">
            <button
              type="button"
              class="rounded-md px-3 py-1.5 text-sm text-slate-300 hover:bg-slate-800"
              @click="answerConfirm(false)"
            >
              Cancel
            </button>
            <button
              type="button"
              class="rounded-md bg-accent px-3 py-1.5 text-sm font-medium text-slate-950"
              @click="answerConfirm(true)"
            >
              Continue
            </button>
          </div>
        </div>
      </div>
    </Teleport>
  </div>
</template>

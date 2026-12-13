<template>
  <div class="card floating" id="permissions-modal">
    <div class="card-title">
      <h2>{{ t("prompts.permissions") }}</h2>
    </div>

    <div class="card-content">
      <p class="fb-perm-target">{{ targetLabel }}</p>

      <!-- Permissions section -->
      <div class="fb-perm-section">
        <div class="fb-perm-section-head">
          <label class="fb-perm-toggle">
            <input
              type="checkbox"
              v-model="applyMode"
              :disabled="!canModify || submitting"
            />
            <span>{{ t("prompts.changeMode") }}</span>
          </label>
          <span class="fb-perm-sym">{{ symbolicPreview }}</span>
        </div>

        <div class="fb-perm-octal-row">
          <label class="fb-perm-label" for="focus-prompt">{{
            t("prompts.octalMode")
          }}</label>
          <input
            id="focus-prompt"
            class="input input--block fb-perm-octal-input"
            type="text"
            v-model="octalInput"
            @input="onOctalInput"
            :disabled="!canModify || !applyMode || submitting"
            maxlength="5"
            placeholder="0644"
          />
        </div>

        <div
          class="fb-perm-grid"
          :class="{ 'fb-perm-grid--disabled': !canModify || !applyMode }"
        >
          <div class="fb-perm-grid-head"></div>
          <div class="fb-perm-grid-head">{{ t("prompts.read") }}</div>
          <div class="fb-perm-grid-head">{{ t("prompts.write") }}</div>
          <div class="fb-perm-grid-head">{{ t("prompts.execute") }}</div>

          <template v-for="row in roleRows" :key="row.key">
            <div class="fb-perm-role">{{ t(row.labelKey) }}</div>
            <label v-for="bit in row.bits" :key="bit" class="fb-perm-cell">
              <input
                type="checkbox"
                :checked="(modeBits & bit) !== 0"
                :disabled="!canModify || !applyMode || submitting"
                @change="toggleBit(bit)"
              />
            </label>
          </template>
        </div>
      </div>

      <!-- Owner / Group section -->
      <div class="fb-perm-section">
        <div class="fb-perm-section-head">
          <label class="fb-perm-toggle">
            <input
              type="checkbox"
              v-model="applyOwner"
              :disabled="!canAdmin || submitting"
            />
            <span>{{ t("prompts.changeOwner") }}</span>
          </label>
          <span v-if="!canAdmin" class="fb-perm-hint">{{
            t("prompts.chownAdminHint")
          }}</span>
        </div>

        <div class="fb-perm-owner-row">
          <div>
            <label class="fb-perm-label" for="perm-owner">{{
              t("prompts.owner")
            }}</label>
            <input
              id="perm-owner"
              class="input input--block"
              type="text"
              list="fb-os-users"
              v-model.trim="ownerInput"
              @input="onOwnerFieldInput"
              :disabled="!canAdmin || submitting"
              placeholder="www-data"
            />
          </div>
          <div>
            <label class="fb-perm-label" for="perm-group">{{
              t("prompts.group")
            }}</label>
            <input
              id="perm-group"
              class="input input--block"
              type="text"
              list="fb-os-groups"
              v-model.trim="groupInput"
              @input="onOwnerFieldInput"
              :disabled="!canAdmin || submitting"
              placeholder="www-data"
            />
          </div>
        </div>

        <datalist id="fb-os-users">
          <option v-for="u in osUsers" :key="u" :value="u" />
        </datalist>
        <datalist id="fb-os-groups">
          <option v-for="g in osGroups" :key="g" :value="g" />
        </datalist>

        <p
          v-if="canAdmin && chownCaps && !chownCaps.canChown"
          class="fb-perm-warning"
          :title="chownCaps.reason"
        >
          {{
            t("prompts.chownUnavailableHint", {
              uid: chownCaps.processUid,
              gid: chownCaps.processGid,
            })
          }}
        </p>
      </div>

      <label v-if="hasDirSelected" class="fb-perm-recursive">
        <input type="checkbox" v-model="recursive" :disabled="submitting" />
        <span>{{ t("prompts.recursive") }}</span>
      </label>
    </div>

    <div class="card-action">
      <button
        class="button button--flat button--grey"
        @click="layoutStore.closeHovers"
        :aria-label="t('buttons.cancel')"
        :title="t('buttons.cancel')"
        :disabled="submitting"
      >
        {{ t("buttons.cancel") }}
      </button>
      <button
        class="button button--flat"
        @click="submit"
        :aria-label="t('buttons.save')"
        :title="t('buttons.save')"
        :disabled="!canSubmit"
      >
        {{ t("buttons.save") }}
      </button>
    </div>
  </div>
</template>

<script setup lang="ts">
import { computed, inject, onActivated, onMounted, ref } from "vue";
import { useI18n } from "vue-i18n";
import { useAuthStore } from "@/stores/auth";
import { useFileStore } from "@/stores/file";
import { useLayoutStore } from "@/stores/layout";
import { files as api } from "@/api";
import type { ChownCapabilities } from "@/api/files";
import {
  formatOctalMode,
  formatSymbolicMode,
  parseModeBits,
} from "@/utils/permissions";

const roleRows = [
  { key: "owner", labelKey: "prompts.ownerRole", bits: [0o400, 0o200, 0o100] },
  { key: "group", labelKey: "prompts.groupRole", bits: [0o040, 0o020, 0o010] },
  {
    key: "others",
    labelKey: "prompts.othersRole",
    bits: [0o004, 0o002, 0o001],
  },
];

const $showError = inject<IToastError>("$showError")!;
const $showSuccess = inject<IToastSuccess>("$showSuccess")!;

const authStore = useAuthStore();
const fileStore = useFileStore();
const layoutStore = useLayoutStore();
const { t } = useI18n();

const canModify = computed(() => Boolean(authStore.user?.perm?.modify));
const canAdmin = computed(() => Boolean(authStore.user?.perm?.admin));

const targetItems = computed<ResourceBase[]>(() => {
  const req = fileStore.req;
  if (!req) return [];
  if (req.isDir) {
    if (fileStore.selected.length > 0) {
      return fileStore.selected
        .map((idx) => req.items[idx])
        .filter((item): item is ResourceItem => Boolean(item));
    }
    return req.path && req.path !== "/" ? [req] : [];
  }
  return [req];
});

const targetLabel = computed(() => {
  if (targetItems.value.length === 1) {
    return targetItems.value[0].name || targetItems.value[0].path;
  }
  return t("prompts.filesSelected", { count: targetItems.value.length });
});

const hasDirSelected = computed(() =>
  targetItems.value.some((item) => item.isDir)
);

const modeBits = ref(0o644);
const octalInput = ref("0644");
const ownerInput = ref("");
const groupInput = ref("");
const applyMode = ref(true);
const applyOwner = ref(false);
const recursive = ref(false);
const submitting = ref(false);
const osUsers = ref<string[]>([]);
const osGroups = ref<string[]>([]);
const chownCaps = ref<ChownCapabilities | null>(null);

const symbolicPreview = computed(() => formatSymbolicMode(modeBits.value));

const isModeValid = computed(() => parseModeBits(octalInput.value) !== null);

const canSubmit = computed(() => {
  if (submitting.value || targetItems.value.length === 0) return false;
  const wantsMode = canModify.value && applyMode.value;
  const wantsOwner =
    canAdmin.value &&
    applyOwner.value &&
    (ownerInput.value !== "" || groupInput.value !== "");
  if (!wantsMode && !wantsOwner) return false;
  if (wantsMode && !isModeValid.value) return false;
  return true;
});

const initForm = async () => {
  submitting.value = false;
  recursive.value = false;
  applyMode.value = canModify.value;
  applyOwner.value = false;

  const first = targetItems.value[0];
  if (first) {
    const initialMode = (first.mode ?? 0o644) & 0o7777;
    modeBits.value = initialMode;
    octalInput.value = formatOctalMode(initialMode);
    ownerInput.value =
      first.owner ?? (typeof first.uid === "number" ? String(first.uid) : "");
    groupInput.value =
      first.group ?? (typeof first.gid === "number" ? String(first.gid) : "");
  } else {
    modeBits.value = 0o644;
    octalInput.value = "0644";
    ownerInput.value = "";
    groupInput.value = "";
  }

  if (canAdmin.value) {
    try {
      const res = await api.owners();
      osUsers.value = res.users ?? [];
      osGroups.value = res.groups ?? [];
      chownCaps.value = res.capabilities ?? null;
    } catch {
      // Autocomplete list and capabilities are optional; manual entry always works.
    }
  }
};

onMounted(initForm);
onActivated(initForm);

const toggleBit = (bit: number) => {
  modeBits.value = modeBits.value ^ bit;
  octalInput.value = formatOctalMode(modeBits.value);
  applyMode.value = true;
};

const onOctalInput = () => {
  const parsed = parseModeBits(octalInput.value);
  if (parsed !== null) {
    modeBits.value = parsed;
    applyMode.value = true;
  }
};

const onOwnerFieldInput = () => {
  if (canAdmin.value) {
    applyOwner.value = true;
  }
};

const submit = async () => {
  if (!canSubmit.value) return;

  submitting.value = true;
  try {
    const paths = targetItems.value.map((item) => item.url);
    await api.updatePermissions({
      paths,
      mode: canModify.value && applyMode.value ? octalInput.value.trim() : "",
      owner: canAdmin.value && applyOwner.value ? ownerInput.value : "",
      group: canAdmin.value && applyOwner.value ? groupInput.value : "",
      recursive: hasDirSelected.value && recursive.value,
    });
    fileStore.reload = true;
    layoutStore.closeHovers();
    $showSuccess(t("prompts.permissionsUpdated"));
  } catch (err: any) {
    $showError(err);
  } finally {
    submitting.value = false;
  }
};
</script>

<style scoped>
.fb-perm-target {
  margin: 0 0 12px;
  font-weight: 600;
  word-break: break-all;
}

.fb-perm-section {
  padding: 10px 0;
  border-top: 1px solid var(--divider);
}

.fb-perm-section-head {
  display: flex;
  align-items: center;
  justify-content: space-between;
  gap: 8px;
  margin-bottom: 10px;
}

.fb-perm-toggle {
  display: inline-flex;
  align-items: center;
  gap: 8px;
  font-size: 13px;
  font-weight: 600;
  cursor: pointer;
}

.fb-perm-sym {
  font-family: var(--font-mono, monospace);
  font-size: 12.5px;
  color: var(--dim);
  background: var(--hover);
  padding: 2px 8px;
  border-radius: 6px;
}

.fb-perm-hint {
  font-size: 11.5px;
  color: var(--dim);
}

.fb-perm-octal-row {
  margin-bottom: 10px;
}

.fb-perm-octal-input {
  font-family: var(--font-mono, monospace);
  direction: ltr;
}

.fb-perm-label {
  display: block;
  font-size: 12px;
  font-weight: 500;
  color: var(--dim);
  margin-bottom: 4px;
}

.fb-perm-grid {
  display: grid;
  grid-template-columns: 1fr repeat(3, 60px);
  align-items: center;
  gap: 6px 4px;
  font-size: 13px;
}

.fb-perm-grid--disabled {
  opacity: 0.55;
}

.fb-perm-grid-head {
  text-align: center;
  font-size: 12px;
  color: var(--dim);
  font-weight: 500;
}

.fb-perm-role {
  font-weight: 500;
}

.fb-perm-cell {
  display: flex;
  justify-content: center;
  cursor: pointer;
}

.fb-perm-owner-row {
  display: grid;
  grid-template-columns: 1fr 1fr;
  gap: 10px;
}

.fb-perm-warning {
  margin: 8px 0 0;
  padding: 6px 8px;
  border-radius: 6px;
  font-size: 11.5px;
  line-height: 1.4;
  background: rgba(245, 158, 11, 0.12);
  color: var(--textPrimary);
  border: 1px solid rgba(245, 158, 11, 0.35);
}

.fb-perm-recursive {
  display: flex;
  align-items: center;
  gap: 8px;
  padding-top: 10px;
  border-top: 1px solid var(--divider);
  font-size: 13px;
  cursor: pointer;
}
</style>

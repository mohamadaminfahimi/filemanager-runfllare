<template>
  <div class="card floating" id="archive">
    <div class="card-title">
      <h2>{{ t("prompts.archive") }}</h2>
    </div>

    <div class="card-content">
      <p>{{ t("prompts.archiveMessage", selectedItems.length) }}</p>

      <div class="fb-archive-field">
        <label class="fb-archive-label" for="focus-prompt">{{
          t("prompts.archiveName")
        }}</label>
        <input
          id="focus-prompt"
          class="input input--block"
          type="text"
          v-model.trim="name"
          @keyup.enter="submit"
          :disabled="submitting"
          tabindex="1"
        />
      </div>

      <div class="fb-archive-field">
        <label class="fb-archive-label" for="archive-format">{{
          t("prompts.archiveFormat")
        }}</label>
        <select
          id="archive-format"
          class="input input--block input--select"
          v-model="format"
          :disabled="submitting"
          tabindex="2"
        >
          <option v-for="opt in formats" :key="opt.id" :value="opt.id">
            {{ opt.label }}
          </option>
        </select>
      </div>

      <label v-if="canOverwrite" class="fb-archive-check">
        <input type="checkbox" v-model="overwrite" :disabled="submitting" />
        <span>{{ t("prompts.archiveOverwrite") }}</span>
      </label>
    </div>

    <div class="card-action">
      <button
        class="button button--flat button--grey"
        @click="layoutStore.closeHovers"
        :aria-label="t('buttons.cancel')"
        :title="t('buttons.cancel')"
        :disabled="submitting"
        tabindex="4"
      >
        {{ t("buttons.cancel") }}
      </button>
      <button
        class="button button--flat"
        @click="submit"
        :aria-label="t('buttons.archive')"
        :title="t('buttons.archive')"
        :disabled="submitting || name === ''"
        tabindex="3"
      >
        {{ submitting ? t("buttons.archiving") : t("buttons.archive") }}
      </button>
    </div>
  </div>
</template>

<script setup lang="ts">
import { computed, inject, onActivated, onMounted, ref, watch } from "vue";
import { useRoute } from "vue-router";
import { useI18n } from "vue-i18n";
import { useAuthStore } from "@/stores/auth";
import { useFileStore } from "@/stores/file";
import { useLayoutStore } from "@/stores/layout";
import { useSourceStore } from "@/stores/source";
import { files as api } from "@/api";

const formats = [
  { id: "zip", ext: ".zip", label: ".zip" },
  { id: "tar", ext: ".tar", label: ".tar" },
  { id: "targz", ext: ".tar.gz", label: ".tar.gz" },
  { id: "tarbz2", ext: ".tar.bz2", label: ".tar.bz2" },
  { id: "tarxz", ext: ".tar.xz", label: ".tar.xz" },
  { id: "tarzst", ext: ".tar.zst", label: ".tar.zst" },
  { id: "tarlz4", ext: ".tar.lz4", label: ".tar.lz4" },
  { id: "tarsz", ext: ".tar.sz", label: ".tar.sz" },
  { id: "tarbr", ext: ".tar.br", label: ".tar.br" },
];

const $showError = inject<IToastError>("$showError")!;
const $showSuccess = inject<IToastSuccess>("$showSuccess")!;

const authStore = useAuthStore();
const fileStore = useFileStore();
const layoutStore = useLayoutStore();
const sourceStore = useSourceStore();
const route = useRoute();
const { t } = useI18n();

const name = ref("");
const format = ref("zip");
const overwrite = ref(false);
const submitting = ref(false);

const canOverwrite = computed(() => Boolean(authStore.user?.perm?.modify));

const selectedItems = computed(() => {
  const items = fileStore.req?.items;
  if (!items || fileStore.selected.length === 0) return [];
  return fileStore.selected
    .map((idx) => items[idx])
    .filter((item): item is ResourceItem => Boolean(item));
});

const extFor = (fmt: string) =>
  formats.find((f) => f.id === fmt)?.ext ?? ".zip";

const stripKnownExt = (val: string) => {
  const lower = val.toLowerCase();
  for (const f of formats) {
    if (lower.endsWith(f.ext)) {
      return val.slice(0, val.length - f.ext.length);
    }
  }
  return val;
};

const initForm = () => {
  format.value = "zip";
  overwrite.value = false;
  submitting.value = false;

  let base = "archive";
  if (selectedItems.value.length === 1) {
    base = selectedItems.value[0].name.replace(/\/+$/, "") || "archive";
  }
  name.value = `${base}${extFor(format.value)}`;
};

onMounted(initForm);
onActivated(initForm);

watch(format, (nextFmt) => {
  const stem = stripKnownExt(name.value) || "archive";
  name.value = `${stem}${extFor(nextFmt)}`;
});

const submit = async () => {
  if (submitting.value || name.value === "" || selectedItems.value.length === 0) {
    return;
  }

  submitting.value = true;
  try {
    const baseUrl = fileStore.req?.url || route.path;
    const paths = selectedItems.value.map((item) => item.url);
    const res = await api.archive(
      baseUrl,
      paths,
      name.value,
      format.value,
      overwrite.value
    );
    fileStore.preselect = res.path;
    sourceStore.bumpUsage();
    fileStore.reload = true;
    layoutStore.closeHovers();
    $showSuccess(t("prompts.archiveCreated", { name: res.name }));
  } catch (err: any) {
    $showError(err);
  } finally {
    submitting.value = false;
  }
};
</script>

<style scoped>
.fb-archive-field {
  margin-top: 12px;
}

.fb-archive-label {
  display: block;
  font-size: 12.5px;
  font-weight: 500;
  color: var(--dim);
  margin-bottom: 6px;
}

.fb-archive-check {
  display: flex;
  align-items: center;
  gap: 8px;
  margin-top: 12px;
  font-size: 13px;
  color: var(--text);
  cursor: pointer;
}
</style>

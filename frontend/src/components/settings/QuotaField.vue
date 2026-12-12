<template>
  <div class="fb-settings-field">
    <div class="fb-quota-label-row">
      <label class="fb-settings-field-label" :for="id">{{
        label || t("settings.storageQuota")
      }}</label>
      <span class="fb-quota-preview">{{ previewLabel }}</span>
    </div>
    <input
      class="input input--block"
      type="text"
      placeholder="0 (Unlimited)"
      v-model="inputText"
      @blur="syncInput"
      @change="syncInput"
      @keydown.enter="syncInput"
      :id="id"
    />
    <div class="fb-quota-presets">
      <button
        v-if="allowInherit"
        type="button"
        class="fb-quota-chip"
        :class="{ 'is-active': !quotaUnlimited && (modelValue ?? 0) === 0 }"
        @click="applyInherit"
      >
        {{ inheritChipLabel }}
      </button>
      <button
        type="button"
        class="fb-quota-chip"
        :class="{
          'is-active': allowInherit
            ? Boolean(quotaUnlimited)
            : (modelValue ?? 0) === 0,
        }"
        @click="applyUnlimited"
      >
        {{ t("sidebar.unlimited", "Unlimited") }}
      </button>
      <button
        v-for="preset in presets"
        :key="preset.value"
        type="button"
        class="fb-quota-chip"
        :class="{ 'is-active': !quotaUnlimited && (modelValue ?? 0) === preset.bytes }"
        @click="applyPreset(preset.bytes)"
      >
        {{ preset.label }}
      </button>
    </div>
    <p class="small" style="margin-top: 6px">
      {{ help || t("settings.storageQuotaHelp") }}
    </p>
  </div>
</template>

<script setup lang="ts">
import { computed, ref, watch } from "vue";
import { useI18n } from "vue-i18n";
import prettyBytes from "pretty-bytes";
import { formatByteSize, parseByteSize } from "@/utils/bytes";

const props = defineProps<{
  modelValue?: number;
  quotaUnlimited?: boolean;
  allowInherit?: boolean;
  inheritedBytes?: number;
  id: string;
  label?: string;
  help?: string;
}>();

const emit = defineEmits<{
  (e: "update:modelValue", value: number): void;
  (e: "update:quotaUnlimited", value: boolean): void;
}>();

const { t } = useI18n();

const presets = [
  { label: "500 MB", value: "500MB", bytes: 500 * 1024 ** 2 },
  { label: "1 GB", value: "1GB", bytes: 1024 ** 3 },
  { label: "5 GB", value: "5GB", bytes: 5 * 1024 ** 3 },
  { label: "10 GB", value: "10GB", bytes: 10 * 1024 ** 3 },
  { label: "50 GB", value: "50GB", bytes: 50 * 1024 ** 3 },
];

const text = ref(formatByteSize(props.modelValue ?? 0));

watch(
  () => props.modelValue,
  (next) => {
    const num = next ?? 0;
    if (parseByteSize(text.value, -1) !== num) {
      text.value = formatByteSize(num);
    }
  }
);

const inputText = computed({
  get: () => text.value,
  set: (val: string) => {
    text.value = val;
    const parsed = parseByteSize(val, -1);
    if (parsed >= 0) {
      emit("update:modelValue", parsed);
      if (parsed > 0 && props.quotaUnlimited) {
        emit("update:quotaUnlimited", false);
      }
    }
  },
});

const syncInput = () => {
  const parsed = parseByteSize(text.value, 0);
  emit("update:modelValue", parsed);
  if (parsed > 0 && props.quotaUnlimited) {
    emit("update:quotaUnlimited", false);
  }
  text.value = formatByteSize(parsed);
};

const applyInherit = () => {
  emit("update:quotaUnlimited", false);
  emit("update:modelValue", 0);
  text.value = "0";
};

const applyUnlimited = () => {
  emit("update:modelValue", 0);
  if (props.allowInherit) {
    emit("update:quotaUnlimited", true);
  }
  text.value = "0";
};

const applyPreset = (bytes: number) => {
  if (props.allowInherit) {
    emit("update:quotaUnlimited", false);
  }
  emit("update:modelValue", bytes);
  text.value = formatByteSize(bytes);
};

const inheritChipLabel = computed(() => {
  const inh = props.inheritedBytes ?? 0;
  if (inh > 0) {
    return `${t("settings.quotaDefault", "Default")} (${prettyBytes(inh, { binary: true })})`;
  }
  return t("settings.quotaDefault", "Default");
});

const previewLabel = computed(() => {
  if (props.allowInherit && props.quotaUnlimited) {
    return t("sidebar.unlimited", "Unlimited");
  }
  const bytes = props.modelValue ?? 0;
  if (bytes > 0) {
    return prettyBytes(bytes, { binary: true });
  }
  if (props.allowInherit && (props.inheritedBytes ?? 0) > 0) {
    return `${t("settings.quotaInherited", "Inherited")}: ${prettyBytes(props.inheritedBytes!, { binary: true })}`;
  }
  return t("sidebar.unlimited", "Unlimited");
});
</script>

<style scoped>
.fb-quota-label-row {
  display: flex;
  justify-content: space-between;
  align-items: center;
  gap: 8px;
}

.fb-quota-preview {
  font-size: 12px;
  font-weight: 600;
  color: var(--accent);
  font-variant-numeric: tabular-nums;
}

.fb-quota-presets {
  display: flex;
  flex-wrap: wrap;
  gap: 6px;
  margin-top: 8px;
}

.fb-quota-chip {
  padding: 4px 10px;
  border-radius: 999px;
  border: 1px solid var(--border);
  background: var(--surface);
  color: var(--dim);
  font-size: 12px;
  font-weight: 500;
  cursor: pointer;
  transition:
    background 0.12s,
    color 0.12s,
    border-color 0.12s;
}

.fb-quota-chip:hover {
  background: var(--hover);
  color: var(--text);
}

.fb-quota-chip.is-active {
  background: var(--accent);
  border-color: var(--accent);
  color: #fff;
}
</style>

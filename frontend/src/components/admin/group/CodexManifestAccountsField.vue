<template>
  <div class="border-t border-gray-200 pt-4 mt-4 dark:border-dark-400">
    <div class="mb-3 flex items-start justify-between gap-3">
      <div class="min-w-0 flex-1">
        <label class="text-sm font-medium text-gray-700 dark:text-gray-300">
          {{ t("admin.groups.codexModelsManifest.title") }}
        </label>
        <p class="mt-1 text-xs text-gray-500 dark:text-gray-400">
          {{ t("admin.groups.codexModelsManifest.hint") }}
        </p>
      </div>
      <button
        type="button"
        data-testid="codex-manifest-toggle"
        role="switch"
        :aria-checked="config.enabled"
        :class="[
          'relative inline-flex h-6 w-11 flex-shrink-0 items-center rounded-full transition-colors',
          config.enabled ? 'bg-primary-500' : 'bg-gray-300 dark:bg-dark-600',
        ]"
        :aria-label="t('admin.groups.codexModelsManifest.enable')"
        @click="emitUpdate({ enabled: !config.enabled })"
      >
        <span
          :class="[
            'inline-block h-4 w-4 transform rounded-full bg-white shadow transition-transform',
            config.enabled ? 'translate-x-6' : 'translate-x-1',
          ]"
        />
      </button>
    </div>

    <div v-if="config.enabled">
      <p class="mb-2 text-xs text-gray-500 dark:text-gray-400">
        {{ t("admin.groups.codexModelsManifest.enabledHint") }}
      </p>
      <label class="input-label">
        {{ t("admin.groups.codexModelsManifest.accounts") }}
      </label>

      <div
        v-if="config.account_ids.length > 0"
        class="mb-2 flex flex-wrap gap-1.5"
        data-testid="codex-manifest-selected-tags"
      >
        <span
          v-for="id in config.account_ids"
          :key="id"
          class="inline-flex max-w-full items-center gap-1 rounded-full bg-primary-100 px-2.5 py-1 text-xs font-medium text-primary-700 dark:bg-primary-900/30 dark:text-primary-300"
        >
          <span class="truncate" :title="accountLabel(id)">{{ accountLabel(id) }}</span>
          <button
            type="button"
            class="ml-0.5 text-primary-500 hover:text-primary-700 dark:hover:text-primary-200"
            :aria-label="`remove account ${id}`"
            @click="removeAccount(id)"
          >
            <Icon name="x" size="xs" />
          </button>
        </span>
      </div>

      <p v-if="config.account_ids.length >= 10" class="text-xs text-gray-500">{{ t("admin.groups.catalog.limit") }}</p>
      <div v-else class="relative" ref="searchContainerRef">
        <input
          v-model="searchKeyword"
          type="text"
          class="input text-sm"
          data-testid="codex-manifest-search"
          :placeholder="t('admin.groups.codexModelsManifest.searchPlaceholder')"
          :aria-label="t('admin.groups.codexModelsManifest.accounts')"
          :aria-busy="searching"
          @keydown.enter.prevent
          @input="searchAccounts"
          @focus="onSearchFocus"
        />
        <div
          v-if="showDropdown"
          class="absolute z-50 mt-1 max-h-48 w-full overflow-auto rounded-lg border bg-white shadow-lg dark:border-dark-600 dark:bg-dark-800"
          data-testid="codex-manifest-dropdown"
        >
          <p
            v-if="searching"
            role="status"
            class="flex items-center gap-2 px-3 py-2.5 text-sm text-gray-500 dark:text-gray-400"
          >
            <Icon name="refresh" size="sm" class="motion-safe:animate-spin" />
            {{ t("admin.groups.codexModelsManifest.searching") }}
          </p>
          <div v-else-if="searchFailed" class="flex items-center justify-between gap-2 px-3 py-2 text-sm">
            <span role="alert" class="text-red-600 dark:text-red-400">{{ t("admin.groups.codexModelsManifest.searchFailed") }}</span>
            <button type="button" class="btn btn-secondary btn-sm shrink-0" @click="searchAccounts">
              {{ t("admin.groups.catalog.reload") }}
            </button>
          </div>
          <p
            v-else-if="searchResults.length === 0"
            role="status"
            class="px-3 py-2 text-sm text-gray-500 dark:text-gray-400"
            data-testid="codex-manifest-search-empty"
          >
            {{ t("admin.groups.codexModelsManifest.searchEmpty") }}
          </p>
          <button
            v-for="account in searchResults"
            :key="account.id"
            type="button"
            class="w-full break-all px-3 py-2 text-left text-sm hover:bg-gray-100 dark:hover:bg-dark-700"
            :class="{ 'opacity-50': config.account_ids.includes(account.id) }"
            :disabled="config.account_ids.includes(account.id)"
            @click="selectAccount(account)"
          >
            <span>{{ account.name }}</span>
            <span class="ml-2 text-xs text-gray-400">#{{ account.id }}</span>
          </button>
        </div>
      </div>

      <div class="mt-3 flex items-start justify-between gap-3">
        <div class="min-w-0 flex-1">
          <label class="text-sm text-gray-700 dark:text-gray-300">
            {{ t("admin.groups.codexModelsManifest.fallback") }}
          </label>
          <p class="mt-1 text-xs text-gray-500 dark:text-gray-400">
            {{ t("admin.groups.codexModelsManifest.fallbackHint") }}
          </p>
        </div>
        <button
          type="button"
          data-testid="codex-manifest-fallback-toggle"
          role="switch"
          :aria-checked="config.fallback_to_scheduler"
          :class="[
            'relative inline-flex h-6 w-11 flex-shrink-0 items-center rounded-full transition-colors',
            config.fallback_to_scheduler ? 'bg-primary-500' : 'bg-gray-300 dark:bg-dark-600',
          ]"
          :aria-label="t('admin.groups.codexModelsManifest.fallback')"
          @click="emitUpdate({ fallback_to_scheduler: !config.fallback_to_scheduler })"
        >
          <span
            :class="[
              'inline-block h-4 w-4 transform rounded-full bg-white shadow transition-transform',
              config.fallback_to_scheduler ? 'translate-x-6' : 'translate-x-1',
            ]"
          />
        </button>
      </div>

      <p
        v-if="showValidationError"
        class="mt-2 text-xs text-red-600 dark:text-red-400"
        role="alert"
        data-testid="codex-manifest-validation-error"
      >
        {{ t("admin.groups.codexModelsManifest.selectAtLeastOne") }}
      </p>
    </div>
    <p v-else class="text-xs text-gray-500 dark:text-gray-400">
      {{ t("admin.groups.codexModelsManifest.disabledHint") }}
    </p>
    <label class="mt-3 flex items-start gap-3 border-t border-gray-200 pt-3 dark:border-dark-600">
      <input
        type="checkbox"
        class="mt-0.5 h-4 w-4 shrink-0 rounded border-gray-300 text-primary-600 focus:ring-primary-500 dark:border-dark-500 dark:bg-dark-700"
        :checked="config.keep_hidden_auto_modes"
        @change="emitUpdate({ keep_hidden_auto_modes: ($event.target as HTMLInputElement).checked })"
      />
      <span class="min-w-0">
        <span class="block text-sm font-medium text-gray-700 dark:text-gray-200">
          {{ t('admin.groups.codexModelsManifest.keepHiddenAutoModes') }}
        </span>
        <span class="mt-1 block text-xs text-gray-500 dark:text-gray-400">
          {{ t('admin.groups.codexModelsManifest.keepHiddenAutoModesHint') }}
        </span>
      </span>
    </label>
    <ModelCatalogPanel :key="groupId" :group-id="groupId" />
  </div>
</template>

<script setup lang="ts">
import { computed, onMounted, onUnmounted, ref, watch } from "vue";
import { useI18n } from "vue-i18n";
import ModelCatalogPanel from "./ModelCatalogPanel.vue";
import Icon from "@/components/icons/Icon.vue";
import { useKeyedDebouncedSearch } from "@/composables/useKeyedDebouncedSearch";
import { adminAPI } from "@/api/admin";
import type { CodexModelsManifestConfig } from "@/types";

interface SimpleAccount {
  id: number;
  name: string;
}

const props = defineProps<{
  groupId: number;
  modelValue: CodexModelsManifestConfig;
  accountNames?: Record<number, string>;
}>();

const emit = defineEmits<{
  (event: "update:modelValue", value: CodexModelsManifestConfig): void;
}>();

const { t } = useI18n();
const localNames = ref<Record<number, string>>({});
const config = computed(() => props.modelValue);
const emitUpdate = (patch: Partial<CodexModelsManifestConfig>) =>
  emit("update:modelValue", { ...props.modelValue, ...patch });
const accountLabel = (id: number) =>
  props.accountNames?.[id] ?? localNames.value[id] ?? `#${id}`;

const searchKeyword = ref("");
const searchResults = ref<SimpleAccount[]>([]);
const searching = ref(false);
const searchFailed = ref(false);
const showDropdown = ref(false);
const showValidationError = ref(false);
const searchContainerRef = ref<HTMLElement | null>(null);

const handleDocumentClick = (event: MouseEvent) => {
  const target = event.target as HTMLElement;
  if (searchContainerRef.value && !searchContainerRef.value.contains(target)) {
    showDropdown.value = false;
  }
};
onMounted(() => document.addEventListener("click", handleDocumentClick));
onUnmounted(() => document.removeEventListener("click", handleDocumentClick));

const searchRunner = useKeyedDebouncedSearch<SimpleAccount[]>({
  delay: 300,
  search: async (keyword, { signal }) => {
    const res = await adminAPI.accounts.list(
      1,
      20,
      { search: keyword, platform: "openai", group: String(props.groupId) },
      { signal },
    );
    return res.items.map((account) => ({ id: account.id, name: account.name }));
  },
  onSuccess: (_key, result) => {
    searching.value = false;
    searchResults.value = result;
  },
  onError: () => {
    searching.value = false;
    searchFailed.value = true;
    searchResults.value = [];
  },
});

const resetSearch = () => {
  searchRunner.clearAll();
  searching.value = false;
  searchFailed.value = false;
  searchResults.value = [];
  searchKeyword.value = "";
  showDropdown.value = false;
  showValidationError.value = false;
};
watch(() => props.groupId, () => {
  resetSearch();
  localNames.value = {};
});
watch(() => config.value.enabled, resetSearch);

const searchAccounts = () => {
  // Remove the previous keyword's selectable rows before the debounce starts.
  searchResults.value = [];
  searchFailed.value = false;
  searching.value = true;
  showDropdown.value = true;
  searchRunner.trigger("codex-manifest", searchKeyword.value);
};
const onSearchFocus = () => {
  showDropdown.value = true;
  if (searchResults.value.length === 0) searchAccounts();
};
const selectAccount = (account: SimpleAccount) => {
  if (props.modelValue.account_ids.length >= 10 || props.modelValue.account_ids.includes(account.id)) return;
  localNames.value[account.id] = account.name;
  emitUpdate({ account_ids: [...props.modelValue.account_ids, account.id] });
  resetSearch();
};
const removeAccount = (id: number) =>
  emitUpdate({ account_ids: props.modelValue.account_ids.filter((item) => item !== id) });
const validate = (): boolean => {
  const valid = !props.modelValue.enabled || props.modelValue.account_ids.length > 0;
  showValidationError.value = !valid;
  return valid;
};
const resetValidation = () => {
  showValidationError.value = false;
};
defineExpose({ validate, resetValidation });
</script>

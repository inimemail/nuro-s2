<template>
  <div class="rounded-lg border border-gray-200 bg-gray-50 p-3 dark:border-dark-600 dark:bg-dark-800">
    <!-- Collapsed summary header (clickable) -->
    <div
      class="flex cursor-pointer select-none items-center gap-2"
      @click="collapsed = !collapsed"
    >
      <Icon
        :name="collapsed ? 'chevronRight' : 'chevronDown'"
        size="sm"
        :stroke-width="2"
        class="flex-shrink-0 text-gray-400 transition-transform duration-200"
      />

      <!-- Summary: model tags + billing badge -->
      <div v-if="collapsed" class="flex min-w-0 flex-1 items-center gap-2 overflow-hidden">
        <!-- Compact model tags (show first 3) -->
        <div class="flex min-w-0 flex-1 flex-wrap items-center gap-1">
          <span
            v-for="(m, i) in entry.models.slice(0, 3)"
            :key="i"
            class="inline-flex shrink-0 rounded px-1.5 py-0.5 text-xs"
            :class="getPlatformTagClass(props.platform || '')"
          >
            {{ m }}
          </span>
          <span
            v-if="entry.models.length > 3"
            class="whitespace-nowrap text-xs text-gray-400"
          >
            +{{ entry.models.length - 3 }}
          </span>
          <span
            v-if="entry.models.length === 0"
            class="text-xs italic text-gray-400"
          >
            {{ t('admin.channels.form.noModels', '未添加模型') }}
          </span>
        </div>

        <!-- Billing mode badge -->
        <span
          class="flex-shrink-0 rounded-full bg-primary-100 px-2 py-0.5 text-xs font-medium text-primary-700 dark:bg-primary-900/30 dark:text-primary-300"
        >
          {{ billingModeLabel }}
        </span>
      </div>

      <!-- Expanded: show the label "Pricing Entry" or similar -->
      <div v-else class="flex-1 text-xs font-medium text-gray-500 dark:text-gray-400">
        {{ t('admin.channels.form.pricingEntry', '定价配置') }}
      </div>

      <!-- Remove button (always visible, stop propagation) -->
      <button
        type="button"
        @click.stop="emit('remove')"
        class="flex-shrink-0 rounded p-1 text-gray-400 hover:text-red-500"
        :title="t('common.delete')"
        :aria-label="t('common.delete')"
      >
        <Icon name="trash" size="sm" />
      </button>
    </div>

    <!-- Expandable content with transition -->
    <div
      class="collapsible-content"
      :class="{ 'collapsible-content--collapsed': collapsed }"
    >
      <div class="collapsible-inner">
        <!-- Header: Models + Billing Mode -->
        <div class="mt-3 flex flex-col gap-3 sm:flex-row sm:items-start sm:gap-2">
          <div class="min-w-0 flex-1">
            <label class="text-xs font-medium text-gray-500 dark:text-gray-400">
              {{ t('admin.channels.form.models', '模型列表') }} <span class="text-red-500">*</span>
            </label>
            <ModelTagInput
              :models="entry.models"
              :platform="props.platform"
              @update:models="onModelsUpdate($event)"
              :placeholder="t('admin.channels.form.modelsPlaceholder', '输入模型名后按回车添加，支持通配符 *')"
              class="mt-1"
            />
          </div>
          <div class="w-full sm:w-40 sm:flex-none">
            <label class="text-xs font-medium text-gray-500 dark:text-gray-400">
              {{ t('admin.channels.form.billingMode', '计费模式') }}
            </label>
            <Select
              :modelValue="entry.billing_mode"
              @update:modelValue="emit('update', { ...entry, billing_mode: $event as BillingMode, intervals: [] })"
              :options="billingModeOptions"
              class="mt-1"
            />
          </div>
        </div>

        <div class="mt-3 rounded-md border border-dashed border-gray-300 p-2 dark:border-dark-600">
          <div class="mb-2 flex items-center justify-between">
            <span class="text-xs font-medium text-gray-600 dark:text-gray-300">{{ t('admin.channels.form.timePricing') }}</span>
            <button type="button" class="text-xs text-primary-600 hover:text-primary-700" @click="toggleTimePricing">
              {{ entry.time_pricing ? t('admin.channels.form.timePricingDisable') : t('admin.channels.form.timePricingEnable') }}
            </button>
          </div>
          <div v-if="entry.time_pricing" class="space-y-2">
            <input :value="entry.time_pricing.timezone" class="input text-sm" :placeholder="t('admin.channels.form.timePricingTimezonePlaceholder')" @input="updateTimePricing({ timezone: ($event.target as HTMLInputElement).value })" />
            <div v-for="(period, index) in entry.time_pricing.periods" :key="index" class="grid grid-cols-2 items-center gap-2 sm:grid-cols-[minmax(0,1fr)_minmax(0,1fr)_minmax(6rem,0.8fr)_auto_auto]">
              <input :value="period.start_time" class="input text-sm" :placeholder="t('admin.channels.form.timePricingStartPlaceholder')" :aria-label="t('admin.channels.form.timePricingStartPlaceholder')" @input="updatePeriod(index, { start_time: ($event.target as HTMLInputElement).value })" />
              <input :value="period.end_time" class="input text-sm" :placeholder="t('admin.channels.form.timePricingEndPlaceholder')" :aria-label="t('admin.channels.form.timePricingEndPlaceholder')" @input="updatePeriod(index, { end_time: ($event.target as HTMLInputElement).value })" />
              <input :value="period.multiplier" type="number" min="0.01" step="0.01" class="input text-sm" :placeholder="t('admin.channels.form.timePricingMultiplierPlaceholder')" :aria-label="t('admin.channels.form.timePricingMultiplierPlaceholder')" @input="updatePeriod(index, { multiplier: Number(($event.target as HTMLInputElement).value) })" />
              <label class="col-span-2 inline-flex min-h-9 cursor-pointer items-center gap-2 whitespace-nowrap text-xs text-gray-500 dark:text-gray-400 sm:col-span-1">
                <input :checked="period.weekdays_only === true" type="checkbox" class="h-4 w-4 rounded border-gray-300 text-primary-600 focus:ring-primary-500" @change="updatePeriod(index, { weekdays_only: ($event.target as HTMLInputElement).checked })" />
                {{ t('admin.channels.form.weekdaysOnly', '仅工作日') }}
              </label>
              <button type="button" class="justify-self-end rounded p-2 text-gray-400 hover:bg-red-50 hover:text-red-500 dark:hover:bg-red-500/10" :title="t('common.delete')" :aria-label="t('common.delete')" @click="removePeriod(index)"><Icon name="trash" size="sm" /></button>
            </div>
            <p v-if="timePricingError" class="text-xs text-red-500" role="alert">{{ timePricingError }}</p>
            <button type="button" class="text-xs text-primary-600 hover:text-primary-700" @click="addPeriod">+ {{ t('admin.channels.form.timePricingAddPeriod') }}</button>
          </div>

          <div class="mt-3 grid grid-cols-1 gap-2 sm:max-w-lg sm:grid-cols-2">
            <label class="rounded border border-gray-200 bg-white p-2 dark:border-dark-600 dark:bg-dark-700">
              <span class="flex items-center justify-between gap-2 text-xs font-medium text-gray-600 dark:text-gray-300">
                {{ t('admin.channels.form.fastMultiplier', 'Fast 倍率') }}
                <span class="text-gray-400">×</span>
              </span>
              <input :value="entry.fast_multiplier" @input="emitField('fast_multiplier', ($event.target as HTMLInputElement).value)" type="number" step="any" min="0.000001" class="input mt-1 text-sm" :placeholder="t('admin.channels.form.multiplierPlaceholder', '未设置')" />
            </label>
            <label class="rounded border border-gray-200 bg-white p-2 dark:border-dark-600 dark:bg-dark-700">
              <span class="flex items-center justify-between gap-2 text-xs font-medium text-gray-600 dark:text-gray-300">
                {{ t('admin.channels.form.flexMultiplier', 'Flex 倍率') }}
                <span class="text-gray-400">×</span>
              </span>
              <input :value="entry.flex_multiplier" @input="emitField('flex_multiplier', ($event.target as HTMLInputElement).value)" type="number" step="any" min="0.000001" class="input mt-1 text-sm" :placeholder="t('admin.channels.form.multiplierPlaceholder', '未设置')" />
            </label>
          </div>
        </div>

        <!-- Token mode -->
        <div v-if="entry.billing_mode === 'token'">
          <!-- Default prices (fallback when no interval matches) -->
          <label class="mt-3 block text-xs font-medium text-gray-500 dark:text-gray-400">
            {{ t('admin.channels.form.defaultPrices', '默认价格（未命中区间时使用）') }}
            <span class="ml-1 font-normal text-gray-400">$/MTok</span>
          </label>
          <div class="mt-1 grid grid-cols-2 gap-2 sm:grid-cols-4 xl:grid-cols-7">
            <div>
              <label class="text-xs text-gray-400">{{ t('admin.channels.form.inputPrice', '输入') }}</label>
              <input :value="entry.input_price" @input="emitField('input_price', ($event.target as HTMLInputElement).value)"
                type="number" step="any" min="0" class="input mt-0.5 text-sm" :placeholder="t('admin.channels.form.pricePlaceholder', '默认')" />
            </div>
            <div>
              <label class="text-xs text-gray-400">{{ t('admin.channels.form.outputPrice', '输出') }}</label>
              <input :value="entry.output_price" @input="emitField('output_price', ($event.target as HTMLInputElement).value)"
                type="number" step="any" min="0" class="input mt-0.5 text-sm" :placeholder="t('admin.channels.form.pricePlaceholder', '默认')" />
            </div>
            <div>
              <label class="text-xs text-gray-400">{{ t('admin.channels.form.cacheWritePrice', '缓存写入') }}</label>
              <input :value="entry.cache_write_price" @input="emitField('cache_write_price', ($event.target as HTMLInputElement).value)"
                type="number" step="any" min="0" class="input mt-0.5 text-sm" :placeholder="t('admin.channels.form.pricePlaceholder', '默认')" />
            </div>
            <div>
              <label class="text-xs text-gray-400">{{ t('admin.channels.form.cacheWrite1hPrice', '1h 缓存写入') }}</label>
              <input :value="entry.cache_write_1h_price" @input="emitField('cache_write_1h_price', ($event.target as HTMLInputElement).value)"
                type="number" step="any" min="0" class="input mt-0.5 text-sm" :placeholder="t('admin.channels.form.cacheWrite1hPricePlaceholder', '沿用缓存写入价')" />
            </div>
            <div>
              <label class="text-xs text-gray-400">{{ t('admin.channels.form.cacheReadPrice', '缓存读取') }}</label>
              <input :value="entry.cache_read_price" @input="emitField('cache_read_price', ($event.target as HTMLInputElement).value)"
                type="number" step="any" min="0" class="input mt-0.5 text-sm" :placeholder="t('admin.channels.form.pricePlaceholder', '默认')" />
            </div>
            <div>
              <label class="text-xs text-gray-400">{{ t('admin.channels.form.imageInputPrice', '图片输入') }}</label>
              <input :value="entry.image_input_price" @input="emitField('image_input_price', ($event.target as HTMLInputElement).value)"
                type="number" step="any" min="0" class="input mt-0.5 text-sm" :placeholder="t('admin.channels.form.pricePlaceholder', '默认')" />
            </div>
            <div>
              <label class="text-xs text-gray-400">{{ t('admin.channels.form.imageTokenPrice', '图片输出') }}</label>
              <input :value="entry.image_output_price" @input="emitField('image_output_price', ($event.target as HTMLInputElement).value)"
                type="number" step="any" min="0" class="input mt-0.5 text-sm" :placeholder="t('admin.channels.form.pricePlaceholder', '默认')" />
            </div>
          </div>

          <label v-if="props.platform === 'gemini'" class="mt-3 block rounded-xl border border-teal-200 bg-teal-50/50 p-3 dark:border-teal-900 dark:bg-teal-950/20">
            <span class="text-xs font-medium text-teal-800 dark:text-teal-300">{{ t('geminiCache.storagePrice') }} <span class="font-normal">($/MTok/h)</span></span>
            <input :value="entry.cache_storage_cost_per_token_per_hour" type="number" step="any" min="0" class="input mt-2 max-w-xs text-sm" :aria-label="t('geminiCache.storagePrice')" :placeholder="t('admin.channels.form.pricePlaceholder', '默认')" @input="emitField('cache_storage_cost_per_token_per_hour', ($event.target as HTMLInputElement).value)" />
            <span class="mt-2 block text-xs leading-5 text-teal-700 dark:text-teal-400">{{ t('geminiCache.storagePriceHint') }}</span>
          </label>

          <!-- Token intervals -->
          <div v-if="!props.hideTokenIntervals" class="mt-3">
            <div class="flex items-center justify-between">
              <label class="text-xs font-medium text-gray-500 dark:text-gray-400">
                {{ t('admin.channels.form.intervals', '上下文区间定价（可选）') }}
                <span class="ml-1 font-normal text-gray-400">(min, max]</span>
              </label>
              <button type="button" @click="addInterval" class="text-xs text-primary-600 hover:text-primary-700">
                + {{ t('admin.channels.form.addInterval', '添加区间') }}
              </button>
            </div>
            <div v-if="entry.intervals && entry.intervals.length > 0" class="mt-2 space-y-2">
              <IntervalRow
                v-for="(iv, idx) in entry.intervals"
                :key="idx"
                :interval="iv"
                :mode="entry.billing_mode"
                :enable-multipliers="true"
                @update="updateInterval(idx, $event)"
                @remove="removeInterval(idx)"
              />
            </div>
          </div>
        </div>

        <!-- Per-request mode -->
        <div v-else-if="entry.billing_mode === 'per_request'">
          <!-- Default per-request price -->
          <label class="mt-3 block text-xs font-medium text-gray-500 dark:text-gray-400">
            {{ t('admin.channels.form.defaultPerRequestPrice', '默认单次价格（未命中层级时使用）') }}
            <span class="ml-1 font-normal text-gray-400">$</span>
          </label>
          <div class="mt-1 w-48">
            <input :value="entry.per_request_price" @input="emitField('per_request_price', ($event.target as HTMLInputElement).value)"
              type="number" step="any" min="0" class="input text-sm" :placeholder="t('admin.channels.form.pricePlaceholder', '默认')" />
          </div>

          <!-- Tiers -->
          <div class="mt-3 flex items-center justify-between">
            <label class="text-xs font-medium text-gray-500 dark:text-gray-400">
              {{ t('admin.channels.form.requestTiers', '按次计费层级') }}
            </label>
            <button type="button" @click="addInterval" class="text-xs text-primary-600 hover:text-primary-700">
              + {{ t('admin.channels.form.addTier', '添加层级') }}
            </button>
          </div>
          <div v-if="entry.intervals && entry.intervals.length > 0" class="mt-2 space-y-2">
            <IntervalRow
              v-for="(iv, idx) in entry.intervals"
              :key="idx"
              :interval="iv"
              :mode="entry.billing_mode"
              :enable-multipliers="true"
              @update="updateInterval(idx, $event)"
              @remove="removeInterval(idx)"
            />
          </div>
          <div v-else class="mt-2 rounded border border-dashed border-gray-300 p-3 text-center text-xs text-gray-400 dark:border-dark-500">
            {{ t('admin.channels.form.noTiersYet', '暂无层级，点击添加配置按次计费价格') }}
          </div>
        </div>

        <!-- Image/video mode -->
        <div v-else-if="entry.billing_mode === 'image' || entry.billing_mode === 'video'">
          <!-- Default image price (per-request, same as per_request mode) -->
          <label class="mt-3 block text-xs font-medium text-gray-500 dark:text-gray-400">
            {{ entry.billing_mode === 'video'
              ? t('admin.groups.modelPricing.defaultVideoPrice')
              : t('admin.channels.form.defaultImagePrice', '默认图片价格（未命中层级时使用）') }}
            <span class="ml-1 font-normal text-gray-400">{{ entry.billing_mode === 'video' ? '$/s' : '$' }}</span>
          </label>
          <div class="mt-1 w-48">
            <input :value="entry.per_request_price" @input="emitField('per_request_price', ($event.target as HTMLInputElement).value)"
              type="number" step="any" min="0" class="input text-sm" :placeholder="t('admin.channels.form.pricePlaceholder', '默认')" />
          </div>

          <!-- Image tiers -->
          <div class="mt-3 flex items-center justify-between">
            <label class="text-xs font-medium text-gray-500 dark:text-gray-400">
              {{ entry.billing_mode === 'video'
                ? t('admin.groups.modelPricing.videoTiers')
                : t('admin.channels.form.imageTiers', '图片计费层级（按次）') }}
            </label>
            <button type="button" @click="addImageTier" class="text-xs text-primary-600 hover:text-primary-700">
              + {{ t('admin.channels.form.addTier', '添加层级') }}
            </button>
          </div>
          <div v-if="entry.intervals && entry.intervals.length > 0" class="mt-2 space-y-2">
            <IntervalRow
              v-for="(iv, idx) in entry.intervals"
              :key="idx"
              :interval="iv"
              :mode="entry.billing_mode"
              :enable-multipliers="true"
              @update="updateInterval(idx, $event)"
              @remove="removeInterval(idx)"
            />
          </div>
        </div>
      </div>
    </div>
  </div>
</template>

<script setup lang="ts">
import { ref, computed, onUnmounted, toRaw } from 'vue'
import { useI18n } from 'vue-i18n'
import Select from '@/components/common/Select.vue'
import Icon from '@/components/icons/Icon.vue'
import IntervalRow from './IntervalRow.vue'
import ModelTagInput from './ModelTagInput.vue'
import type { PricingFormEntry, IntervalFormEntry } from './types'
import { perTokenToMTok, getPlatformTagClass, validateChannelTimePricing } from './types'
import type { BillingMode } from '@/api/admin/channels'
import channelsAPI from '@/api/admin/channels'

const { t } = useI18n()

const props = defineProps<{
  entry: PricingFormEntry
  platform?: string
  hideTokenIntervals?: boolean
  allowVideoMode?: boolean
}>()

const emit = defineEmits<{
  update: [entry: PricingFormEntry]
  remove: []
}>()

// Collapse state: entries with existing models default to collapsed
const collapsed = ref(props.entry.models.length > 0)

const billingModeOptions = computed(() => [
  { value: 'token', label: 'Token' },
  { value: 'per_request', label: t('admin.channels.billingMode.perRequest', '按次') },
  { value: 'image', label: t('admin.channels.billingMode.image', '图片（按次）') },
  ...(props.allowVideoMode
    ? [{ value: 'video', label: t('admin.groups.modelPricing.videoPerSecond') }]
    : [])
])

const billingModeLabel = computed(() => {
  const opt = billingModeOptions.value.find(o => o.value === props.entry.billing_mode)
  return opt ? opt.label : props.entry.billing_mode
})

const timePricingError = computed(() => validateChannelTimePricing(props.entry.time_pricing))

function emitField(field: keyof PricingFormEntry, value: string) {
  emit('update', { ...props.entry, [field]: value === '' ? null : value })
}

function toggleTimePricing() {
  emit('update', { ...props.entry, time_pricing: props.entry.time_pricing ? null : { timezone: 'Asia/Shanghai', periods: [] } })
}

function updateTimePricing(patch: Partial<NonNullable<PricingFormEntry['time_pricing']>>) {
  emit('update', { ...props.entry, time_pricing: { ...(props.entry.time_pricing || { timezone: 'Asia/Shanghai', periods: [] }), ...patch } })
}

function updatePeriod(index: number, patch: Partial<NonNullable<PricingFormEntry['time_pricing']>['periods'][number]>) {
  const current = props.entry.time_pricing
  if (!current) return
  const periods = current.periods.map((period, i) => i === index ? { ...period, ...patch } : period)
  updateTimePricing({ periods })
}

function addPeriod() {
  const current = props.entry.time_pricing
  if (!current) return
  updateTimePricing({ periods: [...current.periods, { start_time: '09:00', end_time: '17:00', multiplier: 1, weekdays_only: false }] })
}

function removePeriod(index: number) {
  const current = props.entry.time_pricing
  if (!current) return
  updateTimePricing({ periods: current.periods.filter((_, i) => i !== index) })
}

function addInterval() {
  const intervals = [...(props.entry.intervals || [])]
  intervals.push({
    min_tokens: 0, max_tokens: null, tier_label: '',
    input_price: null, output_price: null, cache_write_price: null, cache_write_1h_price: null,
    cache_read_price: null, input_multiplier: null, output_multiplier: null,
    cache_write_multiplier: null, cache_read_multiplier: null, per_request_price: null,
    sort_order: intervals.length
  })
  emit('update', { ...props.entry, intervals })
}

function addImageTier() {
  const intervals = [...(props.entry.intervals || [])]
  const labels = props.entry.billing_mode === 'video'
    ? ['480p', '720p', '1080p']
    : ['1K', '2K', '4K', '8K', 'HD']
  intervals.push({
    min_tokens: 0, max_tokens: null, tier_label: labels[intervals.length] || '',
    input_price: null, output_price: null, cache_write_price: null, cache_write_1h_price: null,
    cache_read_price: null, input_multiplier: null, output_multiplier: null,
    cache_write_multiplier: null, cache_read_multiplier: null, per_request_price: null,
    sort_order: intervals.length
  })
  emit('update', { ...props.entry, intervals })
}

function updateInterval(idx: number, updated: IntervalFormEntry) {
  const intervals = [...(props.entry.intervals || [])]
  intervals[idx] = updated
  emit('update', { ...props.entry, intervals })
}

function removeInterval(idx: number) {
  const intervals = [...(props.entry.intervals || [])]
  intervals.splice(idx, 1)
  emit('update', { ...props.entry, intervals })
}

async function onModelsUpdate(newModels: string[]) {
  const request = ++pricingRequest
  const oldModels = props.entry.models
  const submittedEntry = { ...props.entry, models: newModels }
  const platform = props.platform
  emit('update', submittedEntry)

  // 只在新增模型且当前无价格时自动填充
  const addedModels = newModels.filter(m => !oldModels.includes(m))
  if (oldModels.length !== 0 || newModels.length !== 1 || addedModels.length !== 1) return

  // 检查是否所有价格字段都为空
  const e = props.entry
  if (!hasEmptyPrices(e)) return
  const initialShape = JSON.stringify({ ...e, models: newModels })

  // 查询第一个新增模型的默认价格
  try {
    const result = await channelsAPI.getModelDefaultPricing(addedModels[0])
    if (request === pricingRequest && toRaw(props.entry) === submittedEntry && props.platform === platform &&
        JSON.stringify(props.entry) === initialShape && hasEmptyPrices(props.entry) && result.found) {
      emit('update', {
        ...props.entry,
        models: newModels,
        input_price: perTokenToMTok(result.input_price ?? null),
        output_price: perTokenToMTok(result.output_price ?? null),
        cache_write_price: perTokenToMTok(result.cache_write_price ?? null),
        cache_write_1h_price: perTokenToMTok(result.cache_write_1h_price ?? null),
        cache_read_price: perTokenToMTok(result.cache_read_price ?? null),
        image_input_price: perTokenToMTok(result.image_input_price ?? null),
        image_output_price: perTokenToMTok(result.image_output_price ?? null),
      })
    }
  } catch {
    // 查询失败不影响用户操作
  }
}

let pricingRequest = 0
onUnmounted(() => { pricingRequest++ })

function hasEmptyPrices(entry: PricingFormEntry): boolean {
  return entry.billing_mode === 'token' && entry.input_price == null && entry.output_price == null &&
    entry.cache_write_price == null && entry.cache_write_1h_price == null && entry.cache_read_price == null &&
    entry.image_input_price == null && entry.image_output_price == null && entry.per_request_price == null &&
    entry.fast_multiplier == null && entry.flex_multiplier == null && entry.max_reasoning_effort_multiplier == null &&
    !entry.time_pricing && !entry.intervals?.length
}
</script>

<style scoped>
.collapsible-content {
  display: grid;
  grid-template-rows: 1fr;
  transition: grid-template-rows 0.25s ease;
}

.collapsible-content--collapsed {
  grid-template-rows: 0fr;
}

.collapsible-inner {
  overflow: hidden;
}
</style>

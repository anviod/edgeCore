<template>
  <!-- 方案 A：标准下拉框（大选项量时启用搜索 + 虚拟滚动） -->
  <a-select
    v-if="mode === 'dropdown'"
    :model-value="modelValue"
    :options="dropdownOptions"
    :placeholder="placeholder"
    :size="size === 'small' ? 'small' : 'medium'"
    :disabled="disabled"
    :allow-search="searchable"
    :filter-option="filterOption"
    :virtual-list-props="virtualListProps"
    :trigger-props="{ autoFitPopupMinWidth: true }"
    class="los-select"
    @update:model-value="onSelect"
  />

  <!-- 方案 B：弹窗全量展示 -->
  <button
    v-else
    type="button"
    class="los-trigger"
    :class="[`los-trigger--${size}`, { 'los-trigger--disabled': disabled }]"
    role="combobox"
    aria-haspopup="listbox"
    :aria-expanded="open"
    :aria-controls="listboxId"
    :aria-label="ariaLabel || title || placeholder"
    :disabled="disabled"
    @click="openPicker"
    @keydown.enter.prevent="openPicker"
    @keydown.space.prevent="openPicker"
    @keydown.down.prevent="openPicker"
  >
    <span class="los-trigger__value" :class="{ 'is-placeholder': !selectedLabel }">
      {{ selectedLabel || placeholder }}
    </span>
    <svg class="los-trigger__arrow" viewBox="0 0 24 24" width="14" height="14" aria-hidden="true">
      <path d="M6 9l6 6 6-6" fill="none" stroke="currentColor" stroke-width="2" stroke-linecap="round" stroke-linejoin="round" />
    </svg>
  </button>

  <Teleport to="body">
    <div v-if="open" class="los-overlay" @mousedown.self="closePicker">
      <div
        class="los-panel"
        role="dialog"
        aria-modal="true"
        :aria-label="title || placeholder"
        @keydown="onPanelKeydown"
      >
        <div class="los-panel__head">
          <span class="los-panel__title">{{ title || placeholder }}</span>
          <button type="button" class="los-panel__close" aria-label="关闭" @click="closePicker">
            <svg viewBox="0 0 24 24" width="16" height="16" aria-hidden="true">
              <path d="M6 6l12 12M18 6L6 18" fill="none" stroke="currentColor" stroke-width="2" stroke-linecap="round" />
            </svg>
          </button>
        </div>

        <div class="los-panel__search">
          <svg class="los-search-icon" viewBox="0 0 24 24" width="15" height="15" aria-hidden="true">
            <circle cx="11" cy="11" r="7" fill="none" stroke="currentColor" stroke-width="2" />
            <path d="M20 20l-3.5-3.5" stroke="currentColor" stroke-width="2" stroke-linecap="round" />
          </svg>
          <input
            ref="searchRef"
            v-model="query"
            class="los-search-input"
            type="text"
            role="combobox"
            aria-autocomplete="list"
            :aria-expanded="open"
            :aria-controls="listboxId"
            :aria-activedescendant="activeDescId"
            :placeholder="searchPlaceholder"
            @input="onQueryInput"
          />
          <button
            v-if="query"
            type="button"
            class="los-search-clear"
            aria-label="清空检索"
            @click="clearQuery"
          >×</button>
        </div>

        <div :id="listboxId" class="los-list" role="listbox" :aria-label="title || placeholder">
          <template v-for="(group, gi) in filteredGroups" :key="group.label || `g${gi}`">
            <div v-if="group.label" class="los-group-label" role="presentation">{{ group.label }}</div>
            <div
              v-for="opt in group.options"
              :id="optionId(opt.value)"
              :key="opt.value"
              class="los-option"
              :class="{
                'is-active': flatIndex(opt.value) === activeIndex,
                'is-selected': opt.value === modelValue
              }"
              role="option"
              :aria-selected="opt.value === modelValue"
              @mouseenter="activeIndex = flatIndex(opt.value)"
              @click="choose(opt)"
            >
              <span class="los-option__label">{{ opt.label }}</span>
              <svg
                v-if="opt.value === modelValue"
                class="los-option__check"
                viewBox="0 0 24 24"
                width="14"
                height="14"
                aria-hidden="true"
              >
                <path d="M4 12l5 5L20 6" fill="none" stroke="currentColor" stroke-width="2.4" stroke-linecap="round" stroke-linejoin="round" />
              </svg>
            </div>
          </template>
          <div v-if="flatOptions.length === 0" class="los-empty">无匹配选项</div>
        </div>

        <div class="los-panel__foot">
          <span>{{ flatOptions.length }} 个选项</span>
          <span class="los-kbd-hint">↑ ↓ 移动 · Enter 选择 · Esc 关闭</span>
        </div>
      </div>
    </div>
  </Teleport>
</template>

<script setup>
import { computed, nextTick, onUnmounted, ref, watch } from 'vue'
import {
  buildDropdownOptions,
  filterGroups,
  flattenGroups,
  indexOfValue,
  matchOption,
  normalizeOptionGroups
} from '@/utils/largeOptionSelect'

const props = defineProps({
  modelValue: { type: [String, Number], default: undefined },
  options: { type: Array, default: () => [] },
  // dropdown：标准下拉；dialog：弹窗全量展示
  mode: { type: String, default: 'dropdown' },
  placeholder: { type: String, default: '请选择' },
  title: { type: String, default: '' },
  ariaLabel: { type: String, default: '' },
  searchPlaceholder: { type: String, default: '输入关键字检索…' },
  size: { type: String, default: 'medium' },
  disabled: { type: Boolean, default: false },
  searchable: { type: Boolean, default: true }
})

const emit = defineEmits(['update:modelValue', 'change'])

const uid = Math.random().toString(36).slice(2, 9)
const listboxId = `los-listbox-${uid}`
const optionId = (value) => `los-opt-${uid}-${String(value ?? '').replace(/[^a-zA-Z0-9_-]/g, '_')}`

const open = ref(false)
const query = ref('')
const activeIndex = ref(0)
const searchRef = ref(null)

const groups = computed(() => normalizeOptionGroups(props.options))
const totalCount = computed(() => flattenGroups(groups.value).length)

const selectedLabel = computed(() => {
  const hit = flattenGroups(groups.value).find(o => o.value === props.modelValue)
  return hit ? hit.label : ''
})

// ===== 方案 A：下拉 =====
const dropdownOptions = computed(() => buildDropdownOptions(groups.value))
// 仅在选项较多时启用虚拟滚动，避免小列表出现异常留白
const virtualListProps = computed(() => (totalCount.value > 20 ? { height: 280 } : undefined))
const filterOption = (input, option) => matchOption({ label: option.label, value: option.value, group: option.group }, input)

const onSelect = (value) => {
  emit('update:modelValue', value)
  emit('change', value)
}

// ===== 方案 B：弹窗 =====
const filteredGroups = computed(() => filterGroups(groups.value, query.value))
const flatOptions = computed(() => flattenGroups(filteredGroups.value))
const activeDescId = computed(() => {
  const opt = flatOptions.value[activeIndex.value]
  return opt ? optionId(opt.value) : undefined
})

const flatIndex = (value) => indexOfValue(flatOptions.value, value)

const scrollActiveIntoView = () => {
  const id = activeDescId.value
  if (!id) return
  nextTick(() => {
    const el = document.getElementById(id)
    if (el && typeof el.scrollIntoView === 'function') {
      el.scrollIntoView({ block: 'nearest' })
    }
  })
}

let prevBodyOverflow = ''

const openPicker = () => {
  if (props.disabled) return
  open.value = true
  query.value = ''
  const idx = indexOfValue(flattenGroups(groups.value), props.modelValue)
  activeIndex.value = idx >= 0 ? idx : 0
  prevBodyOverflow = document.body.style.overflow
  document.body.style.overflow = 'hidden'
  nextTick(() => {
    searchRef.value && searchRef.value.focus()
    scrollActiveIntoView()
  })
}

const closePicker = () => {
  if (!open.value) return
  open.value = false
  document.body.style.overflow = prevBodyOverflow
}

const choose = (opt) => {
  emit('update:modelValue', opt.value)
  emit('change', opt.value)
  closePicker()
}

const clearQuery = () => {
  query.value = ''
  activeIndex.value = 0
  searchRef.value && searchRef.value.focus()
}

const onQueryInput = () => {
  activeIndex.value = 0
}

const moveActive = (delta) => {
  const len = flatOptions.value.length
  if (!len) return
  activeIndex.value = (activeIndex.value + delta + len) % len
  scrollActiveIntoView()
}

const onPanelKeydown = (e) => {
  switch (e.key) {
    case 'Escape':
      e.preventDefault()
      closePicker()
      break
    case 'ArrowDown':
      e.preventDefault()
      moveActive(1)
      break
    case 'ArrowUp':
      e.preventDefault()
      moveActive(-1)
      break
    case 'Home':
      e.preventDefault()
      activeIndex.value = 0
      scrollActiveIntoView()
      break
    case 'End':
      e.preventDefault()
      activeIndex.value = Math.max(0, flatOptions.value.length - 1)
      scrollActiveIntoView()
      break
    case 'Enter': {
      e.preventDefault()
      const opt = flatOptions.value[activeIndex.value]
      if (opt) choose(opt)
      break
    }
    case 'Tab':
      // 弹窗内保持焦点，避免脱离模态上下文
      e.preventDefault()
      searchRef.value && searchRef.value.focus()
      break
    default:
      break
  }
}

// 检索结果变化后校正高亮下标
watch(flatOptions, (list) => {
  if (activeIndex.value > list.length - 1) {
    activeIndex.value = Math.max(0, list.length - 1)
  }
})

const onWindowKeydown = (e) => {
  if (open.value && e.key === 'Escape') closePicker()
}
if (typeof window !== 'undefined') {
  window.addEventListener('keydown', onWindowKeydown)
}
onUnmounted(() => {
  window.removeEventListener('keydown', onWindowKeydown)
  if (open.value) document.body.style.overflow = prevBodyOverflow
})
</script>

<style scoped>
.los-select {
  width: 100%;
}

/* ===== 方案 B 触发器 ===== */
.los-trigger {
  display: flex;
  align-items: center;
  justify-content: space-between;
  gap: 8px;
  width: 100%;
  min-height: 32px;
  padding: 0 11px;
  border: 1px solid var(--color-border-2);
  border-radius: 4px;
  background: var(--color-bg-2);
  color: var(--text-1);
  font-size: 14px;
  cursor: pointer;
  transition: border-color 0.2s, box-shadow 0.2s;
  text-align: left;
}

.los-trigger--small {
  min-height: 28px;
  padding: 0 9px;
  font-size: 13px;
}

.los-trigger:hover {
  border-color: var(--color-border-3);
  background: var(--color-fill-1);
}

.los-trigger:focus-visible {
  outline: none;
  border-color: rgb(var(--primary-6));
  box-shadow: 0 0 0 2px rgba(var(--primary-6), 0.15);
}

.los-trigger--disabled {
  cursor: not-allowed;
  background: var(--color-fill-2);
  color: var(--text-3);
}

.los-trigger__value {
  flex: 1;
  min-width: 0;
  overflow: hidden;
  text-overflow: ellipsis;
  white-space: nowrap;
}

.los-trigger__value.is-placeholder {
  color: var(--text-3);
}

.los-trigger__arrow {
  flex-shrink: 0;
  color: var(--text-3);
}

/* ===== 浮层 ===== */
.los-overlay {
  position: fixed;
  inset: 0;
  z-index: 3000;
  display: flex;
  align-items: center;
  justify-content: center;
  padding: 24px;
  background: rgba(0, 0, 0, 0.35);
  animation: los-fade 0.15s ease-out;
}

.los-panel {
  display: flex;
  flex-direction: column;
  width: min(560px, 100%);
  max-height: min(640px, 90vh);
  background: var(--color-bg-2);
  border-radius: 8px;
  box-shadow: 0 12px 40px rgba(0, 0, 0, 0.18);
  overflow: hidden;
  animation: los-pop 0.18s cubic-bezier(0.2, 0.9, 0.3, 1.1);
}

.los-panel__head {
  display: flex;
  align-items: center;
  justify-content: space-between;
  padding: 14px 16px 10px;
}

.los-panel__title {
  font-size: 15px;
  font-weight: 600;
  color: var(--text-1);
}

.los-panel__close {
  display: flex;
  align-items: center;
  justify-content: center;
  width: 26px;
  height: 26px;
  border: none;
  border-radius: 4px;
  background: transparent;
  color: var(--text-3);
  cursor: pointer;
}

.los-panel__close:hover {
  background: var(--color-fill-2);
  color: var(--text-1);
}

.los-panel__search {
  position: relative;
  display: flex;
  align-items: center;
  margin: 0 16px 10px;
}

.los-search-icon {
  position: absolute;
  left: 10px;
  color: var(--text-3);
  pointer-events: none;
}

.los-search-input {
  width: 100%;
  height: 34px;
  padding: 0 30px 0 32px;
  border: 1px solid var(--color-border-2);
  border-radius: 4px;
  background: var(--color-fill-1);
  color: var(--text-1);
  font-size: 13px;
  outline: none;
  transition: border-color 0.2s, background 0.2s;
}

.los-search-input:focus {
  border-color: rgb(var(--primary-6));
  background: var(--color-bg-2);
}

.los-search-clear {
  position: absolute;
  right: 8px;
  width: 18px;
  height: 18px;
  border: none;
  border-radius: 50%;
  background: var(--color-fill-3);
  color: var(--text-2);
  font-size: 12px;
  line-height: 1;
  cursor: pointer;
}

.los-list {
  flex: 1;
  min-height: 0;
  padding: 4px 8px 8px;
  overflow-y: auto;
  overscroll-behavior: contain;
}

.los-group-label {
  position: sticky;
  top: 0;
  z-index: 1;
  padding: 8px 8px 4px;
  font-size: 11px;
  font-weight: 500;
  color: var(--text-3);
  background: var(--color-bg-2);
}

.los-option {
  display: flex;
  align-items: center;
  justify-content: space-between;
  gap: 8px;
  min-height: 36px;
  padding: 6px 10px;
  border-radius: 4px;
  font-size: 13px;
  color: var(--text-1);
  cursor: pointer;
  transition: background 0.12s;
}

.los-option__label {
  overflow: hidden;
  text-overflow: ellipsis;
  white-space: nowrap;
}

.los-option.is-active {
  background: var(--color-fill-2);
}

.los-option.is-selected {
  color: rgb(var(--primary-6));
  font-weight: 500;
}

.los-option.is-selected .los-option__check {
  color: rgb(var(--primary-6));
}

.los-option__check {
  flex-shrink: 0;
}

.los-empty {
  padding: 32px 16px;
  text-align: center;
  font-size: 13px;
  color: var(--text-3);
}

.los-panel__foot {
  display: flex;
  align-items: center;
  justify-content: space-between;
  gap: 12px;
  padding: 8px 16px;
  border-top: 1px solid var(--color-border-2);
  font-size: 11px;
  color: var(--text-3);
}

.los-kbd-hint {
  white-space: nowrap;
}

@keyframes los-fade {
  from { opacity: 0; }
  to { opacity: 1; }
}

@keyframes los-pop {
  from { opacity: 0; transform: translateY(8px) scale(0.98); }
  to { opacity: 1; transform: translateY(0) scale(1); }
}

/* 移动端：底部面板更易触达 */
@media (max-width: 640px) {
  .los-overlay {
    align-items: flex-end;
    padding: 0;
  }

  .los-panel {
    width: 100%;
    max-height: 86vh;
    border-radius: 12px 12px 0 0;
  }

  .los-option {
    min-height: 44px;
  }

  .los-kbd-hint {
    display: none;
  }
}

@media (prefers-reduced-motion: reduce) {
  .los-overlay,
  .los-panel {
    animation: none;
  }
}
</style>

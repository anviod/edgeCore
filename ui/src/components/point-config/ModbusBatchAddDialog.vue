<template>
  <a-modal
    v-model:visible="localVisible"
    title="批量创建寄存器区块"
    :width="920"
    :ok-loading="submitting"
    ok-text="创建"
    :ok-button-props="{ disabled: !canSubmit }"
    @ok="handleSubmit"
    @cancel="localVisible = false"
  >
    <p class="modal-desc">
      按地址区间批量生成 Modbus 寄存器点位，支持四种类型混合配置。解析宽度以「数据格式」为准。
    </p>

    <div class="batch-register-block">
      <!-- Toolbar -->
      <div class="batch-toolbar">
        <a-button type="primary" size="small" @click="addSection">
          <template #icon><icon-plus /></template>
          添加区段
        </a-button>
        <a-button size="small" @click="clearAll">
          <template #icon><icon-eraser /></template>
          清空
        </a-button>
        <div class="mode-switch" role="radiogroup" aria-label="数据格式选择器交互方式">
          <button
            type="button"
            role="radio"
            :aria-checked="selectorMode === 'dropdown'"
            :class="['mode-switch__btn', { 'is-active': selectorMode === 'dropdown' }]"
            @click="selectorMode = 'dropdown'"
          >下拉</button>
          <button
            type="button"
            role="radio"
            :aria-checked="selectorMode === 'dialog'"
            :class="['mode-switch__btn', { 'is-active': selectorMode === 'dialog' }]"
            @click="selectorMode = 'dialog'"
          >弹窗</button>
        </div>
        <div class="batch-toolbar__spacer" />
        <span v-if="!canSubmit && issueCount > 0" class="batch-chip batch-chip--error">
          {{ issueCount }} 项待修正
        </span>
        <span class="batch-chip">
          共 <strong>{{ totalPoints }}</strong> 点
        </span>
      </div>

      <!-- Section list -->
      <div v-if="sections.length === 0" class="batch-empty">
        点击「添加区段」开始配置
      </div>
      <div v-else class="batch-sect-list">
        <div
          v-for="(sec, idx) in sections"
          :key="sec.uid"
          :class="['batch-sect-card', `batch-sect-card--${sec.register_type}`, { 'batch-sect-card--error': secHasError(sec) }]"
        >
          <div class="batch-sect-head">
            <span class="batch-sect-title">
              区段 {{ idx + 1 }}
              <span class="batch-sect-sub">{{ shortTypeLabel(sec.register_type) }}</span>
            </span>
            <div class="batch-sect-actions">
              <a-button type="text" size="mini" @click="duplicateSection(idx)">复制</a-button>
              <a-button type="text" size="mini" status="danger" @click="removeSection(idx)">删除</a-button>
            </div>
          </div>

          <div class="batch-sect-grid">
            <div class="batch-sect-field" style="grid-column: span 2">
              <label title="寄存器类型">寄存器类型</label>
              <a-select
                v-model="sec.register_type"
                :options="registerTypeOptions"
                size="small"
                @change="onSectionTypeChange(sec)"
              />
            </div>
            <div class="batch-sect-field" style="grid-column: span 2">
              <label title="PDU 偏移地址（0 起）">起始地址</label>
              <a-input-number
                v-model="sec.start"
                :min="0"
                :max="65535"
                size="small"
                @change="validateSection(sec)"
              />
            </div>
            <div class="batch-sect-field" style="grid-column: span 2">
              <label title="点位数量，按数据格式宽度步进放置">数量</label>
              <a-input-number
                v-model="sec.count"
                :min="1"
                :max="500"
                size="small"
                @change="validateSection(sec)"
              />
            </div>
            <div class="batch-sect-field" style="grid-column: span 2">
              <label title="修改末端地址会自动反推数量">末端地址</label>
              <a-input-number
                :model-value="endAddrOf(sec)"
                :min="sec.start"
                :max="65535"
                size="small"
                @change="(v) => onEndChange(sec, v)"
              />
            </div>

            <div class="batch-sect-field" style="grid-column: span 4">
              <label title="用于和底层设备协议对接：解析类型 + 字节序">数据格式（设备协议对接）</label>
              <LargeOptionSelect
                v-model="sec.format_id"
                :mode="selectorMode"
                :options="formatOptionsFor(sec.register_type)"
                size="small"
                placeholder="选择解析类型 / 字节序"
                title="选择数据格式"
                search-placeholder="搜索预设，如 float、ABCD"
                @change="onFormatChange(sec)"
              />
            </div>
            <div class="batch-sect-field" style="grid-column: span 2">
              <label title="页面显示 / 存储 / 北向的类型，不影响底层解析宽度">数据类型（显示/存储/北向）</label>
              <a-select
                v-model="sec.datatype"
                :options="datatypeOptionsFor(sec.register_type)"
                size="small"
                :disabled="isBitType(sec.register_type)"
                @change="validateSection(sec)"
              />
            </div>
            <div class="batch-sect-field" style="grid-column: span 2">
              <label title="只读 / 读写权限">读写</label>
              <a-select
                v-model="sec.readwrite"
                :options="readwriteOptions"
                size="small"
              />
            </div>

            <div class="batch-sect-field" style="grid-column: span 4">
              <label title="留空则使用默认名称（如 HR 100）">名称前缀</label>
              <a-input
                v-model="sec.name_prefix"
                size="small"
                placeholder="留空自动生成，如 AI"
              />
            </div>
            <div class="batch-sect-field" style="grid-column: span 2">
              <label title="工程值单位，可留空">单位</label>
              <a-input
                v-model="sec.unit"
                size="small"
                placeholder="可选，如 V"
              />
            </div>
            <div class="batch-sect-field batch-sect-field--meta" style="grid-column: span 2">
              <label>地址提示</label>
              <div class="meta-value">PLC {{ formatPlcAddr(sec.register_type, sec.start) }}</div>
            </div>
          </div>

          <div v-if="secHasError(sec)" class="batch-sect-error">
            <icon-exclamation-circle />
            <span>{{ sec.error || sectionOverlapErrors[sec.uid] }}</span>
          </div>
          <div v-else class="batch-sect-hint">
            <span class="hint-item">{{ formatPresetHint(sec) }}</span>
            <span class="hint-sep">·</span>
            <span>{{ sec.count }} 点</span>
            <span class="hint-sep">·</span>
            <span>步进 {{ widthOf(sec.datatype, sec.register_type, sec.format_id) }}</span>
            <span class="hint-sep">·</span>
            <span>{{ Number(sec.start) || 0 }}–{{ endAddrOf(sec) }}</span>
          </div>
        </div>
      </div>

      <!-- Preview -->
      <div v-if="expandedAll.length > 0" class="batch-preview">
        <div class="batch-preview-head">
          <span>添加前预览</span>
          <span class="batch-preview-meta">
            <span v-if="conflictIds.size > 0" class="batch-preview-conflict">
              {{ conflictIds.size }} 个地址/ID 冲突
            </span>
            <span v-else class="batch-preview-ok">全部就绪</span>
          </span>
        </div>
        <div class="batch-preview-table-wrap">
          <a-table
            :data="expandedAll"
            :columns="previewColumns"
            :pagination="false"
            size="small"
            row-key="id"
            :row-class="previewRowClass"
            :bordered="{ cell: false }"
          >
            <template #type="{ record }">
              <span class="type-tag" :class="`type-tag--${record.register_type}`">
                {{ shortTypeLabel(record.register_type) }}
              </span>
            </template>
            <template #format="{ record }">
              <span class="fmt-cell" :title="record.format">{{ record.format || '—' }}</span>
            </template>
            <template #status="{ record }">
              <span v-if="conflictIds.has(record.id)" class="status-badge status-badge--error">已存在</span>
              <span v-else class="status-badge status-badge--ok">就绪</span>
            </template>
          </a-table>
        </div>
      </div>
    </div>
  </a-modal>
</template>

<script setup>
import { ref, computed, watch } from 'vue'
import { Message } from '@arco-design/web-vue'
import {
  IconPlus,
  IconEraser,
  IconExclamationCircle
} from '@arco-design/web-vue/es/icon'
import request from '@/utils/request'
import { channelDeviceApiPath } from '@/utils/deviceRoute'
import LargeOptionSelect from '@/components/common/LargeOptionSelect.vue'
import {
  useModbusBatchSections,
  registerTypeOptions,
  readwriteOptions,
  datatypeOptionsFor,
  formatOptionsFor,
  isBitType,
  widthOf,
  registerTypeLabel,
  formatPlcAddr,
  findFormatPreset
} from '@/composables/useModbusBatchSections'

const props = defineProps({
  visible: { type: Boolean, default: false },
  channelId: { type: String, required: true },
  deviceId: { type: String, required: true },
  existingPoints: { type: Array, default: () => [] },
  deviceInfo: { type: Object, default: null }
})

const emit = defineEmits(['update:visible', 'added', 'closed'])

const localVisible = computed({
  get: () => props.visible,
  set: (v) => emit('update:visible', v)
})

const {
  sections,
  addSection,
  removeSection,
  duplicateSection,
  clearAll,
  onSectionTypeChange,
  onFormatChange,
  validateSection,
  validateAll,
  sectionOverlapErrors,
  expandedAll,
  conflictIds,
  canSubmit,
  totalPoints
} = useModbusBatchSections({
  existingPoints: computed(() => props.existingPoints),
  deviceInfo: computed(() => props.deviceInfo)
})

const submitting = ref(false)

// 数据格式选择器交互方案：dropdown 标准下拉 / dialog 弹窗全量检索
const SELECTOR_MODE_KEY = 'edgecore.modbus.batch.selectorMode'
const selectorMode = ref('dropdown')
try {
  const saved = localStorage.getItem(SELECTOR_MODE_KEY)
  if (saved === 'dropdown' || saved === 'dialog') selectorMode.value = saved
} catch (e) {
  // 忽略隐私模式下的存储异常
}
watch(selectorMode, (v) => {
  try {
    localStorage.setItem(SELECTOR_MODE_KEY, v)
  } catch (e) {
    // 忽略
  }
})

const SHORT_TYPE = { coil: '线圈', discrete: '离散输入', input: '输入寄存器', holding: '保持寄存器' }
const shortTypeLabel = (key) => SHORT_TYPE[key] || registerTypeLabel(key)

const secHasError = (sec) => !!(sec.error || sectionOverlapErrors.value[sec.uid])

const issueCount = computed(() => {
  let n = 0
  for (const sec of sections) {
    if (secHasError(sec)) n++
  }
  return n + conflictIds.value.size
})

const formatPresetHint = (sec) => {
  const preset = findFormatPreset(sec.format_id)
  if (!preset) return '未选择数据格式'
  return `${preset.bytes} 字节 / ${Math.max(1, preset.bytes / 2)} 寄存器`
}

const endAddrOf = (sec) => {
  const w = widthOf(sec.datatype, sec.register_type, sec.format_id)
  return (Number(sec.start) || 0) + (Number(sec.count) || 0) * w - 1
}

const onEndChange = (sec, v) => {
  const w = widthOf(sec.datatype, sec.register_type, sec.format_id)
  const start = Number(sec.start) || 0
  const end = Number(v) || 0
  sec.count = end < start ? 1 : Math.floor((end - start) / w) + 1
  validateSection(sec)
}

const previewColumns = [
  { title: '寄存器类型', slotName: 'type', width: 100 },
  { title: 'ID', dataIndex: 'id', width: 92, ellipsis: true, tooltip: true },
  { title: '名称', dataIndex: 'name', width: 110, ellipsis: true, tooltip: true },
  { title: '地址', dataIndex: 'address', width: 68 },
  { title: '数据格式', slotName: 'format', width: 150 },
  { title: '数据类型', dataIndex: 'datatype', width: 88 },
  { title: '读写', dataIndex: 'readwrite', width: 68 },
  { title: '状态', slotName: 'status', width: 84 }
]

const previewRowClass = (record) => (conflictIds.value.has(record.id) ? 'preview-row--error' : '')

const handleSubmit = async () => {
  const err = validateAll()
  if (err) {
    Message.error(err)
    return
  }
  if (conflictIds.value.size > 0) {
    Message.error(`存在 ${conflictIds.value.size} 个 ID 冲突`)
    return
  }
  submitting.value = true
  try {
    const points = expandedAll.value.filter(p => !conflictIds.value.has(p.id))
    const url = channelDeviceApiPath(props.channelId, props.deviceId, 'points')
    await request.post(url, points)
    Message.success(`成功创建 ${points.length} 个点位`)
    emit('added', { ids: points.map(p => p.id), count: points.length })
    clearAll()
    localVisible.value = false
  } catch (e) {
    Message.error(`创建失败: ${e.message}`)
  } finally {
    submitting.value = false
  }
}

watch(() => props.visible, (v) => {
  if (v && sections.length === 0) {
    addSection()
  }
})
</script>

<style scoped>
.modal-desc {
  margin: 0 0 16px;
  font-size: 13px;
  color: var(--text-2);
  line-height: 1.6;
  white-space: nowrap;
  overflow: hidden;
  text-overflow: ellipsis;
}

.batch-register-block {
  display: flex;
  flex-direction: column;
  gap: 16px;
}

/* ===== Toolbar ===== */
.batch-toolbar {
  display: flex;
  align-items: center;
  gap: 8px;
}

.batch-toolbar__spacer {
  flex: 1;
}

.batch-chip {
  display: inline-flex;
  align-items: center;
  gap: 4px;
  padding: 3px 10px;
  border-radius: 999px;
  font-size: 12px;
  background: var(--color-fill-2);
  color: var(--text-2);
  white-space: nowrap;
}

.batch-chip strong {
  color: rgb(var(--primary-6));
  font-weight: 600;
}

.batch-chip--error {
  background: rgba(245, 63, 63, 0.1);
  color: rgb(var(--danger-6));
}

/* 极简分段切换 */
.mode-switch {
  display: inline-flex;
  height: 24px;
  border: 1px solid var(--color-border-2);
  border-radius: 4px;
  overflow: hidden;
}

.mode-switch__btn {
  padding: 0 10px;
  border: none;
  background: transparent;
  color: var(--text-3);
  font-size: 12px;
  line-height: 1;
  white-space: nowrap;
  cursor: pointer;
  transition: background 0.15s, color 0.15s;
}

.mode-switch__btn + .mode-switch__btn {
  border-left: 1px solid var(--color-border-2);
}

.mode-switch__btn:hover {
  color: var(--text-1);
}

.mode-switch__btn.is-active {
  background: var(--color-primary-light-1);
  color: rgb(var(--primary-6));
  font-weight: 500;
}

/* ===== Empty ===== */
.batch-empty {
  padding: 44px 16px;
  text-align: center;
  color: var(--text-3);
  font-size: 13px;
  background: var(--color-fill-1);
  border: 1px dashed var(--color-border-2);
  border-radius: 8px;
}

/* ===== Section card ===== */
.batch-sect-list {
  display: flex;
  flex-direction: column;
  gap: 12px;
}

.batch-sect-card {
  position: relative;
  padding: 14px 16px 14px 18px;
  background: var(--color-fill-1);
  border: 1px solid var(--color-border-2);
  border-radius: 8px;
  transition: border-color 0.2s, box-shadow 0.2s;
  overflow: hidden;
}

.batch-sect-card::before {
  content: '';
  position: absolute;
  left: 0;
  top: 0;
  bottom: 0;
  width: 3px;
  background: var(--sect-color, var(--color-border-2));
}

.batch-sect-card:hover {
  border-color: var(--color-border-3);
}

.batch-sect-card--coil { --sect-color: #00b42a; }
.batch-sect-card--discrete { --sect-color: #165dff; }
.batch-sect-card--input { --sect-color: #ff7d00; }
.batch-sect-card--holding { --sect-color: #722ed1; }

.batch-sect-card--error {
  border-color: rgb(var(--danger-6));
}

.batch-sect-card--error::before {
  background: rgb(var(--danger-6));
}

.batch-sect-head {
  display: flex;
  justify-content: space-between;
  align-items: center;
  margin-bottom: 14px;
}

.batch-sect-title {
  display: flex;
  align-items: center;
  gap: 8px;
  font-size: 13px;
  font-weight: 600;
  color: var(--text-1);
}

.batch-sect-sub {
  padding: 1px 8px;
  border-radius: 10px;
  font-size: 11px;
  font-weight: 400;
  color: var(--text-3);
  background: var(--color-fill-2);
}

.batch-sect-actions {
  display: flex;
  gap: 2px;
}

/* ===== Grid ===== */
.batch-sect-grid {
  display: grid;
  grid-template-columns: repeat(8, minmax(0, 1fr));
  gap: 12px 14px;
}

.batch-sect-field {
  display: flex;
  flex-direction: column;
  gap: 5px;
  min-width: 0;
}

.batch-sect-field label {
  font-size: 12px;
  color: var(--text-2);
  white-space: nowrap;
  overflow: hidden;
  text-overflow: ellipsis;
  line-height: 16px;
}

.batch-sect-field--meta .meta-value {
  height: 24px;
  display: flex;
  align-items: center;
  padding: 0 10px;
  border-radius: 4px;
  font-size: 12px;
  font-family: var(--font-mono);
  color: var(--text-3);
  background: var(--color-fill-2);
}

/* ===== Feedback ===== */
.batch-sect-error {
  display: flex;
  align-items: center;
  gap: 6px;
  margin-top: 10px;
  padding: 6px 10px;
  background: rgba(245, 63, 63, 0.06);
  border-radius: 6px;
  font-size: 12px;
  color: rgb(var(--danger-6));
  white-space: nowrap;
  overflow: hidden;
  text-overflow: ellipsis;
}

.batch-sect-hint {
  display: flex;
  align-items: center;
  gap: 6px;
  margin-top: 10px;
  font-size: 12px;
  color: var(--text-3);
  white-space: nowrap;
  overflow: hidden;
  text-overflow: ellipsis;
}

.hint-sep {
  opacity: 0.5;
}

.hint-item:first-child {
  color: rgb(var(--primary-6));
}

/* ===== Preview ===== */
.batch-preview {
  padding: 12px 14px 14px;
  border: 1px solid var(--color-border-2);
  border-radius: 8px;
  background: var(--color-bg-2);
}

.batch-preview-head {
  display: flex;
  justify-content: space-between;
  align-items: center;
  margin-bottom: 10px;
  font-size: 13px;
  font-weight: 600;
  color: var(--text-1);
}

.batch-preview-meta {
  font-weight: 400;
  font-size: 12px;
}

.batch-preview-conflict {
  color: rgb(var(--danger-6));
}

.batch-preview-ok {
  color: rgb(var(--success-6));
}

.batch-preview-table-wrap {
  max-height: 240px;
  overflow: auto;
  border-radius: 6px;
}

:deep(.arco-table-th) {
  padding: 7px 10px;
  font-size: 12px;
  font-weight: 500;
  color: var(--text-2);
  white-space: nowrap;
}

:deep(.arco-table-td) {
  padding: 6px 10px;
  font-size: 12px;
  white-space: nowrap;
}

:deep(.preview-row--error td) {
  background: rgba(245, 63, 63, 0.04) !important;
}

.type-tag {
  display: inline-block;
  padding: 1px 8px;
  border-radius: 10px;
  font-size: 11px;
  font-weight: 500;
  line-height: 16px;
  white-space: nowrap;
}

.type-tag--coil { background: rgba(0, 180, 42, 0.12); color: #00b42a; }
.type-tag--discrete { background: rgba(22, 93, 255, 0.12); color: #165dff; }
.type-tag--input { background: rgba(255, 125, 0, 0.12); color: #ff7d00; }
.type-tag--holding { background: rgba(114, 46, 209, 0.12); color: #722ed1; }

.fmt-cell {
  display: block;
  font-family: var(--font-mono);
  font-size: 12px;
  white-space: nowrap;
  overflow: hidden;
  text-overflow: ellipsis;
}

.status-badge {
  display: inline-block;
  padding: 1px 8px;
  border-radius: 10px;
  font-size: 11px;
  line-height: 16px;
  white-space: nowrap;
}

.status-badge--ok {
  background: rgba(0, 180, 42, 0.1);
  color: rgb(var(--success-6));
}

.status-badge--error {
  background: rgba(245, 63, 63, 0.1);
  color: rgb(var(--danger-6));
}
</style>

<template>
  <a-modal
    :visible="visible"
    title="导入预览"
    width="min(1080px, 92vw)"
    :ok-button-props="{ disabled: !canConfirm }"
    :ok-loading="submitting"
    @update:visible="emit('update:visible', $event)"
    @ok="handleConfirm"
    @cancel="handleCancel"
  >
    <div v-if="preview" class="ip-wrap">
      <!-- 顶部汇总 -->
      <div class="ip-summary">
        <div class="ip-stat">
          <span class="ip-stat__num">{{ preview.total_devices }}</span>
          <span class="ip-stat__label">设备</span>
        </div>
        <div class="ip-stat">
          <span class="ip-stat__num">{{ preview.total_points }}</span>
          <span class="ip-stat__label">点位</span>
        </div>
        <div class="ip-stat" :class="{ 'ip-stat--warn': preview.warnings.length > 0 }">
          <span class="ip-stat__num">{{ preview.warnings.length }}</span>
          <span class="ip-stat__label">字段警告</span>
        </div>
        <div class="ip-stat" :class="{ 'ip-stat--err': preview.conflicts.length > 0 }">
          <span class="ip-stat__num">{{ preview.conflicts.length }}</span>
          <span class="ip-stat__label">冲突</span>
        </div>
        <div v-if="preview.replace_suggest" class="ip-suggest">
          检测到与现有点位重叠，建议选择「覆盖导入」
        </div>
      </div>

      <!-- 设备概览 -->
      <div class="ip-section">
        <div class="ip-section__head">设备概览</div>
        <a-table
          :data="preview.devices"
          :columns="deviceColumns"
          :pagination="false"
          size="small"
          row-key="id"
          :row-class="deviceRowClass"
        >
          <template #device_state="{ record }">
            <span v-if="preview.device_exists?.[record.id]" class="ip-tag ip-tag--update">
              更新
              <span class="ip-tag__sub">（现有 {{ preview.existing_points?.[record.id] ?? 0 }} 点）</span>
            </span>
            <span v-else class="ip-tag ip-tag--create">新增</span>
          </template>
        </a-table>
      </div>

      <!-- 点位预览 -->
      <div class="ip-section">
        <div class="ip-section__head">点位预览</div>
        <div class="ip-table-wrap">
          <a-table
            :data="preview.rows"
            :columns="pointColumns"
            :pagination="{ pageSize: 25, showSizeChanger: true, showTotal: true }"
            size="small"
            row-key="_rowKey"
            :row-class="pointRowClass"
            :scroll="{ x: 960 }"
          >
            <template #warnings="{ record }">
              <span v-if="record.warnings?.length" class="ip-warn-cell" :title="record.warnings.join('；')">
                <icon-exclamation-circle />
                {{ record.warnings.length }}
              </span>
              <span v-else class="ip-cell-ok">—</span>
            </template>
          </a-table>
        </div>
      </div>

      <!-- 底部按钮区：追加 / 覆盖 -->
      <div class="ip-actions">
        <div class="ip-actions__hint" :class="{ 'ip-actions__hint--warn': preview.conflicts.length > 0 }">
          <template v-if="preview.conflicts.length > 0">
            追加模式下存在 {{ preview.conflicts.length }} 项冲突，追加导入将被拒绝，请改用「覆盖导入」。
          </template>
          <template v-else-if="preview.warnings.length > 0">
            有 {{ preview.warnings.length }} 条字段警告（未指定时按默认值补齐），请确认是否符合预期。
          </template>
          <template v-else>文件校验通过，可直接导入。</template>
        </div>
        <div class="ip-actions__btns">
          <a-button size="small" @click="emit('update:visible', false)">取消</a-button>
          <a-button
            size="small"
            status="warning"
            :disabled="preview.conflicts.length > 0"
            @click="confirmWithReplace(false)"
          >追加导入</a-button>
          <a-button
            size="small"
            type="primary"
            :status="preview.conflicts.length > 0 ? 'danger' : 'normal'"
            @click="confirmWithReplace(true)"
          >{{ preview.conflicts.length > 0 ? '覆盖导入（含冲突）' : '覆盖导入' }}</a-button>
        </div>
      </div>
    </div>
    <a-spin v-else tip="解析中…" />
  </a-modal>
</template>

<script setup>
import { computed } from 'vue'
import { IconExclamationCircle } from '@arco-design/web-vue/es/icon'

const props = defineProps({
  visible: { type: Boolean, default: false },
  preview: { type: Object, default: null },
  submitting: { type: Boolean, default: false }
})

const emit = defineEmits(['update:visible', 'confirm', 'cancel'])

const pointColumns = [
  { title: '设备', dataIndex: 'device_id', width: 110, ellipsis: true },
  { title: '点位ID', dataIndex: 'point_id', width: 110, ellipsis: true },
  { title: '名称', dataIndex: 'point_name', width: 120, ellipsis: true },
  { title: '地址', dataIndex: 'address', width: 80 },
  { title: '寄存器类型', dataIndex: 'register_type', width: 140 },
  { title: '功能码', dataIndex: 'function_code', width: 70 },
  { title: '数据类型', dataIndex: 'datatype', width: 90 },
  { title: '读写', dataIndex: 'readwrite', width: 60 },
  { title: '字段警告', slotName: 'warnings', width: 90 },
]

const deviceColumns = [
  { title: '设备ID', dataIndex: 'id', width: 140, ellipsis: true },
  { title: '设备名称', dataIndex: 'name', width: 160, ellipsis: true },
  { title: '状态', slotName: 'device_state', width: 180 },
  {
    title: '文件内点位',
    customRender: ({ record }) => record.points?.length || 0,
    width: 100
  },
]

// 给每行合成稳定 row key（点位表里 device_id+point_id 去重，device 表表里 id 唯一）
const withRowKey = (rows, keyField) =>
  (rows || []).map((r, i) => ({ ...r, _rowKey: r[keyField] ? String(r[keyField]) : `row-${i}` }))

const pointRows = computed(() =>
  withRowKey(props.preview?.rows || [], 'point_id')
)

const canConfirm = computed(() => props.preview != null)

const deviceRowClass = (record) =>
  props.preview?.device_exists?.[record.id] ? 'ip-row--update' : ''

const pointRowClass = (record) =>
  record.warnings?.length ? 'ip-row--warn' : ''

const handleCancel = () => {
  emit('update:visible', false)
  emit('cancel')
}

const confirmWithReplace = (replace) => {
  emit('confirm', { replace })
}

const handleConfirm = () => {
  // 默认：有冲突则覆盖，无冲突则追加
  const replace = props.preview?.conflicts?.length > 0
  emit('confirm', { replace })
}
</script>

<style scoped>
.ip-wrap {
  display: flex;
  flex-direction: column;
  gap: 16px;
}

/* 汇总卡片 */
.ip-summary {
  display: flex;
  flex-wrap: wrap;
  gap: 16px;
  padding: 14px 18px;
  border-radius: 8px;
  background: var(--color-fill-1);
  border: 1px solid var(--color-border-2);
}

.ip-stat {
  display: flex;
  flex-direction: column;
  gap: 2px;
  min-width: 72px;
}

.ip-stat__num {
  font-size: 20px;
  font-weight: 600;
  color: rgb(var(--primary-6));
  line-height: 1.1;
}

.ip-stat__label {
  font-size: 12px;
  color: var(--text-3);
}

.ip-stat--warn .ip-stat__num { color: rgb(var(--orange-6)); }
.ip-stat--err .ip-stat__num { color: rgb(var(--danger-6)); }

.ip-suggest {
  margin-left: auto;
  padding: 6px 12px;
  border-radius: 16px;
  background: rgba(var(--orange-6), 0.1);
  color: rgb(var(--orange-6));
  font-size: 12px;
  white-space: nowrap;
}

/* 分区 */
.ip-section {
  display: flex;
  flex-direction: column;
  gap: 8px;
}

.ip-section__head {
  font-size: 13px;
  font-weight: 600;
  color: var(--text-1);
}

.ip-table-wrap {
  max-height: 360px;
  overflow: auto;
  border-radius: 6px;
}

.ip-tag {
  display: inline-flex;
  align-items: center;
  gap: 4px;
  padding: 2px 10px;
  border-radius: 10px;
  font-size: 12px;
  white-space: nowrap;
}

.ip-tag__sub {
  opacity: 0.75;
}

.ip-tag--update {
  background: rgba(var(--blue-6), 0.1);
  color: rgb(var(--blue-6));
}

.ip-tag--create {
  background: rgba(var(--green-6), 0.1);
  color: rgb(var(--green-6));
}

.ip-warn-cell {
  display: inline-flex;
  align-items: center;
  gap: 4px;
  padding: 2px 8px;
  border-radius: 10px;
  background: rgba(var(--orange-6), 0.1);
  color: rgb(var(--orange-6));
  font-size: 12px;
}

.ip-cell-ok {
  color: var(--text-4);
}

:deep(.ip-row--warn td) {
  background: rgba(var(--orange-6), 0.04) !important;
}
:deep(.ip-row--update td:first-child) {
  color: rgb(var(--blue-6));
}

/* 底部按钮区 */
.ip-actions {
  display: flex;
  align-items: center;
  justify-content: space-between;
  gap: 16px;
  padding-top: 4px;
}

.ip-actions__hint {
  font-size: 12px;
  color: var(--text-3);
  max-width: 60%;
  line-height: 1.5;
}

.ip-actions__hint--warn {
  color: rgb(var(--orange-6));
}

.ip-actions__btns {
  display: flex;
  gap: 8px;
}
</style>

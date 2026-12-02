<template>
  <a-modal
    v-model:visible="localVisible"
    title="批量编辑点位"
    :width="640"
    modal-class="channel-config-modal"
    :ok-loading="submitting"
    ok-text="应用修改"
    @ok="handleSubmit"
    @cancel="localVisible = false"
  >
    <p class="modal-intro modal-intro--compact">
      已选 {{ points.length }} 个点位。仅开启的字段会被覆盖，其余保持不变。
    </p>
    <a-form layout="vertical" class="channel-config-form form-controls-md">
      <div class="batch-edit-fields">
        <div v-for="field in editableFields" :key="field.key" class="batch-edit-row">
          <div class="batch-edit-row__head">
            <a-switch v-model="field.enabled" size="small" />
            <span class="batch-edit-row__label">{{ field.label }}</span>
            <span v-if="field.hint" class="batch-edit-row__hint">{{ field.hint }}</span>
          </div>
          <div v-if="field.enabled" class="batch-edit-row__control">
            <a-select
              v-if="field.type === 'select'"
              v-model="field.value"
              :options="field.options"
              size="small"
            />
            <a-input
              v-else-if="field.type === 'text'"
              v-model="field.value"
              size="small"
              :placeholder="field.placeholder"
            />
            <a-input-number
              v-else-if="field.type === 'number'"
              v-model="field.value"
              size="small"
              :placeholder="field.placeholder"
            />
          </div>
        </div>
      </div>
    </a-form>
  </a-modal>
</template>

<script setup>
import { ref, reactive, computed } from 'vue'
import { Message } from '@arco-design/web-vue'
import request from '@/utils/request'
import { channelDeviceApiPath } from '@/utils/deviceRoute'

const props = defineProps({
  visible: { type: Boolean, default: false },
  channelId: { type: String, required: true },
  deviceId: { type: String, required: true },
  points: { type: Array, default: () => [] }
})

const emit = defineEmits(['update:visible', 'saved'])

const localVisible = computed({
  get: () => props.visible,
  set: (v) => emit('update:visible', v)
})

const submitting = ref(false)

const datatypeOptions = [
  { label: 'int16', value: 'int16' },
  { label: 'uint16', value: 'uint16' },
  { label: 'int32', value: 'int32' },
  { label: 'uint32', value: 'uint32' },
  { label: 'float32', value: 'float32' },
  { label: 'float64', value: 'float64' },
  { label: 'bool', value: 'bool' }
]

const editableFields = reactive([
  { key: 'unit', label: '单位', type: 'text', enabled: false, value: '', placeholder: '如 V / A / ℃', hint: '' },
  { key: 'readwrite', label: '读写权限', type: 'select', enabled: false, value: 'R',
    options: [{ label: 'R (只读)', value: 'R' }, { label: 'RW (读写)', value: 'RW' }], hint: '' },
  { key: 'scale', label: '缩放比例', type: 'number', enabled: false, value: 1, placeholder: '1', hint: '支持小数' },
  { key: 'offset', label: '偏移量', type: 'number', enabled: false, value: 0, placeholder: '0', hint: '支持小数' },
  { key: 'group', label: '分组', type: 'text', enabled: false, value: '', placeholder: '分组名', hint: '' },
  { key: 'scan_class', label: '扫描等级', type: 'select', enabled: false, value: 'normal',
    options: [{ label: 'fast', value: 'fast' }, { label: 'normal', value: 'normal' }, { label: 'slow', value: 'slow' }], hint: '' },
  { key: 'report_mode', label: '上报模式', type: 'select', enabled: false, value: 'cycle',
    options: [{ label: 'cycle', value: 'cycle' }, { label: 'cov', value: 'cov' }, { label: 'event', value: 'event' }], hint: '' },
  { key: 'datatype', label: '数据类型', type: 'select', enabled: false, value: 'float32',
    options: datatypeOptions, hint: '同时更新解析类型' }
])

const parseTypeFor = (dt) => {
  const map = {
    bool: 'BIT', int16: 'INT16', uint16: 'UINT16', int32: 'INT32',
    uint32: 'UINT32', float32: 'FLOAT32', float64: 'FLOAT64'
  }
  return map[dt] || 'INT16'
}

const handleSubmit = async () => {
  const enabled = editableFields.filter(f => f.enabled)
  if (enabled.length === 0) {
    Message.warning('请至少开启一个字段')
    return
  }
  if (props.points.length === 0) {
    Message.warning('未选择任何点位')
    return
  }
  submitting.value = true
  try {
    const payload = props.points.map(p => {
      const copy = { ...p }
      for (const f of enabled) {
        copy[f.key] = f.value
        if (f.key === 'datatype') {
          copy.parse_type = parseTypeFor(f.value)
        }
      }
      return copy
    })
    const url = channelDeviceApiPath(props.channelId, props.deviceId, 'points', 'batch-update')
    const res = await request.post(url, payload)
    Message.success(`已更新 ${res.updated || payload.length} 个点位`)
    emit('saved')
    localVisible.value = false
  } catch (e) {
    Message.error('批量编辑失败: ' + (e.message || e))
  } finally {
    submitting.value = false
  }
}
</script>

<style scoped>
.batch-edit-fields {
  display: flex;
  flex-direction: column;
  gap: 12px;
}

.batch-edit-row {
  border: 1px solid var(--color-border-2);
  border-radius: 8px;
  padding: 10px 12px;
  background: var(--color-fill-1);
}

.batch-edit-row__head {
  display: flex;
  align-items: center;
  gap: 8px;
}

.batch-edit-row__label {
  font-size: 13px;
  font-weight: 500;
  color: var(--text-1);
}

.batch-edit-row__hint {
  font-size: 12px;
  color: var(--text-3);
}

.batch-edit-row__control {
  margin-top: 8px;
}
</style>

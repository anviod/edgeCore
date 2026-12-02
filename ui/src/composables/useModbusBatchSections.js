// Modbus 批量点位区段逻辑：行模型 / 校验 / 展开 / 去重 / 预设
// 单一事实源，供 ModbusBatchAddDialog 使用。
import { reactive, ref, computed, watch } from 'vue'
import {
  MODBUS_REGISTER_GROUPS,
  normalizeRegisterType as normalizeGroupKey,
  formatPlcAddress
} from '@/utils/modbusRegisterGroups'
import { inferPresetId, presetIdToFormat, formatPresets } from '@/utils/formatPresets'
import { wordOrderToBackend } from '@/utils/pointDecodeHelper'

// ===== 常量 =====
export const REG_WIDTH = { bool: 1, int16: 1, uint16: 1, int32: 2, uint32: 2, float32: 2, float64: 4 }
export const FC_MAP = { coil: 1, discrete: 2, input: 4, holding: 3 }
export const ID_PREFIX = { coil: 'coil', discrete: 'di', input: 'ir', holding: 'hr' }

export const DATATYPE_WHITELIST = ['bool', 'int16', 'uint16', 'int32', 'uint32', 'float32', 'float64']

// 数据格式（解析类型 + 字节序）选项：位类型仅 BIT，寄存器类型取 2/4/8 字节预设，按字节数分组
export const formatOptionsFor = (regType) => {
  const list = isBitType(regType)
    ? formatPresets.filter(p => p.id === 'BIT')
    : formatPresets.filter(p => p.bytes >= 2)
  return list.map(p => ({ label: p.label, value: p.id, group: `${p.bytes} 字节` }))
}

export const findFormatPreset = (formatId) => formatPresets.find(p => p.id === formatId) || null

// 解析类型占用的寄存器数量（与后端 decoder.GetPointRegisterCount 对齐）
export const parseTypeRegisterCount = (parseType) => {
  switch (String(parseType || '').toUpperCase().replace(/_SWAP$/, '')) {
    case 'FLOAT32':
    case 'INT32':
    case 'UINT32':
    case 'BCD32':
      return 2
    case 'FLOAT64':
    case 'INT64':
    case 'UINT64':
      return 4
    default:
      return 1
  }
}

export const registerTypeOptions = MODBUS_REGISTER_GROUPS.map(g => ({
  label: g.title,
  value: g.key === 'discrete_input' ? 'discrete' : g.key
}))

export const readwriteOptions = [
  { label: 'R (只读)', value: 'R' },
  { label: 'RW (读写)', value: 'RW' }
]

export const wordOrderOptions = [
  { label: 'ABCD', value: 'ABCD' },
  { label: 'CDAB', value: 'CDAB' },
  { label: 'BADC', value: 'BADC' },
  { label: 'DCBA', value: 'DCBA' }
]

export const isBitType = (regType) => regType === 'coil' || regType === 'discrete'

// 寄存器宽度：优先按「数据格式」的解析类型占用寄存器数，其次按显示类型
export const widthOf = (datatype, regType, formatId) => {
  if (isBitType(regType)) return 1
  const preset = formatId ? findFormatPreset(formatId) : null
  if (preset && preset.bytes >= 2) return Math.max(1, preset.bytes / 2)
  return REG_WIDTH[datatype] || 1
}

export const registerTypeLabel = (key) => {
  const g = MODBUS_REGISTER_GROUPS.find(g => (g.key === 'discrete_input' ? 'discrete' : g.key) === key)
  return g ? g.title : key
}

export const datatypeOptionsFor = (regType) => {
  if (isBitType(regType)) {
    return [{ label: 'bool', value: 'bool' }]
  }
  return DATATYPE_WHITELIST.filter(d => d !== 'bool').map(d => ({ label: d, value: d }))
}

export const datatypeToParseType = (dt) => {
  const map = {
    bool: 'BIT', int16: 'INT16', uint16: 'UINT16', int32: 'INT32',
    uint32: 'UINT32', float32: 'FLOAT32', float64: 'FLOAT64'
  }
  return map[dt] || 'INT16'
}

export { formatPlcAddress }

// UI 短 key（discrete）→ 分组 key（discrete_input）映射后计算 PLC 地址
export const formatPlcAddr = (uiKey, offset) => {
  const groupKey = uiKey === 'discrete' ? 'discrete_input' : uiKey
  return formatPlcAddress(groupKey, offset)
}

// ===== Composable =====
export function useModbusBatchSections({ existingPoints, deviceInfo }) {
  let uidCounter = 1
  const sections = reactive([])
  const PRESETS_KEY = 'edgecore.modbus.batch-presets.v1'
  const presets = ref([])

  const makeRow = (overrides = {}) => ({
    uid: uidCounter++,
    register_type: 'holding',
    start: 0,
    count: 10,
    format_id: 'Signed_AB',
    datatype: 'int16',
    readwrite: 'R',
    name_prefix: '',
    unit: '',
    word_order: 'AB',
    error: '',
    ...overrides
  })

  // 新增区段：默认继承上一区段配置并接续其末端地址，实现连续放置
  const addSection = () => {
    const last = sections[sections.length - 1]
    if (last) {
      const w = widthOf(last.datatype, last.register_type, last.format_id)
      const start = Math.min(65535, (Number(last.start) || 0) + (Number(last.count) || 0) * w)
      sections.push(makeRow({
        register_type: last.register_type,
        format_id: last.format_id,
        datatype: last.datatype,
        readwrite: last.readwrite,
        word_order: last.word_order,
        count: last.count,
        start
      }))
    } else {
      sections.push(makeRow())
    }
  }

  const removeSection = (idx) => sections.splice(idx, 1)

  const duplicateSection = (idx) => {
    const src = sections[idx]
    const { uid, error, ...rest } = src
    sections.push(makeRow({ ...rest, error: '' }))
  }

  const clearAll = () => sections.splice(0, sections.length)

  const onSectionTypeChange = (sec) => {
    if (isBitType(sec.register_type)) {
      sec.format_id = 'BIT'
      sec.word_order = 'AB'
      sec.datatype = 'bool'
      sec.readwrite = sec.register_type === 'coil' ? 'RW' : 'R'
    } else if (!sec.format_id || sec.format_id === 'BIT' || sec.datatype === 'bool') {
      sec.format_id = 'Signed_AB'
      sec.word_order = 'AB'
      sec.datatype = 'int16'
    }
    validateSection(sec)
  }

  // 数据格式变更：同步解析类型（写入点位 parse_type）、字节序与默认显示类型
  const onFormatChange = (sec) => {
    const preset = findFormatPreset(sec.format_id)
    if (preset) {
      sec.word_order = preset.wordOrder
      sec.datatype = preset.datatype
    }
    validateSection(sec)
  }

  // ===== 校验 =====
  const validateSection = (sec) => {
    sec.error = ''
    const start = Number(sec.start) || 0
    const count = Number(sec.count) || 0
    if (!sec.format_id) {
      sec.error = '请选择数据格式'
      return
    }
    if (start < 0 || start > 65535) {
      sec.error = '起始地址超出 0-65535'
      return
    }
    if (count < 1 || count > 500) {
      sec.error = '数量超出 1-500'
      return
    }
    const w = widthOf(sec.datatype, sec.register_type, sec.format_id)
    const endAddr = start + (count - 1) * w
    if (endAddr > 65535) {
      sec.error = `区段末端 ${endAddr} 超出 65535`
      return
    }
    if (sec.name_prefix && !/^[A-Za-z0-9_\u4e00-\u9fa5-]+$/.test(sec.name_prefix)) {
      sec.error = '名称前缀含非法字符'
      return
    }
  }

  const validateAll = () => {
    if (sections.length === 0) return '请至少添加一个区段'
    const total = sections.reduce((s, x) => s + (Number(x.count) || 0), 0)
    if (total > 2000) return `总点数 ${total} 超出上限 2000`
    for (const sec of sections) {
      validateSection(sec)
      if (sec.error) return sec.error
    }
    return ''
  }

  // ===== 去重 =====
  const buildExistingIntervals = computed(() => {
    const m = { coil: [], discrete: [], input: [], holding: [] }
    const pts = typeof existingPoints === 'function' ? existingPoints() : existingPoints.value
    for (const p of pts || []) {
      const groupKey = normalizeGroupKey(p.register_type, p)
      const uiKey = groupKey === 'discrete_input' ? 'discrete' : groupKey
      const addr = Number(p.address)
      if (!Number.isFinite(addr)) continue
      const w = (uiKey === 'coil' || uiKey === 'discrete')
        ? 1
        : (p.parse_type ? parseTypeRegisterCount(p.parse_type) : (REG_WIDTH[p.datatype] || 1))
      m[uiKey].push({ s: addr, e: addr + w - 1, id: p.id })
    }
    return m
  })

  const checkOverlap = (sec) => {
    const w = widthOf(sec.datatype, sec.register_type, sec.format_id)
    const start = Number(sec.start) || 0
    const end = start + (Number(sec.count) || 0) * w - 1
    const intervals = buildExistingIntervals.value[sec.register_type] || []
    for (const iv of intervals) {
      if (start <= iv.e && end >= iv.s) {
        return `与现有点位 ${iv.id} 地址重叠`
      }
    }
    return ''
  }

  const sectionOverlapErrors = computed(() => {
    const m = {}
    for (const sec of sections) {
      if (!sec.error) {
        m[sec.uid] = checkOverlap(sec)
      }
    }
    return m
  })

  // ===== 展开（纯函数，无副作用） =====
  const expandedAll = computed(() => {
    const pts = []
    for (const sec of sections) {
      if (sec.error) continue
      const preset = findFormatPreset(sec.format_id)
      const w = widthOf(sec.datatype, sec.register_type, sec.format_id)
      for (let i = 0; i < (Number(sec.count) || 0); i++) {
        const addr = (Number(sec.start) || 0) + i * w
        const id = `${ID_PREFIX[sec.register_type]}_${addr}`
        const name = sec.name_prefix
          ? `${sec.name_prefix}_${i + 1}`
          : `${ID_PREFIX[sec.register_type].toUpperCase()} ${addr}`
        const parseType = preset ? preset.parseType : datatypeToParseType(sec.datatype)
        const wordOrder = preset ? preset.wordOrder : sec.word_order
        const formatId = preset ? preset.id : inferPresetId({
          datatype: sec.datatype,
          parse_type: parseType,
          word_order: wordOrder
        })
        pts.push({
          id,
          name,
          address: String(addr),
          register_type: sec.register_type,
          function_code: FC_MAP[sec.register_type],
          datatype: sec.datatype,
          parse_type: parseType,
          word_order: wordOrderToBackend(wordOrder),
          format: presetIdToFormat(formatId) || '',
          readwrite: sec.readwrite,
          unit: sec.unit,
          scale: 1.0,
          offset: 0.0
        })
      }
    }
    return pts
  })

  const existingIdSet = computed(() => {
    const pts = typeof existingPoints === 'function' ? existingPoints() : existingPoints.value
    return new Set((pts || []).map(p => p.id))
  })

  const conflictIds = computed(() => {
    const seen = new Set()
    const conflicts = new Set()
    for (const p of expandedAll.value) {
      if (seen.has(p.id) || existingIdSet.value.has(p.id)) {
        conflicts.add(p.id)
      }
      seen.add(p.id)
    }
    return conflicts
  })

  const submitErrorReason = computed(() => {
    if (sections.length === 0) return '请至少添加一个区段'
    const total = sections.reduce((s, x) => s + (Number(x.count) || 0), 0)
    if (total > 2000) return `总点数 ${total} 超出上限 2000`
    for (const sec of sections) {
      if (sec.error) return sec.error
    }
    for (const uid in sectionOverlapErrors.value) {
      if (sectionOverlapErrors.value[uid]) return sectionOverlapErrors.value[uid]
    }
    if (conflictIds.value.size > 0) return `存在 ${conflictIds.value.size} 个 ID 冲突`
    return ''
  })

  const canSubmit = computed(() => submitErrorReason.value === '')

  const totalPoints = computed(() => expandedAll.value.length)

  const typeStats = computed(() => {
    const stats = { coil: 0, discrete: 0, input: 0, holding: 0 }
    for (const p of expandedAll.value) {
      stats[p.register_type]++
    }
    return MODBUS_REGISTER_GROUPS.map(g => {
      const key = g.key === 'discrete_input' ? 'discrete' : g.key
      return { key, label: g.title.split(' ')[0], count: stats[key] }
    }).filter(s => s.count > 0)
  })

  // ===== 预设 =====
  const loadPresets = () => {
    try {
      const raw = localStorage.getItem(PRESETS_KEY)
      if (raw) {
        const data = JSON.parse(raw)
        if (data.version === 1 && Array.isArray(data.presets)) {
          presets.value = data.presets
        }
      }
    } catch (e) {
      console.warn('Failed to load presets', e)
    }
  }

  const savePresetsToStorage = () => {
    try {
      localStorage.setItem(PRESETS_KEY, JSON.stringify({
        version: 1,
        presets: presets.value.slice(0, 20)
      }))
    } catch (e) {
      console.warn('Failed to save presets', e)
    }
  }

  const savePreset = (name) => {
    presets.value.push({
      id: 'p_' + Date.now(),
      name: name.trim(),
      rows: sections.map(({ uid, error, ...r }) => ({ ...r }))
    })
    savePresetsToStorage()
  }

  const applyPreset = (id) => {
    const preset = presets.value.find(p => p.id === id)
    if (preset) {
      sections.splice(0, sections.length, ...preset.rows.map(r => ({ ...r, uid: uidCounter++ })))
    }
  }

  const clearPresets = () => {
    presets.value = []
    savePresetsToStorage()
  }

  return {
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
    submitErrorReason,
    totalPoints,
    typeStats,
    presets,
    loadPresets,
    savePreset,
    applyPreset,
    clearPresets
  }
}

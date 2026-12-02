// 大选项量选择器的纯逻辑工具：分组归一化、检索过滤、下拉 options 构建。
// 放在 utils 中便于单元测试，组件只负责交互与样式。

/**
 * 把两种入参统一成 [{ label, options: [{ label, value, group }] }]
 * 支持：
 *   1) 分组格式：[{ isGroup: true, label, options: [{ label, value }] }]
 *   2) 扁平格式：[{ label, value, group? }]
 */
export function normalizeOptionGroups(options) {
  const src = Array.isArray(options) ? options : []
  if (src.length && src[0] && src[0].isGroup) {
    return src.map(g => ({
      label: g.label || '',
      options: (g.options || []).map(o => ({ ...o, group: g.label || '' }))
    }))
  }
  const map = new Map()
  for (const o of src) {
    const key = o.group || ''
    if (!map.has(key)) map.set(key, [])
    map.get(key).push({ ...o, group: key })
  }
  return [...map.entries()].map(([label, opts]) => ({ label, options: opts }))
}

/** 展平为可键盘遍历的选项列表 */
export function flattenGroups(groups) {
  const out = []
  for (const g of groups || []) {
    for (const o of g.options || []) out.push(o)
  }
  return out
}

/** 单选项是否命中关键字（label / value / 分组名，忽略大小写） */
export function matchOption(option, query) {
  const q = String(query || '').trim().toLowerCase()
  if (!q) return true
  const label = String(option.label || '').toLowerCase()
  const value = String(option.value ?? '').toLowerCase()
  const group = String(option.group || '').toLowerCase()
  return label.includes(q) || value.includes(q) || group.includes(q)
}

/** 过滤分组，保留有命中的分组与组标题（组标题命中时整组保留） */
export function filterGroups(groups, query) {
  const q = String(query || '').trim().toLowerCase()
  if (!q) return groups
  const result = []
  for (const g of groups || []) {
    const groupHit = String(g.label || '').toLowerCase().includes(q)
    const opts = (g.options || []).filter(o => groupHit || matchOption(o, q))
    if (opts.length) result.push({ label: g.label, options: opts })
  }
  return result
}

/** 下拉模式 options：无分组时返回扁平数组，有分组时返回 Arco 支持的 isGroup 结构 */
export function buildDropdownOptions(groups) {
  const list = groups || []
  if (list.length === 1 && !list[0].label) {
    return list[0].options || []
  }
  return list.map(g => ({
    isGroup: true,
    label: g.label,
    options: g.options || []
  }))
}

/** 计算选中项在展平列表中的下标，找不到返回 -1 */
export function indexOfValue(flatOptions, value) {
  return (flatOptions || []).findIndex(o => o.value === value)
}

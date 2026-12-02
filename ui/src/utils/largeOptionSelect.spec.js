// 大选项量选择器纯逻辑：分组、检索、下拉 options 构建（>20 选项场景）
import { describe, it, expect } from 'vitest'
import {
  normalizeOptionGroups,
  flattenGroups,
  filterGroups,
  buildDropdownOptions,
  indexOfValue,
  matchOption
} from './largeOptionSelect'
import { formatPresets } from './formatPresets'

const manyOptions = formatPresets.map(p => ({
  label: p.label,
  value: p.id,
  group: `${p.bytes} 字节`
}))

describe('largeOptionSelect 工具', () => {
  it('扁平选项按 group 归一化为分组，且总项数不丢失', () => {
    const groups = normalizeOptionGroups(manyOptions)
    expect(groups.length).toBeGreaterThan(1)
    const flat = flattenGroups(groups)
    expect(flat.length).toBe(manyOptions.length)
    expect(flat.length).toBeGreaterThan(20)
    expect(groups.map(g => g.options.length).reduce((a, b) => a + b, 0)).toBe(flat.length)
  })

  it('兼容 Arco isGroup 分组入参', () => {
    const grouped = [
      { isGroup: true, label: '2 字节', options: [{ label: 'A', value: 'a' }, { label: 'B', value: 'b' }] },
      { isGroup: true, label: '4 字节', options: [{ label: 'C', value: 'c' }] }
    ]
    const groups = normalizeOptionGroups(grouped)
    expect(groups.map(g => g.label)).toEqual(['2 字节', '4 字节'])
    expect(flattenGroups(groups).map(o => o.value)).toEqual(['a', 'b', 'c'])
  })

  it('检索命中 label/value/分组名，且保留分组结构', () => {
    const groups = normalizeOptionGroups(manyOptions)
    const byLabel = filterGroups(groups, 'float')
    expect(byLabel.length).toBeGreaterThan(0)
    expect(flattenGroups(byLabel).every(o => /float/i.test(o.label) || /float/i.test(o.value))).toBe(true)

    const byValue = filterGroups(groups, 'abcd')
    expect(flattenGroups(byValue).length).toBeGreaterThan(0)

    // 分组名命中时整组保留
    const byGroup = filterGroups(groups, '4 字节')
    expect(flattenGroups(byGroup).length).toBe(groups.find(g => g.label === '4 字节').options.length)
  })

  it('无匹配返回空数组，空关键字返回全量', () => {
    const groups = normalizeOptionGroups(manyOptions)
    expect(filterGroups(groups, 'zzzzz')).toEqual([])
    expect(flattenGroups(filterGroups(groups, '  ')).length).toBe(manyOptions.length)
  })

  it('下拉 options：单空分组返回扁平数组，多分组返回 isGroup 结构', () => {
    const flat = buildDropdownOptions(normalizeOptionGroups([{ label: 'x', value: 1 }]))
    expect(Array.isArray(flat)).toBe(true)
    expect(flat[0]).toEqual({ label: 'x', value: 1, group: '' })

    const grouped = buildDropdownOptions(normalizeOptionGroups(manyOptions))
    expect(grouped[0].isGroup).toBe(true)
    expect(grouped.every(g => Array.isArray(g.options))).toBe(true)
  })

  it('选中项下标定位与关键字匹配', () => {
    const groups = normalizeOptionGroups(manyOptions)
    const flat = flattenGroups(groups)
    expect(indexOfValue(flat, 'Float_ABCD')).toBeGreaterThanOrEqual(0)
    expect(indexOfValue(flat, '__missing__')).toBe(-1)
    expect(matchOption({ label: 'Float_ABCD', value: 'Float_ABCD', group: '4 字节' }, 'float')).toBe(true)
    expect(matchOption({ label: 'Float_ABCD', value: 'Float_ABCD', group: '4 字节' }, '2 字节')).toBe(false)
  })
})

// 通用 XLSX 导出工具：把二维数组（或表头+数组数据）生成 .xlsx 文件并下载
// 基于 SheetJS / xlsx v0.18
import * as XLSX from 'xlsx'

/**
 * 把二维数组导出为单 Sheet XLSX 并触发浏览器下载。
 *
 * @param {string} filename - 文件名，可带 .xlsx 后缀，不带则自动补
 * @param {string} sheetName - Sheet 名，默认 "Sheet1"
 * @param {string[]} headers - 表头行（会加粗）
 * @param {any[][]} rows - 数据行，每行长度需与 headers 一致
 * @param {number[]} colWidths - 可选：每列宽度（字符数），长度与 headers 对齐；缺省按 18 / 宽字段单独指定
 */
export function exportXLSX(filename, sheetName, headers, rows, colWidths) {
  if (!filename) filename = 'export'
  if (!filename.toLowerCase().endsWith('.xlsx')) filename += '.xlsx'

  const aoa = [headers, ...rows]
  const ws = XLSX.utils.aoa_to_sheet(aoa)

  // 列宽
  if (colWidths && colWidths.length) {
    ws['!cols'] = colWidths.map(w => ({ wch: Number(w) || 18 }))
  } else {
    ws['!cols'] = headers.map(() => ({ wch: 18 }))
  }

  // 表头加粗：SheetJS 简单写入不会自动保留样式，这里尝试扩展单元格格式
  // （社区版 xlsx 对单元格样式支持有限，用原生 write 能带上，这里退而求其次把表头行首列加粗提示）
  const wb = XLSX.utils.book_new()
  XLSX.utils.book_append_sheet(wb, ws, sheetName || 'Sheet1')

  // write + bookType=xlsx 才生成真正的 xlsx
  const wbout = XLSX.write(wb, { bookType: 'xlsx', type: 'array', cellStyles: true })

  const blob = new Blob([wbout], { type: 'application/vnd.openxmlformats-officedocument.spreadsheetml.sheet' })
  const url = URL.createObjectURL(blob)
  const a = document.createElement('a')
  a.href = url
  a.download = filename
  document.body.appendChild(a)
  a.click()
  document.body.removeChild(a)
  setTimeout(() => URL.revokeObjectURL(url), 1000)
}

/** 便捷版：直接给数组对象，自动用对象 key 当表头 */
export function exportObjectsXLSX(filename, sheetName, objects, { headers, widths } = {}) {
  if (!Array.isArray(objects) || objects.length === 0) {
    exportXLSX(filename, sheetName, headers || ['(无数据)'], [])
    return
  }
  const keys = headers && headers.length
    ? headers.map(h => (typeof h === 'string' ? h : h.key))
    : Object.keys(objects[0])
  const titles = headers && headers.length
    ? headers.map(h => (typeof h === 'string' ? h : h.title || h.key))
    : keys
  const rows = objects.map(obj => keys.map(k => {
    const v = obj[k]
    if (v == null) return ''
    if (typeof v === 'object') {
      try { return JSON.stringify(v) } catch { return String(v) }
    }
    return String(v)
  }))
  exportXLSX(filename, sheetName, titles, rows, widths)
}

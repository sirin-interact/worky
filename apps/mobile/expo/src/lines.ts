export type Row = { text: string; number?: number; old?: boolean }

// Hunk headers establish independent old/new file positions. Patch metadata
// (including "No newline at end of file") consumes neither position.
export function sourceRows(text: string, diff: boolean): Row[] {
  let old = 0,
    next = 0,
    oldLeft = 0,
    newLeft = 0
  return text.split('\n').map((line, index) => {
    if (!diff) return { text: line, number: index + 1 }
    const header = /^@@ -(\d+)(?:,(\d+))? \+(\d+)(?:,(\d+))? @@/.exec(line)
    if (header) {
      old = Number(header[1])
      oldLeft = Number(header[2] ?? 1)
      next = Number(header[3])
      newLeft = Number(header[4] ?? 1)
      return { text: line }
    }
    if (line[0] === '-' && oldLeft > 0) {
      oldLeft--
      return { text: line, number: old++, old: true }
    }
    if (line[0] === '+' && newLeft > 0) {
      newLeft--
      return { text: line, number: next++ }
    }
    if ((line[0] === ' ' || line === '') && oldLeft > 0 && newLeft > 0) {
      oldLeft--
      newLeft--
      old++
      return { text: line, number: next++ }
    }
    return { text: line }
  })
}
export function quote(row: Row, diff: boolean) {
  return ':' + row.number + (row.old ? ' (변경 전)' : '') + '\n> ' + row.text.slice(diff ? 1 : 0)
}

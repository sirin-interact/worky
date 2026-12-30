import type { IBuffer } from '@xterm/headless'

// Ignore unused screen rows below the cursor, keeping real output in full.
export function visibleLines(buffer: IBuffer) {
  const rows = Array.from(
    { length: buffer.length },
    (_, i) => buffer.getLine(i)?.translateToString(true) || ' ',
  )
  const cursor = buffer.baseY + buffer.cursorY
  while (rows.length > cursor + 1 && !rows[rows.length - 1].trim()) rows.pop()
  return rows
}

// Count UTF-8 bytes, including surrogate pairs and replacement characters.
export function fitsInput(text: string) {
  let size = 0
  for (const char of text) {
    const n = char.codePointAt(0)!
    size += n < 128 ? 1 : n < 2048 ? 2 : n < 65536 ? 3 : 4
    if (size > 65536) return false
  }
  return true
}

export type Span = {
  text: string
  color?: string
  bg?: string
  bold: boolean
  italic: boolean
  underline: boolean
}
const ansi = [
  '#17171a',
  '#ee9089',
  '#8ed3a0',
  '#ffbd7d',
  '#8fbdf5',
  '#bcaaf2',
  '#80d5d7',
  '#d2d0d9',
  '#8a8795',
  '#ffaba3',
  '#a3efb5',
  '#ffdb97',
  '#a6d3ff',
  '#d5c3ff',
  '#9decee',
  '#ffffff',
]
function tone(value: number, rgb: boolean) {
  if (value < 0) return
  if (rgb) return '#' + value.toString(16).padStart(6, '0')
  if (value < 16) return ansi[value]
  if (value >= 232) {
    const n = 8 + (value - 232) * 10
    return 'rgb(' + [n, n, n].join(',') + ')'
  }
  const cube = [0, 95, 135, 175, 215, 255],
    v = value - 16
  return 'rgb(' + [cube[Math.floor(v / 36)], cube[Math.floor(v / 6) % 6], cube[v % 6]].join(',') + ')'
}
export function styledLines(buffer: IBuffer) {
  const out: Span[][] = []
  const cursor = buffer.baseY + buffer.cursorY,
    cell = buffer.getNullCell()
  for (let i = 0; i < buffer.length; i++) {
    const line = buffer.getLine(i),
      row: Span[] = []
    if (line)
      for (let x = 0; x < line.length; x++) {
        const ch = line.getCell(x, cell)
        if (!ch || ch.getWidth() === 0) continue
        const fg = tone(ch.getFgColor(), ch.isFgRGB()),
          back = tone(ch.getBgColor(), ch.isBgRGB())
        const color = ch.isInverse() ? back || '#101215' : fg,
          bg = ch.isInverse() ? fg || '#e5ebef' : back
        const bold = !!ch.isBold(),
          italic = !!ch.isItalic(),
          underline = !!ch.isUnderline()
        const text = ch.isInvisible() ? ' '.repeat(ch.getWidth()) : ch.getChars() || ' '
        const tail = row.at(-1)
        if (
          tail &&
          tail.color === color &&
          tail.bg === bg &&
          tail.bold === bold &&
          tail.italic === italic &&
          tail.underline === underline
        )
          tail.text += text
        else row.push({ text, color, bg, bold, italic, underline })
      }
    const tail = row.at(-1)
    if (tail && !tail.bg) {
      tail.text = tail.text.trimEnd()
      if (!tail.text) row.pop()
    }
    out.push(row)
  }
  while (out.length > cursor + 1 && !out[out.length - 1].length) out.pop()
  return out
}

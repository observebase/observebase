const charPx = 7.5
const cellPadPx = 28
const minPx = 64
const maxPx = 320
const sampledRows = 50

export function dataColumnWidth(
  header: string,
  rows: readonly (readonly string[])[],
  column: number
): number {
  const longest = rows
    .slice(0, sampledRows)
    .reduce(
      (most, row) => Math.max(most, (row[column] ?? "").length),
      header.length
    )
  return Math.min(
    maxPx,
    Math.max(minPx, Math.ceil(longest * charPx) + cellPadPx)
  )
}

const shortPx = 180
const squeezeFloorsPx = [96, minPx]

function total(widths: readonly number[]): number {
  return widths.reduce((sum, width) => sum + width, 0)
}

function growLongestFirst(
  natural: readonly number[],
  base: readonly number[],
  spare: number
): number[] {
  const widths = [...base]
  const order = natural
    .map((_, index) => index)
    .sort((a, b) => (natural[b] ?? 0) - (natural[a] ?? 0) || b - a)
  let left = spare
  for (const index of order) {
    const give = Math.min(left, (natural[index] ?? 0) - (widths[index] ?? 0))
    widths[index] = (widths[index] ?? 0) + give
    left -= give
  }
  return widths
}

export function fitColumnWidths(
  natural: readonly number[],
  available: number
): number[] {
  if (available <= 0 || total(natural) <= available) return [...natural]
  for (const floor of squeezeFloorsPx) {
    const keepingShort = natural.map((width) =>
      width <= shortPx ? width : Math.min(width, floor)
    )
    const allSqueezed = natural.map((width) => Math.min(width, floor))
    for (const base of [keepingShort, allSqueezed]) {
      if (total(base) <= available) {
        return growLongestFirst(natural, base, available - total(base))
      }
    }
  }
  return [...natural]
}

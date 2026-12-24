export const tileGap = 8
const tileMinWidth = 120
const tileSqueezedWidth = 96
const tileMinHeight = 72
const tileCompactHeight = 56
export const valueBaseSize = 28
const valueCeilingSize = 144
const growthStartHeight = 160
const valueGrowth = 0.2
const sparklineBaseHeight = 32
const sparklineGrowth = 0.3
const valueFloorSize = 12
const valueCharWidth = 0.6

function tracksFor(size: number, minimum: number): number {
  return Math.max(1, Math.floor((size + tileGap) / (minimum + tileGap)))
}

export function tilesAcross(
  orientation: string,
  width: number,
  height: number,
  count: number
): number {
  if (orientation === "horizontal") return Math.max(1, count)
  if (orientation === "vertical") return 1
  const fitting = Math.min(count, tracksFor(width, tileMinWidth))
  const rowsThatFit = tracksFor(height, tileMinHeight)
  const squeezed = Math.min(
    Math.ceil(count / rowsThatFit),
    tracksFor(width, tileSqueezedWidth)
  )
  return Math.max(1, fitting, squeezed)
}

const wideTileMinWidth = 200

export function tileSize(
  width: number,
  height: number,
  across: number,
  count: number
): { width: number; height: number } {
  const rows = Math.max(1, Math.ceil(count / across))
  return {
    width: (width - tileGap * (across - 1)) / across,
    height: (height - tileGap * (rows - 1)) / rows,
  }
}

export function isWideTile(
  wideLayout: boolean | undefined,
  size: { width: number; height: number }
): boolean {
  return (
    wideLayout === true &&
    size.width >= wideTileMinWidth &&
    size.width >= size.height * 2
  )
}

function extraHeight(tileHeight: number): number {
  return Math.max(0, tileHeight - growthStartHeight)
}

export function valueCeiling(tileHeight: number): number {
  return Math.min(
    valueCeilingSize,
    Math.round(valueBaseSize + extraHeight(tileHeight) * valueGrowth)
  )
}

export function sparklineHeightFor(tileHeight: number): number {
  return Math.round(
    sparklineBaseHeight + extraHeight(tileHeight) * sparklineGrowth
  )
}

export function fittedValueSize(
  text: string,
  available: number,
  tileHeight: number
): number {
  const ceiling = valueCeiling(tileHeight)
  if (text.length === 0) return ceiling
  const fitting = Math.floor(available / (text.length * valueCharWidth))
  return Math.max(valueFloorSize, Math.min(ceiling, fitting))
}

export function rowMinHeight(height: number, rows: number): number {
  const needs = (row: number) => rows * row + tileGap * (rows - 1)
  if (needs(tileMinHeight) <= height) return tileMinHeight
  return needs(tileCompactHeight) <= height ? tileCompactHeight : tileMinHeight
}

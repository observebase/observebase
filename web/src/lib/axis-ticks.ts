const tickBases = [1, 2, 5, 10]

export function axisTicks(
  min: number,
  max: number,
  maxTicks: number
): { min: number; max: number; ticks: number[] } {
  const intervals = Math.max(1, Math.floor(maxTicks))
  const raw = (max - min) / intervals
  const magnitude = 10 ** Math.floor(Math.log10(raw))
  const base = tickBases.find((candidate) => candidate * magnitude >= raw)
  const step = (base ?? 10) * magnitude
  const low = Math.floor(min / step)
  const high = Math.ceil(max / step)
  const ticks = Array.from({ length: high - low + 1 }, (_, index) =>
    Number(((low + index) * step).toPrecision(12))
  )
  return { min: ticks[0] ?? min, max: ticks.at(-1) ?? max, ticks }
}

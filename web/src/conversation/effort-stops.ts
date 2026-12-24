export function stopPercent(index: number, count: number): number {
  return count < 2 ? 0 : (index / (count - 1)) * 100
}

export function nearestStop(fraction: number, count: number): number {
  if (count < 2 || Number.isNaN(fraction)) return 0
  return Math.round(Math.min(1, Math.max(0, fraction)) * (count - 1))
}

export function effortHeading(
  effort: string | null,
  defaultEffort: string | null,
  name: (effort: string) => string
): string {
  if (effort === null) return "Default"
  return effort === defaultEffort ? `Default · ${name(effort)}` : name(effort)
}

export function liveRegionText(message: string, count: number): string {
  if (message === "") return ""
  return count % 2 === 0 ? message : `${message}\u00a0`
}

export function pageOf<K extends string, T>(
  key: K,
  items: readonly T[],
  total: number = items.length
) {
  return { [key]: items, next_cursor: null, total_count: total } as Record<
    K,
    readonly T[]
  > & { next_cursor: null; total_count: number }
}

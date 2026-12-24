export function pageCountOf(total: number, pageSize: number): number {
  return Math.max(1, Math.ceil(total / pageSize))
}

export function pageOutOfRange(
  page: number,
  pageSize: number,
  total: number
): number | null {
  const last = pageCountOf(total, pageSize)
  return page > last ? last : null
}

export function listOffset(page: number, pageSize: number): number {
  return (page - 1) * pageSize
}

export function withOffset<T extends object>(
  list: T,
  offset: number
): T & { offset: number } {
  return { ...list, offset }
}

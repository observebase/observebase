export function withOccurrenceKeys<T>(
  items: readonly T[],
  identityOf: (item: T) => string
): { key: string; item: T }[] {
  const seen = new Map<string, number>()
  return items.map((item) => {
    const identity = identityOf(item)
    const earlier = seen.get(identity) ?? 0
    seen.set(identity, earlier + 1)
    return { key: `${earlier}:${identity}`, item }
  })
}

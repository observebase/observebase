export function got<K, V>(map: ReadonlyMap<K, V>, key: K, what: string): V {
  const value = map.get(key)
  if (value === undefined) throw new RangeError(`No ${what} for that key`)
  return value
}

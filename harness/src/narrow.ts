export function isRecord(value: unknown): value is Record<string, unknown> {
  return typeof value === "object" && value !== null && !Array.isArray(value)
}

export function oneOf<T extends string>(
  values: readonly T[],
  value: unknown
): value is T {
  return values.some((v) => v === value)
}

export function at<T>(values: ArrayLike<T>, index: number): T {
  const value = values[index]
  if (value === undefined) {
    throw new RangeError(`no value at index ${index} of ${values.length}`)
  }
  return value
}

export function last<T>(values: ArrayLike<T>): T {
  return at(values, values.length - 1)
}

export function got<K, V>(map: ReadonlyMap<K, V>, key: K): V {
  const value = map.get(key)
  if (value === undefined) {
    throw new RangeError("no value for the map key")
  }
  return value
}

export function aborted(signal: AbortSignal): boolean {
  return signal.aborted
}

export function jsonString(text: string): string {
  const value: unknown = JSON.parse(text)
  if (typeof value !== "string") {
    throw new SyntaxError("expected a JSON string")
  }
  return value
}

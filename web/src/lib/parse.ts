import * as z from "zod/mini"

export function parseJson<T, F>(
  schema: z.ZodMiniType<T>,
  text: string | null | undefined,
  fallback: F
): T | F {
  if (text === null || text === undefined) return fallback
  let value: unknown
  try {
    value = JSON.parse(text)
  } catch {
    return fallback
  }
  const result = z.safeParse(schema, value)
  return result.success ? result.data : fallback
}

export function onlyUnknownMembers(
  issues: readonly z.core.$ZodIssue[]
): boolean {
  return issues.every(
    (issue) =>
      issue.code === "unrecognized_keys" ||
      (issue.code === "invalid_union" && issue.errors.some(onlyUnknownMembers))
  )
}

function memberAt(value: unknown, path: readonly PropertyKey[]): unknown {
  let at = value
  for (const key of path) {
    if (Array.isArray(at) && typeof key === "number") at = at[key]
    else if (isRecord(at) && typeof key === "string") at = at[key]
    else return undefined
  }
  return at
}

function dropUnknownMembers(
  value: unknown,
  issues: readonly z.core.$ZodIssue[],
  base: readonly PropertyKey[]
) {
  for (const issue of issues) {
    const path = [...base, ...issue.path]
    if (issue.code === "unrecognized_keys") {
      const target = memberAt(value, path)
      if (isRecord(target)) {
        for (const key of issue.keys) Reflect.deleteProperty(target, key)
      }
    } else if (issue.code === "invalid_union") {
      const branch = issue.errors.find(onlyUnknownMembers)
      if (branch !== undefined) dropUnknownMembers(value, branch, path)
    }
  }
}

export function parsePayload<T, F>(
  schema: z.ZodMiniType<T>,
  text: string | null | undefined,
  fallback: F
): T | F {
  if (text === null || text === undefined) return fallback
  let value: unknown
  try {
    value = JSON.parse(text)
  } catch {
    return fallback
  }
  const result = z.safeParse(schema, value)
  if (result.success) return result.data
  if (!onlyUnknownMembers(result.error.issues)) return fallback
  if (import.meta.env.DEV) {
    console.warn(
      "Stream payload has members the API document does not declare",
      result.error.issues.map((issue) => issue.path.map(String).join("."))
    )
  }
  dropUnknownMembers(value, result.error.issues, [])
  const known = z.safeParse(schema, value)
  return known.success ? known.data : fallback
}

export function isRecord(value: unknown): value is Record<string, unknown> {
  return typeof value === "object" && value !== null && !Array.isArray(value)
}

export function validItems<T>(item: z.ZodMiniType<T>) {
  return z.pipe(
    z.array(z.unknown()),
    z.transform((items) =>
      items.flatMap((value) => {
        const result = z.safeParse(item, value)
        return result.success ? [result.data] : []
      })
    )
  )
}

export function isOneOf<T extends string>(
  options: readonly T[],
  value: unknown
): value is T {
  return options.some((option) => option === value)
}

export function keysOf<K extends string>(record: Record<K, unknown>): K[] {
  return Object.keys(record).filter((key): key is K => key in record)
}

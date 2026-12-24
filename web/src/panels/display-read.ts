import type { Reducer } from "@/spec"

import { isReducer } from "./reducers"

export function oneOf<const T extends string>(
  value: unknown,
  allowed: readonly T[],
  fallback: T
): T {
  return optionalOneOf(value, allowed) ?? fallback
}

export function optionalOneOf<const T extends string>(
  value: unknown,
  allowed: readonly T[]
): T | undefined {
  return allowed.find((item) => item === value)
}

export function optionalNumber(value: unknown): number | undefined {
  return typeof value === "number" ? value : undefined
}

export function numberOr(value: unknown, fallback: number): number {
  return optionalNumber(value) ?? fallback
}

export function flag(value: unknown): boolean {
  return value === true
}

export function reducerOr(value: unknown, fallback: Reducer): Reducer {
  return isReducer(value) ? value : fallback
}

export function reducerList(value: unknown): Reducer[] {
  return Array.isArray(value) ? value.filter(isReducer) : []
}

export function optionalSortBy(value: unknown): "name" | Reducer | undefined {
  return value === "name" || isReducer(value) ? value : undefined
}

export function wireText(value: unknown): string {
  return String(value)
}

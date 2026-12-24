import { expect } from "vitest"

export function must<T>(value: T | undefined): T {
  expect(value).toBeDefined()
  if (value === undefined) throw new Error("expected a value")
  return value
}

export function defined<T>(value: T | undefined): asserts value is T {
  expect(value).toBeDefined()
}

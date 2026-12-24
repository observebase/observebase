import { expect } from "vitest"

export const anyString: unknown = expect.any(String)

export function matching(shape: object): unknown {
  return expect.objectContaining(shape)
}

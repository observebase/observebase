import { expect, it } from "vitest"

import { withOccurrenceKeys } from "./occurrence-keys"

it("gives equal items their own keys and keeps the order", () => {
  const items = ["a", "b", "a", "0:a"]
  const keyed = withOccurrenceKeys(items, (item) => item)
  expect(keyed.map(({ item }) => item)).toEqual(items)
  expect(keyed.map(({ key }) => key)).toEqual(["0:a", "0:b", "1:a", "0:0:a"])
})

it("keeps an item's key when another item comes before it", () => {
  const keyOf = (items: string[]) =>
    withOccurrenceKeys(items, (item) => item).find(({ item }) => item === "b")
      ?.key
  expect(keyOf(["a", "b"])).toBe(keyOf(["c", "a", "b"]))
})

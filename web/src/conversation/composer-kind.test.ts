import { expect, it } from "vitest"

import { signalKindOf } from "./composer-kind"

it.each([
  ["", "search"],
  ["error rate of checkout", "search"],
  ["whichever errors", "search"],
  ["error rate of checkout?", "auto"],
  ["Which service has the highest p95 latency", "auto"],
  [" why is checkout slow", "auto"],
])("reads %j as %s", (text, kind) => {
  expect(signalKindOf(text)).toBe(kind)
})

import { expect, it } from "vitest"

import { deletedWithUser } from "./personal-items"

it.each([
  [
    2,
    1,
    0,
    "Also deletes 2 dashboards and 1 observation in their My Dashboards.",
  ],
  [
    1200,
    3,
    2,
    "Also deletes 1,200 dashboards, 3 observations and 2 saved searches in their My Dashboards.",
  ],
  [0, 0, 0, null],
])("%i, %i and %i reads %s", (dashboards, observations, saved, want) => {
  expect(
    deletedWithUser({ dashboards, observations, saved_searches: saved })
  ).toBe(want)
})

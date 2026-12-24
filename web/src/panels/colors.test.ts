import { expect, it } from "vitest"

import { hashSlot, serviceSlots } from "./colors"

const eight = Array.from(
  { length: 8 },
  (_, index) => `service-${String(index)}`
)

it("gives up to eight services different colours", () => {
  expect(new Set(serviceSlots(eight).values()).size).toBe(8)
})

it("gives the same services the same colours in any order", () => {
  expect(serviceSlots([...eight].reverse())).toEqual(serviceSlots(eight))
})

it("keeps a service on its own colour when no other service needs it", () => {
  expect(serviceSlots(["checkout", "checkout"]).get("checkout")).toBe(
    hashSlot("checkout")
  )
})

it("still colours a ninth service", () => {
  expect(serviceSlots([...eight, "service-8"]).size).toBe(9)
})

it("moves only the services that share a colour", () => {
  const services = ["checkout", "load-generator", ...eight.slice(0, 4)]
  const slots = serviceSlots(services)
  const preferred = new Set(services.map(hashSlot))
  const kept = services.filter((name) => slots.get(name) === hashSlot(name))
  expect(kept).toHaveLength(preferred.size)
})

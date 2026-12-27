import { afterEach, expect, it, vi } from "vitest"

import { componentSchemas } from "@/api/schema.zod.gen"
import { fixture } from "@/test/api-fixtures"
import { testQueryClient } from "@/test/render"
import { editor as person, fakeApi } from "@/test/signed-in"

import { openPage, viewPage } from "./kept-pages"

const observation = fixture(componentSchemas.Observation, {
  id: "o1",
  title: "Checkout",
  blocks: [],
})

afterEach(() => vi.restoreAllMocks())

it("keeps a page that is opened again while the last visit still ends", async () => {
  fakeApi({ "GET /auth/session": { authenticated: true, principal: person } })
  const client = testQueryClient()
  const open = () => openPage(observation, person.id, client)
  const first = open()
  const leaveFirst = viewPage(first, vi.fn())
  leaveFirst()
  const second = open()
  await first.session.flush()
  await Promise.resolve()
  const leaveSecond = viewPage(second, vi.fn())
  expect(second.session.editor.isDestroyed).toBe(false)
  expect(second).toBe(first)

  leaveSecond()
  await vi.waitFor(() => expect(second.session.editor.isDestroyed).toBe(true))
})

import { screen } from "@testing-library/react"
import { afterEach, describe, expect, it, vi } from "vitest"

import { componentSchemas } from "@/api/schema.zod.gen"
import { fixture } from "@/test/api-fixtures"
import { fakeApi, renderSignedIn } from "@/test/signed-in"

import type { ScopeDraft } from "./scope"
import { ScopeBar } from "./scope-bar"

function screenWidth(width: number) {
  const real = window.matchMedia.bind(window)
  vi.spyOn(window, "matchMedia").mockImplementation((query) => {
    const max = /max-width:\s*(\d+)px/.exec(query)
    return Object.defineProperty(real(query), "matches", {
      value: max === null ? false : width <= Number(max[1]),
    })
  })
}

const draft: ScopeDraft = {
  from: "now-1h",
  to: "now",
  timeZone: "UTC",
  asOf: null,
  datasourceUids: [],
  services: [],
}

function serveDown() {
  fakeApi({
    "GET /datasources": {
      datasources: [
        fixture(componentSchemas.DatasourceStatus, {
          uid: "es",
          type: "elasticsearch",
          name: "Elasticsearch",
          health_state: "failing",
          failure_kind: "transient",
        }),
      ],
    },
  })
}

function renderBar() {
  return renderSignedIn(
    <ScopeBar value={draft} onChange={vi.fn()} editable admin={false} />
  )
}

afterEach(() => {
  vi.restoreAllMocks()
})

describe("the scope bar's health warning", () => {
  it("sits on its own line under the chips on a phone", async () => {
    screenWidth(390)
    serveDown()
    await renderBar()
    const warning = await screen.findByText("Elasticsearch unreachable")
    expect(warning.closest(".overflow-x-auto")).toBeNull()
    expect(warning.closest("[aria-label='Scope of this chat']")).not.toBeNull()
  })

  it("stays in the chip row on a wide screen", async () => {
    screenWidth(1440)
    serveDown()
    await renderBar()
    const warning = await screen.findByText("Elasticsearch unreachable")
    expect(warning.closest(".flex-wrap")).not.toBeNull()
  })
})

import { screen, waitFor } from "@testing-library/react"
import { afterEach, describe, expect, it, vi } from "vitest"

import { componentSchemas } from "@/api/schema.zod.gen"
import { fixture } from "@/test/api-fixtures"
import { editor, fakeApi, renderSignedIn } from "@/test/signed-in"

import { ModelControl } from "./composer-parts"

vi.mock("@/lib/scoped-storage", () => ({
  scopedKey: (base: string) => `${base}:u1`,
}))

afterEach(() => {
  localStorage.clear()
})

const agentOn = fixture(componentSchemas.AgentInfo, {
  available: true,
  model: "m1",
  models: ["m1", "m2"],
  effort: "high",
})

const catalogue = fixture(componentSchemas.ModelCatalogue, {
  default_model: "anthropic/m1",
  models: [
    fixture(componentSchemas.ModelEntry, {
      id: "anthropic/m1",
      provider: "anthropic",
      model: "m1",
      label: "M1",
      efforts: ["low", "high"],
      default_effort: "high",
      priced: true,
    }),
  ],
})

function me(builtinAgent: boolean) {
  return fixture(componentSchemas.Me, {
    ...editor,
    builtin_agent: builtinAgent,
    studio: builtinAgent,
  })
}

describe("the model picker", () => {
  it("shows the model when the built-in agent is on", async () => {
    fakeApi({
      "GET /me": me(true),
      "GET /agent": agentOn,
      "GET /models": catalogue,
    })
    await renderSignedIn(<ModelControl compact={false} />)
    expect(
      await screen.findByRole("button", { name: "Model: M1, effort High" })
    ).toBeInTheDocument()
  })

  it("is gone and asks for no models when the built-in agent is off", async () => {
    const api = fakeApi({
      "GET /me": me(false),
      "GET /agent": agentOn,
      "GET /models": catalogue,
    })
    await renderSignedIn(<ModelControl compact={false} />)
    await waitFor(() => expect(api.sent("GET", "/me")).toHaveLength(1))
    await waitFor(() => expect(api.sent("GET", "/agent")).toHaveLength(1))
    await new Promise((resolve) => setTimeout(resolve, 50))
    expect(screen.queryByRole("button", { name: /^Model:/ })).toBeNull()
    expect(api.sent("GET", "/models")).toHaveLength(0)
  })
})

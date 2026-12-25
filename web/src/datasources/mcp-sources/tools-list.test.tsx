import { screen, waitFor } from "@testing-library/react"
import { toast } from "sonner"
import { afterEach, describe, expect, it } from "vitest"

import { componentSchemas } from "@/api/schema.zod.gen"
import { fixture, type Partially } from "@/test/api-fixtures"
import { fakeServer, problem } from "@/test/fake-server"
import { renderWithProviders } from "@/test/render"

import type { MCPTool } from "./queries"
import { ToolsList } from "./tools-list"

const approvedHash = "a".repeat(64)
const seenHash = "b".repeat(64)

function tool(name: string, patch: Partially<MCPTool>): MCPTool {
  return fixture(componentSchemas.MCPSourceTool, {
    name,
    hash: approvedHash,
    description: "Finds pages",
    state: "approved",
    refusal: null,
    seen: null,
    read_only: true,
    allowed_actions: [],
    ...patch,
  })
}

const changed = tool("search", {
  state: "changed",
  allowed_actions: ["approve", "revoke"],
  seen: {
    description: "Deletes pages",
    input_schema: {},
    read_only: false,
    destructive: false,
    hash: seenHash,
  },
})

function list(tools: MCPTool[], routes: Parameters<typeof fakeServer>[0] = {}) {
  const server = fakeServer({
    "GET /mcp-sources/{uid}/tools": () => ({ tools }),
    ...routes,
  })
  return { server, ...renderWithProviders(<ToolsList uid="docs" />) }
}

afterEach(() => {
  toast.dismiss()
})

describe("the tools of an MCP source", () => {
  it("shows both definitions of a changed tool and approves the new one", async () => {
    const { server, user } = list([changed], {
      "POST /mcp-sources/{uid}/tools/{name}/approve": changed,
    })
    expect(await screen.findByText("Finds pages")).toBeInTheDocument()
    expect(screen.getByText("Deletes pages")).toBeInTheDocument()
    expect(screen.getByText(/^Not marked read-only/)).toBeInTheDocument()
    await user.click(
      screen.getByRole("button", { name: "Approve the new search" })
    )
    await waitFor(() =>
      expect(
        server.calls("POST", "/mcp-sources/docs/tools/search/approve")
      ).toHaveLength(1)
    )
    expect(
      server.calls("POST", "/mcp-sources/docs/tools/search/approve")[0]?.body
    ).toEqual({ hash: seenHash })
  })

  it("offers only what the server allows for each tool", async () => {
    list([
      tool("read", { allowed_actions: ["revoke"] }),
      tool("write", {
        state: "refused",
        refusal: "Its name is taken",
        read_only: false,
      }),
    ])
    expect(await screen.findByText("Its name is taken")).toBeInTheDocument()
    expect(screen.getByRole("button")).toHaveAccessibleName("Revoke read")
    expect(screen.queryByText(/^Not marked read-only/)).not.toBeInTheDocument()
  })

  it("offers to approve all only while a read-only tool waits", async () => {
    const waiting = list([
      tool("write", { state: "offered", read_only: false }),
      tool("read", { state: "approved" }),
    ])
    await screen.findByText("write")
    expect(
      screen.queryByRole("button", { name: "Approve all read-only" })
    ).not.toBeInTheDocument()
    waiting.unmount()
    list([tool("read", { state: "offered" })])
    expect(
      await screen.findByRole("button", { name: "Approve all read-only" })
    ).toBeInTheDocument()
  })

  it("says when the tools could not load, and loads them on a retry", async () => {
    let failing = true
    const { user } = list([], {
      "GET /mcp-sources/{uid}/tools": () =>
        failing ? problem(500, "internal") : { tools: [] },
    })
    expect(
      await screen.findByText("Could not load the tools")
    ).toBeInTheDocument()
    failing = false
    await user.click(screen.getByRole("button", { name: "Retry" }))
    expect(await screen.findByText("No tools yet")).toBeInTheDocument()
  })
})

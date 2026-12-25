import { describe, expect, it } from "vitest"

import { componentSchemas } from "@/api/schema.zod.gen"
import { maxNodes } from "@/panels/nodeGraph/graph-model"
import { fixture } from "@/test/api-fixtures"

import { serviceGraph } from "./map-model"

function chain(length: number) {
  return fixture(componentSchemas.SavedServiceMap, {
    services: Array.from({ length }, (_, index) => ({
      id: `id-${String(index)}`,
      name: `service-${String(index)}`,
      owner: null,
      links: [],
    })),
    dependencies: Array.from({ length: length - 1 }, (_, index) => ({
      caller_id: `id-${String(index)}`,
      callee_id: `id-${String(index + 1)}`,
      datasource_uids: ["tempo"],
      first_seen_at: "2026-12-01T10:00:00Z",
      last_seen_at: "2026-12-20T10:00:00Z",
    })),
    truncated: false,
  })
}

describe("serviceGraph", () => {
  it("counts the calls each service makes and gets", () => {
    const graph = serviceGraph(chain(3), (uid) => uid)
    expect(graph.nodes[1]?.details).toEqual([
      { name: "Calls", text: "1" },
      { name: "Called by", text: "1" },
    ])
    expect(graph.note).toBeNull()
  })

  it("draws no more services than the graph can hold, and says so", () => {
    const graph = serviceGraph(chain(maxNodes + 5), (uid) => uid)
    expect(graph.nodes).toHaveLength(maxNodes)
    expect(graph.edges).toHaveLength(maxNodes - 1)
    expect(graph.note).toBe(
      `Showing ${String(maxNodes)} services with the calls seen most recently.`
    )
  })
})

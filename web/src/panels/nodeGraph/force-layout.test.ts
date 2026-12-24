import { describe, expect, it } from "vitest"

import { forceLayout } from "./force-layout"

const area = { width: 800, height: 600, seed: 7 }

function ring(count: number) {
  const nodes = Array.from({ length: count }, (_, i) => ({
    id: `n${String(i)}`,
    title: `node ${String(i)}`,
  }))
  const edges = nodes.map((node, i) => ({
    source: node.id,
    target: `n${String((i + 1) % count)}`,
  }))
  return { nodes, edges }
}

function distance(
  layout: ReturnType<typeof forceLayout>,
  a: string,
  b: string
): number {
  const from = layout.get(a)
  const to = layout.get(b)
  if (!from || !to) return Number.NaN
  return Math.hypot(from.x - to.x, from.y - to.y)
}

describe("force layout", () => {
  it("places nothing for no nodes and one node in the middle", () => {
    expect(forceLayout([], [], area).size).toBe(0)
    expect(forceLayout([{ id: "a", title: "a" }], [], area).get("a")).toEqual({
      x: 400,
      y: 300,
    })
  })

  it("ignores self loops, repeated edges and edges to unknown nodes", () => {
    const nodes = [
      { id: "a", title: "a" },
      { id: "b", title: "b" },
    ]
    const plain = forceLayout(nodes, [{ source: "a", target: "b" }], area)
    const noisy = forceLayout(
      nodes,
      [
        { source: "a", target: "b" },
        { source: "b", target: "a" },
        { source: "a", target: "a" },
        { source: "a", target: "ghost" },
      ],
      area
    )
    expect(noisy).toEqual(plain)
  })

  it("lays out a large graph through the tree, the same way for one seed", () => {
    const { nodes, edges } = ring(240)
    const first = forceLayout(nodes, edges, area)
    expect(first.size).toBe(240)
    expect(
      [...first.values()].every(
        ({ x, y }) => Number.isFinite(x) && Number.isFinite(y)
      )
    ).toBe(true)
    expect(forceLayout(nodes, edges, area)).toEqual(first)
    expect(forceLayout(nodes, edges, { ...area, seed: 8 })).not.toEqual(first)
    const neighbours =
      nodes.reduce(
        (sum, node, i) =>
          sum + distance(first, node.id, `n${String((i + 1) % 240)}`),
        0
      ) / 240
    const strangers =
      nodes.reduce(
        (sum, node, i) =>
          sum + distance(first, node.id, `n${String((i + 120) % 240)}`),
        0
      ) / 240
    expect(neighbours).toBeLessThan(strangers)
  })
})

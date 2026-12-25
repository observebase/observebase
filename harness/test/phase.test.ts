import { describe, expect, it } from "bun:test"
import { isSave, offersWrite, readsData, sweepTools } from "../src/phase"

describe("tool phases", () => {
  it.each([
    ["create_dashboard", true],
    ["update_dashboard", true],
    ["update_panels", true],
    ["import_grafana_dashboard", true],
    ["save_answer", true],
    ["save_result", true],
    ["create_observation", false],
    ["query_range", false],
  ])("treats %s as a save: %p", (tool, want) => {
    expect(isSave(tool)).toBe(want)
  })

  it.each([
    ["query_range", true],
    ["measure_aggregate", true],
    ["get_trace", true],
    ["call_mcp_tool", true],
    ["list_metrics", false],
    ["read_series", false],
    ["save_answer", false],
  ])("treats %s as reading data: %p", (tool, want) => {
    expect(readsData(tool)).toBe(want)
  })

  it("keeps the sweep's tool to itself", () => {
    expect([...sweepTools]).toEqual(["read_series"])
  })

  it("offers a write only for a tool marked not read-only that is not a save", () => {
    const spec = (name: string, readOnly?: boolean) => ({
      name,
      description: "",
      inputSchema: {},
      ...(readOnly === undefined ? {} : { readOnly }),
    })
    expect(offersWrite([spec("pin_observation", false)])).toBe(true)
    expect(offersWrite([spec("save_answer", false)])).toBe(false)
    expect(offersWrite([spec("react", false), spec("unreact", false)])).toBe(
      false
    )
    expect(offersWrite([spec("propose_action", false)])).toBe(false)
    expect(offersWrite([spec("list_metrics"), spec("x", true)])).toBe(false)
  })
})

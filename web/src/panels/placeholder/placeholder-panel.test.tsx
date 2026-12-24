import { screen } from "@testing-library/react"
import { describe, expect, it } from "vitest"

import { renderStatic } from "@/test/panel-render"

describe("placeholder panel", () => {
  it.each([
    [undefined, null],
    ["worldmap", "Grafana panel type: worldmap"],
  ])(
    "explains why a panel was not converted, from %s",
    async (sourceType, line) => {
      await renderStatic({
        id: "p1",
        type: "placeholder",
        title: "Old",
        gridPos: { x: 0, y: 0, w: 6, h: 6 },
        reason: "This Grafana panel has no Observebase equivalent.",
        ...(sourceType === undefined ? {} : { sourceType }),
      })
      expect(
        screen.getByText("This Grafana panel has no Observebase equivalent.")
      ).toBeInTheDocument()
      if (line === null)
        expect(screen.queryByText(/Grafana panel type/)).toBeNull()
      else expect(screen.getByText(line)).toBeInTheDocument()
    }
  )
})

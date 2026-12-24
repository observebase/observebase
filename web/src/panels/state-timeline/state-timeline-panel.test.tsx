import { fireEvent, screen } from "@testing-library/react"
import { describe, expect, it } from "vitest"

import type { DataPanel } from "@/spec"
import {
  bool,
  dataPanel,
  frame,
  series,
  str,
  time,
  times,
} from "@/test/panel-frames"
import {
  hitAt,
  renderPanel,
  preparePanelEnvironment,
} from "@/test/panel-render"

preparePanelEnvironment()

const states = [
  frame(
    [
      time(times(5)),
      str("api", ["up", "up", "down", "down", "up"]),
      bool("healthy", [true, true, false, null, true]),
    ],
    { name: "svc" }
  ),
  series({ job: "web" }, [1, 1, 2, 3, 3]),
]

function timeline(
  type: "state-timeline" | "status-history",
  extra: Partial<DataPanel> = {}
) {
  return dataPanel(type, {
    datasource: "pg",
    mappings: [
      { value: "down", text: "Down", color: "critical" },
      { value: "up", text: "Up", color: "ok" },
    ],
    ...extra,
  })
}

function root(container: HTMLElement) {
  return container.querySelector<HTMLElement>("[data-rows]")
}

describe("state timeline and status history panels", () => {
  it("draws a row per field with merged states and a legend of states", async () => {
    const { view } = await renderPanel(timeline("state-timeline"), states)
    expect(screen.getByRole("img")).toHaveAccessibleName(
      "3 rows of states over time"
    )
    expect(root(view.container)?.dataset.rows).toBe("3")
    const legend = screen.getByRole("group", { name: "Series" })
    expect(legend).toHaveTextContent("Down")
    expect(legend).toHaveTextContent("Up")
  })

  it("draws one cell per sample in status history", async () => {
    const { view } = await renderPanel(
      timeline("status-history", {
        display: { columnWidth: 0.8, showValues: "always" },
      }),
      states
    )
    expect(
      Number(root(view.container)?.dataset.segments)
    ).toBeGreaterThanOrEqual(14)
  })

  it.each<
    [
      string,
      "state-timeline" | "status-history",
      Record<string, unknown>,
      Partial<DataPanel>,
    ]
  >([
    [
      "unmerged values shown always, aligned right",
      "state-timeline",
      { mergeValues: false, showValues: "always", alignValue: "right" },
      {},
    ],
    [
      "values never shown with tall rows",
      "state-timeline",
      { showValues: "never", rowHeight: 0.5, alignValue: "left" },
      {},
    ],
    [
      "thresholds for numbers",
      "state-timeline",
      { legend: "right", legendMode: "table", legendWidth: 120 },
      {
        thresholds: [{ color: "ok" }, { value: 2, color: "warning" }],
        colorMode: "thresholds",
      },
    ],
    [
      "no legend or tooltip",
      "status-history",
      { legend: "hidden", tooltip: "hidden" },
      {},
    ],
    [
      "a scheme",
      "status-history",
      { rowHeight: 0.9 },
      { colorMode: "scheme", colorScheme: "magma" },
    ],
  ])(
    "draws %s",
    async (_name, type, display, extra) => {
      const { view } = await renderPanel(
        timeline(type, { display, ...extra }),
        states
      )
      expect(root(view.container)).toBeInTheDocument()
    },
    20_000
  )

  it("pages through rows", async () => {
    const { user } = await renderPanel(
      timeline("state-timeline", { display: { perPage: 2 } }),
      states
    )
    expect(screen.getByText("Page 1 of 2")).toBeInTheDocument()
    expect(screen.getByRole("button", { name: "Previous page" })).toBeDisabled()
    await user.click(screen.getByRole("button", { name: "Next page" }))
    expect(screen.getByText("Page 2 of 2")).toBeInTheDocument()
    await user.click(screen.getByRole("button", { name: "Previous page" }))
    expect(screen.getByText("Page 1 of 2")).toBeInTheDocument()
  })

  it("shows the hovered state in a tooltip", async () => {
    await renderPanel(
      timeline("state-timeline", {
        display: {
          tooltip: "all",
          tooltipSort: "asc",
          tooltipMaxWidth: 300,
          tooltipMaxHeight: 200,
        },
      }),
      states
    )
    const svg = screen.getByRole("img")
    fireEvent.pointerMove(svg, { clientX: 20, clientY: 10 })
    expect(screen.getByRole("tooltip")).toHaveTextContent(/apiDown/)
    fireEvent.pointerLeave(svg)
    expect(screen.queryByRole("tooltip")).toBeNull()
  })

  it("draws no chart when no field has states", async () => {
    await renderPanel(timeline("state-timeline"), [frame([str("x", ["a"])])])
    expect(screen.queryByRole("img")).toBeNull()
  })

  it("publishes segment anchors", async () => {
    const { store } = await renderPanel(timeline("state-timeline"), states)
    expect(
      await hitAt("state-timeline", store, { x: 100, y: 20 })
    ).not.toBeUndefined()
  })
})

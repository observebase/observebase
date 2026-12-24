import { screen, within } from "@testing-library/react"
import { describe, expect, it, vi } from "vitest"

import { dataPanel, frame, num, str, t0, time } from "@/test/panel-frames"
import {
  hitAt,
  renderPanel,
  renderRouted,
  preparePanelEnvironment,
} from "@/test/panel-render"

import { createFieldResolver } from "../field-config"
import { must } from "../must"
import { prepareFrames } from "../transforms"
import { keptHeights, logWindow, rowOffsets } from "./log-window"
import { columnTemplate, LogsView } from "./logs-panel"
import {
  dedupKey,
  formatLogTime,
  logLevel,
  logsDisplay,
  messageTokens,
  prettifyMessage,
  type LogEntry,
} from "./logs-model"

preparePanelEnvironment()

const api = frame(
  [
    time([t0, t0 + 1000, t0 + 2000]),
    str("line", [
      "user=1 status=500 ERROR failed",
      "user=2 status=200 ok",
      '{"a":1,"b":"x"}',
    ]),
    str("level", ["error", "info", "warn"]),
  ],
  { labels: { app: "api", env: "prod" } }
)

const web = frame(
  [
    time([t0 + 3000]),
    str("body", ["request 42 done"]),
    num("severityNumber", [17]),
  ],
  {
    labels: { app: "web", env: "prod" },
  }
)

const streams = [api, web]

function logs(display: Record<string, unknown> = {}) {
  return dataPanel("logs", { datasource: "pg", display })
}

function lines() {
  return within(
    screen.getByRole("list", { name: "Panel log lines" })
  ).getAllByRole("listitem")
}

function messages() {
  return lines().map(
    (line) => line.querySelector("[data-logs-message]")?.textContent
  )
}

describe("logs panel", () => {
  it("lists lines newest first with time, level, labels and the labels they share", async () => {
    await renderPanel(
      logs({ showTime: true, showLabels: true, showCommonLabels: true }),
      streams
    )
    expect(messages()).toEqual([
      "request 42 done",
      '{"a":1,"b":"x"}',
      "user=2 status=200 ok",
      "user=1 status=500 ERROR failed",
    ])
    const first = must(lines()[0])
    expect(first).toHaveAttribute("data-level", "error")
    expect(first).toHaveTextContent("2026-11-21 10:00:03")
    expect(first.querySelector("[data-logs-labels]")).toHaveTextContent(
      "app=web"
    )
    expect(lines()[1]?.querySelector("[data-logs-level]")).toHaveTextContent(
      "Warning"
    )
    expect(screen.getByText("env=prod")).toBeInTheDocument()
  })

  it("lists the oldest first and hides the labels when asked", async () => {
    await renderPanel(
      logs({ order: "oldest", showLabels: true, showAttributes: false }),
      streams
    )
    expect(messages()[0]).toBe("user=1 status=500 ERROR failed")
    expect(document.querySelector("[data-logs-labels]")).toBeNull()
  })

  it.each([
    ["exact", ["a 1", "a 1", "a 2"], ["a 2", "a 1"], 2],
    ["numbers", ["a 1", "a 2", "a 3"], ["a 3"], 3],
    ["signature", ["a 1", "b 2", "c-3"], ["c-3", "b 2"], 2],
  ])("folds repeated lines by %s", async (dedup, texts, shown, repeats) => {
    const wire = frame([time(texts.map((_, i) => t0 + i)), str("line", texts)])
    await renderPanel(logs({ dedup }), [wire])
    expect(messages()).toEqual(shown)
    expect(
      screen.getByText(`Repeated ${String(repeats)} times`)
    ).toBeInTheDocument()
  })

  it("opens a line's details inline, with JSON fields expanded", async () => {
    const { user } = await renderPanel(logs({ details: true }), streams)
    const button = must(lines()[1]?.querySelector("button") ?? undefined)
    await user.click(button)
    expect(button).toHaveAttribute("aria-expanded", "true")
    const details = must(lines()[1]?.querySelector("dl") ?? undefined)
    expect(within(details).getByText("line.b")).toBeInTheDocument()
    expect(within(details).getByText("prod")).toBeInTheDocument()
    await user.click(button)
    expect(lines()[1]?.querySelector("dl")).toBeNull()
  })

  it("opens a line's details in a sidebar", async () => {
    const { user } = await renderPanel(
      logs({ details: true, detailsMode: "sidebar" }),
      streams
    )
    const button = must(lines()[0]?.querySelector("button") ?? undefined)
    await user.click(button)
    expect(
      within(
        screen.getByRole("complementary", { name: "Log line details" })
      ).getByText("severityNumber")
    ).toBeInTheDocument()
    await user.click(button)
    expect(screen.queryByRole("complementary")).toBeNull()
  })

  it("moves between lines with j and k", async () => {
    const { user } = await renderPanel(logs({ details: true }), streams)
    const buttons = lines().map((line) => must(line.querySelector("button")))
    buttons[0]?.focus()
    await user.keyboard("j")
    expect(buttons[1]).toHaveFocus()
    await user.keyboard("k")
    expect(buttons[0]).toHaveFocus()
    await user.keyboard("{Control>}j{/Control}x")
    expect(buttons[0]).toHaveFocus()
  })

  it("highlights keys, numbers, strings and levels and prettifies JSON", async () => {
    await renderPanel(logs({ highlight: true, prettify: true }), [
      frame([
        time([t0, t0 + 1]),
        str("line", ['user="ann" n=5 empty= ERROR x', '{"a":1}']),
      ]),
    ])
    expect(messages()).toEqual([
      '{\n  "a": 1\n}',
      'user="ann" n=5 empty= ERROR x',
    ])
    expect(
      lines()[1]?.querySelectorAll("[data-logs-message] span").length
    ).toBeGreaterThan(5)
  })

  it("lets a reader change order, wrapping, time and deduplication", async () => {
    const { user } = await renderPanel(
      logs({ controls: true, showTime: true }),
      [frame([time([t0, t0 + 1]), str("line", ["a 1", "a 2"])])]
    )
    const bar = screen.getByRole("toolbar", { name: "Log controls" })
    await user.click(within(bar).getByRole("checkbox", { name: "Show time" }))
    expect(document.querySelector("time")).toBeNull()
    await user.click(within(bar).getByRole("checkbox", { name: "Wrap lines" }))
    expect(
      within(bar).getByRole("checkbox", { name: "Wrap lines" })
    ).toBeChecked()
    await user.click(within(bar).getByRole("combobox", { name: "Order" }))
    await user.click(
      await screen.findByRole("option", { name: "Oldest first" })
    )
    expect(messages()).toEqual(["a 1", "a 2"])
    await user.click(
      within(bar).getByRole("combobox", { name: "Deduplication" })
    )
    await user.click(
      await screen.findByRole("option", { name: "Ignore numbers" })
    )
    expect(messages()).toEqual(["a 1"])
  })

  it("builds a line from chosen fields and labels", async () => {
    await renderPanel(logs({ lineFields: ["level", "app", "missing"] }), [api])
    expect(messages()[0]).toBe("warn api")
  })

  it("shows nanosecond times in a small font", async () => {
    await renderPanel(
      logs({ showTime: true, timePrecision: "ns", fontSize: "small" }),
      [frame([time([t0 + 0.5]), str("line", ["x"])])]
    )
    expect(must(lines()[0])).toHaveTextContent("10:00:00.000500000")
  })

  it("windows long logs and says how many lines it shows", async () => {
    const count = 1200
    await renderPanel(logs({ order: "oldest" }), [
      frame([
        time(Array.from({ length: count }, (_, i) => t0 + i)),
        str(
          "line",
          Array.from({ length: count }, (_, i) => `line ${String(i)}`)
        ),
      ]),
    ])
    expect(
      screen.getByText("Showing the oldest 1,000 lines.")
    ).toBeInTheDocument()
    expect(lines().length).toBeLessThan(100)
    expect(lines()[0]).toHaveAttribute("aria-setsize", "1000")
  })

  it("anchors a line by its key, time, text and labels", async () => {
    const { store } = await renderPanel(logs(), streams)
    expect(await hitAt("logs", store, { x: 5, y: 5 })).toEqual(
      expect.objectContaining({
        kind: "log_line",
        quote: "request 42 done",
        series: { app: "web" },
      })
    )
  })
})

describe("logs view", () => {
  const panel = logs()
  const frames = prepareFrames(panel, streams)
  const fields = createFieldResolver(panel)
  const display = logsDisplay({ details: true, showTime: false })

  it("sorts by a column, hides levels and marks lines for the logs page", async () => {
    const onSelectedChange = vi.fn()
    const onModel = vi.fn()
    const { user } = await renderRouted(
      <LogsView
        panelTitle="Explore"
        frames={frames}
        fields={fields}
        zone="UTC"
        display={display}
        width={800}
        height={400}
        columns={["level"]}
        columnSort={{ name: "level", direction: "asc" }}
        hiddenLevels={new Set(["info"])}
        isMarked={(entry: LogEntry) => entry.message === "request 42 done"}
        isNew={(entry: LogEntry) => entry.level?.kind === "warning"}
        newSince={{
          isFirst: (entry: LogEntry) => entry.level?.kind === "warning",
          label: "New since you looked",
        }}
        selectedKey={null}
        onSelectedChange={onSelectedChange}
        detailActions={() => <button type="button">Filter</button>}
        onModel={onModel}
      />
    )
    const list = within(screen.getByRole("list", { name: "Explore log lines" }))
    const columns = list
      .getAllByRole("listitem")
      .map((line) => line.querySelector("[data-logs-column]")?.textContent)
    expect(columns).toEqual(["", "error", "warn"])
    expect(
      screen.getByRole("separator", { name: "New since you looked" })
    ).toBeInTheDocument()
    expect(list.getByText("Selected line")).toBeInTheDocument()
    expect(list.getByText(", new")).toBeInTheDocument()
    await user.click(must(list.getAllByRole("button")[1]))
    expect(onSelectedChange).toHaveBeenCalledWith(
      expect.objectContaining({ streamLabels: { app: "api", env: "prod" } })
    )
    expect(onModel).toHaveBeenCalledWith(
      expect.objectContaining({ entries: expect.any(Array) as unknown })
    )
  })
})

describe("log helpers", () => {
  it.each([
    ["ERR", { word: "Error", kind: "error" }],
    ["notice", { word: "Info", kind: "info" }],
    ["fatal", { word: "Critical", kind: "error" }],
    ["unknown", { word: "Other", kind: "other", raw: "unknown" }],
    ["custom", { word: "Custom", kind: "other" }],
    ["  ", null],
    [null, null],
  ])("reads the level %s", (value, level) => {
    expect(logLevel(value)).toEqual(level)
  })

  it.each([
    ["none", "a1 b2", "a1 b2"],
    ["numbers", "took 1.5s at 10", "took #s at #"],
    ["signature", "a=1, b=2", "=, ="],
  ] as const)("keys %s deduplication", (strategy, message, key) => {
    expect(dedupKey(strategy, message)).toBe(key)
  })

  it("splits a message into tokens", () => {
    expect(messageTokens('k=v n=1.5 s="a b" e= WARN')).toEqual([
      { kind: "key", text: "k" },
      { kind: "text", text: "=" },
      { kind: "text", text: "v" },
      { kind: "text", text: " " },
      { kind: "key", text: "n" },
      { kind: "text", text: "=" },
      { kind: "number", text: "1.5" },
      { kind: "text", text: " " },
      { kind: "key", text: "s" },
      { kind: "text", text: "=" },
      { kind: "string", text: '"a b"' },
      { kind: "text", text: " " },
      { kind: "key", text: "e" },
      { kind: "text", text: "=" },
      { kind: "text", text: " " },
      { kind: "level", text: "WARN" },
    ])
  })

  it("leaves text that is not JSON as it is", () => {
    expect(prettifyMessage("{broken")).toBe("{broken")
    expect(prettifyMessage("plain")).toBe("plain")
  })

  it("formats times to the millisecond or nanosecond", () => {
    expect(formatLogTime(t0, "ms", "UTC")).toBe("2026-11-21 10:00:00.000")
    expect(formatLogTime(t0 + 0.25, "ns", "UTC")).toBe(
      "2026-11-21 10:00:00.000250000"
    )
  })

  it("lays out a window of rows from measured heights", () => {
    const offsets = rowOffsets(["a", "b", "c"], new Map([["b", 100]]))
    expect(offsets).toEqual([0, 28, 128, 156])
    expect(
      logWindow({ offsets, scrollTop: 30, viewport: 50, overscan: 0 })
    ).toEqual({ start: 1, end: 2, before: 28, after: 28 })
    expect(
      logWindow({ offsets: [0], scrollTop: 0, viewport: 50, overscan: 1 })
    ).toEqual({ start: 0, end: 0, before: 0, after: 0 })
  })

  it("keeps measured heights only for live rows", () => {
    const current = new Map([["a", 10]])
    expect(keptHeights(current, new Map([["a", 10]]), new Set(["a"]))).toBe(
      current
    )
    expect([
      ...keptHeights(current, new Map([["b", 20]]), new Set(["b"])),
    ]).toEqual([["b", 20]])
  })

  it("lays out the line columns", () => {
    expect(
      columnTemplate({ showTime: true, levelColumn: false, count: 2 })
    ).toBe(
      "176px minmax(3rem,100px) minmax(3rem,100px) minmax(min(14rem,40%),1fr)"
    )
  })
})

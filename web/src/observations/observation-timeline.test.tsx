import { screen, within } from "@testing-library/react"
import { describe, expect, it, vi } from "vitest"

import { componentSchemas } from "@/api/schema.zod.gen"
import { fixture, type Partially } from "@/test/api-fixtures"
import { fakeApi, problem, renderSignedIn } from "@/test/signed-in"

import { catchUp, type TimelineEntry } from "./catch-up"
import { ObservationTimeline } from "./observation-timeline"

let count = 0

function entry(
  kind: TimelineEntry["kind"],
  at: string,
  patch: Partially<TimelineEntry> = {}
): TimelineEntry {
  count += 1
  return fixture(componentSchemas.ObservationTimelineEntry, {
    id: `e${count}`,
    kind,
    at: `2026-12-01T${at}:00Z`,
    text: `${kind} at ${at}`,
    outcome: null,
    severity: null,
    service: null,
    alert_id: null,
    run_id: null,
    actor: null,
    ...patch,
  })
}

const incident = [
  entry("message", "10:40", { text: "Rolling back" }),
  entry("alert_resolved", "10:30", { alert_id: "a1", text: "Slow checkout" }),
  entry("finding", "10:20", { run_id: "r1", text: "A bad deploy" }),
  entry("verdict", "10:15", { alert_id: "a2", outcome: "act_now" }),
  entry("alert_opened", "10:10", {
    alert_id: "a2",
    severity: "critical",
    text: "High error rate",
  }),
  entry("deploy", "10:05", { text: "Payments v3" }),
  entry("alert_opened", "10:00", { alert_id: "a1", text: "Slow checkout" }),
  entry("deploy", "09:50", { text: "Checkout v2" }),
]

const observation = fixture(componentSchemas.Observation, {
  id: "o1",
  state: "open",
  blocks: [{ id: "b1", run_id: "r1" }],
})

function timeline(onShowBlock = vi.fn()) {
  return (
    <ObservationTimeline observation={observation} onShowBlock={onShowBlock} />
  )
}

describe("catchUp", () => {
  it("reads the state of each alert from its latest entry", () => {
    const summary = catchUp(incident)
    expect(summary?.firing.map((alert) => alert.text)).toEqual([
      "High error rate",
    ])
    expect(summary?.resolved).toBe(1)
    expect(summary?.deploy?.text).toBe("Checkout v2")
  })

  it("leaves out a recovery check from before an alert fired again", () => {
    const check = entry("recovery", "11:00", { outcome: "recovered" })
    const again = entry("alert_opened", "11:30", { alert_id: "a1" })
    expect(catchUp([check, ...incident])?.recovery).toBe(check)
    expect(catchUp([again, check, ...incident])?.recovery).toBeNull()
  })

  it("has nothing to say without an alert", () => {
    expect(catchUp([entry("message", "10:00")])).toBeNull()
  })
})

describe("ObservationTimeline", () => {
  it("says where an incident stands and lists what happened", async () => {
    fakeApi({
      "GET /observations/o1/timeline": { entries: incident, next_cursor: null },
    })
    const onShowBlock = vi.fn()
    const { user } = await renderSignedIn(timeline(onShowBlock))
    const section = await screen.findByRole("region", { name: "Timeline" })
    expect(within(section).getByText("1 firing, 1 resolved")).toBeVisible()
    expect(within(section).getByText("Act now")).toBeVisible()
    expect(within(section).getByText("Checkout v2")).toBeVisible()
    const list = within(section).getByRole("list")
    expect(within(list).getAllByRole("listitem")).toHaveLength(5)
    await user.click(
      within(section).getByRole("button", { name: "Show all 8 entries" })
    )
    expect(within(list).getAllByRole("listitem")).toHaveLength(8)
    expect(
      within(list).getAllByRole("link", { name: "Slow checkout" })[0]
    ).toHaveAttribute("href", "/alerts/a1")
    await user.click(within(list).getByRole("button", { name: "A bad deploy" }))
    expect(onShowBlock).toHaveBeenCalledWith("b1")
  })

  it("says when every alert has resolved", async () => {
    fakeApi({
      "GET /observations/o1/timeline": {
        entries: [
          entry("recovery", "11:00", { outcome: "not_recovered" }),
          ...incident.filter((item) => item.alert_id !== "a2"),
        ],
        next_cursor: null,
      },
    })
    await renderSignedIn(timeline())
    expect(await screen.findByText(/^Resolved,/)).toBeVisible()
    expect(screen.getByText("Not recovered")).toBeVisible()
  })

  it("claims nothing about alerts older than the entries it read", async () => {
    let pages = 0
    fakeApi({
      "GET /observations/o1/timeline": () => {
        pages += 1
        return fixture(componentSchemas.ObservationTimeline, {
          entries: [
            entry("alert_resolved", "10:30", { alert_id: "a1" }),
            entry("alert_opened", "10:00", { alert_id: "a1" }),
            entry("deploy", "09:50", { text: "Checkout v2" }),
          ],
          next_cursor: "more",
        })
      },
    })
    await renderSignedIn(timeline())
    const stands = await screen.findByLabelText("Where it stands")
    expect(stands).toHaveTextContent("Not known")
    expect(stands).not.toHaveTextContent("esolved")
    expect(stands).not.toHaveTextContent("Checkout v2")
    expect(pages).toBe(5)
  })

  it("says that more alerts may fire than the entries it read show", async () => {
    fakeApi({
      "GET /observations/o1/timeline": () =>
        fixture(componentSchemas.ObservationTimeline, {
          entries: incident,
          next_cursor: "more",
        }),
    })
    await renderSignedIn(timeline())
    const stands = await screen.findByLabelText("Where it stands")
    expect(stands).toHaveTextContent("At least 1 firing")
    expect(stands).not.toHaveTextContent("1 resolved")
  })

  it("names the first firing alerts and counts the rest", async () => {
    fakeApi({
      "GET /observations/o1/timeline": fixture(
        componentSchemas.ObservationTimeline,
        {
          entries: ["a1", "a2", "a3", "a4", "a5"].map((alert_id) =>
            entry("alert_opened", "10:00", {
              alert_id,
              text: `Alert ${alert_id}`,
            })
          ),
          next_cursor: null,
        }
      ),
    })
    await renderSignedIn(timeline())
    const stands = await screen.findByLabelText("Where it stands")
    expect(stands).toHaveTextContent("5 firing")
    expect(stands).toHaveTextContent("and 2 more")
    expect(stands).not.toHaveTextContent("Alert a4")
  })

  it("stays away from an observation without alerts", async () => {
    const { requests } = fakeApi({
      "GET /observations/o1/timeline": {
        entries: [entry("message", "10:00")],
        next_cursor: null,
      },
    })
    await renderSignedIn(timeline())
    await vi.waitFor(() => expect(requests.length).toBeGreaterThan(0))
    expect(screen.queryByRole("region", { name: "Timeline" })).toBeNull()
  })

  it("offers to try again when it can't be read", async () => {
    fakeApi({
      "GET /observations/o1/timeline": () => problem(500, "internal", "no"),
    })
    await renderSignedIn(timeline())
    expect(await screen.findByText("Could not load the timeline")).toBeVisible()
  })
})

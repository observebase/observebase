import { screen, within } from "@testing-library/react"
import { afterEach, describe, expect, it, vi } from "vitest"

import { formatDateTime } from "@/lib/time"
import { asRole, problem, renderApp, type Routes } from "@/test/web-app"

const hash = "ab".repeat(32)
const latest = {
  number: 12,
  events: 4200,
  hash,
  dropped_before: null,
  late_since: null,
  signed_at: "2026-12-01T10:00:00Z",
  key_id: "0011223344556677",
}
const checkpoints = {
  recording: true,
  checkpoints: [latest],
  next_cursor: null,
  total_count: 12,
}
const intact = {
  intact: true,
  problem: null,
  events: 4200,
  checkpoints: 12,
  dropped: 7,
  unrecorded: 3,
  late: [
    { from: "2026-11-03T08:00:00Z", to: "2026-11-04T09:30:00Z" },
    { from: "2026-12-01T10:00:00Z", to: null },
  ],
  latest,
}

function open(routes: Routes, role: "auditor" | "admin" | "editor") {
  return renderApp("/settings#audit-record", {
    principal: asRole(role),
    routes: { "GET /instance": { workspace_mode: "single" }, ...routes },
  })
}

afterEach(() => {
  vi.unstubAllGlobals()
  localStorage.clear()
})

describe("the audit record section", () => {
  it("lets an auditor read the latest checkpoint and check the record", async () => {
    const app = open(
      {
        "GET /audit/checkpoints": checkpoints,
        "GET /audit/verification": intact,
      },
      "auditor"
    )
    expect(await screen.findByText("Recording")).toBeInTheDocument()
    expect(screen.getByText(`12:${hash}`)).toBeInTheDocument()
    await app.user.click(screen.getByRole("button", { name: "Check now" }))
    expect(await screen.findByText("Nothing was changed")).toBeInTheDocument()
    const card = within(
      screen.getByRole("region", { name: "Check the record" })
    )
    expect(card.getByText("7")).toBeInTheDocument()
    expect(
      card.getAllByRole("listitem").map((item) => item.textContent)
    ).toEqual([
      `${formatDateTime("2026-11-03T08:00:00Z")} to ${formatDateTime("2026-11-04T09:30:00Z")}`,
      `${formatDateTime("2026-12-01T10:00:00Z")} to now`,
    ])
  })

  it("names the event that was changed, and says why a check did not finish", async () => {
    const message = "event e1 was edited after it was recorded"
    const answers: unknown[] = [
      {
        ...intact,
        intact: false,
        problem: {
          kind: "event_edited",
          message,
          checkpoint: 3,
          event_id: null,
          occurred_at: null,
        },
      },
      problem(409, "verification_running", "another verification is running"),
    ]
    const app = open(
      {
        "GET /audit/checkpoints": checkpoints,
        "GET /audit/verification": () => answers.shift(),
      },
      "admin"
    )
    await app.user.click(
      await screen.findByRole("button", { name: "Check now" })
    )
    expect(await screen.findByText(`Changed: ${message}`)).toBeInTheDocument()
    await app.user.click(screen.getByRole("button", { name: "Check now" }))
    expect(
      await screen.findByText(/another verification is running/i)
    ).toBeInTheDocument()
  })

  it("says when the record is off or not in the license", async () => {
    const off = open(
      {
        "GET /audit/checkpoints": {
          ...checkpoints,
          recording: false,
          checkpoints: [],
        },
      },
      "admin"
    )
    expect(
      await screen.findByText("Off: the server has no signing key")
    ).toBeInTheDocument()
    expect(screen.queryByRole("button", { name: "Check now" })).toBeNull()
    off.unmount()
    open(
      {
        "GET /audit/checkpoints": () => problem(404, "not_found", "Not found"),
      },
      "admin"
    )
    expect(
      await screen.findByText("Not in this server's license")
    ).toBeInTheDocument()
  })

  it.each([
    ["/settings", ["superuser", "admin", "auditor"]],
    ["/w/payments/settings", ["superuser"]],
  ])("at %s is shown only to %j", async (address, readers) => {
    history.replaceState(null, "", address)
    vi.resetModules()
    const { edition } = await import("../edition")
    const section = edition.settingsSections?.find(
      ({ id }) => id === "audit-record"
    )
    const roles = ["superuser", "admin", "auditor", "editor"] as const
    expect(
      roles.filter((role) =>
        section?.shownTo({
          kind: "user",
          id: "u1",
          name: "Ishan",
          role,
          install_superuser: role === "superuser",
        })
      )
    ).toEqual(readers)
    history.replaceState(null, "", "/")
    vi.resetModules()
  })

  it("is not in the settings of an Editor", async () => {
    open({}, "editor")
    await screen.findByRole("heading", { name: "Settings" })
    expect(screen.queryByText("Audit record")).toBeNull()
  })
})

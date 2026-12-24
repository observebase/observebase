import { act, screen, waitFor, within } from "@testing-library/react"
import { toast } from "sonner"
import { afterEach, describe, expect, it } from "vitest"

import type { Dashboard } from "@/spec"
import {
  envelopeFixture,
  fakeServer,
  json,
  problem,
  renderRoute,
  session,
  type Sent,
} from "@/test/dashboard-app"
import { FakeEventSource } from "@/test/fake-event-source"
import { must } from "@/test/must"

import { useLayoutStore } from "./edit/layout-store"
import { withResponsive, withoutPanel } from "./panel-edits"

function text(id: string, title: string, x: number) {
  return {
    id,
    type: "text" as const,
    title,
    gridPos: { x, y: 0, w: 12, h: 4 },
    content: `About ${title}`,
  }
}

const notes = text("t1", "Notes", 0)
const links = text("t2", "Links", 12)
const spec: Dashboard = {
  specVersion: "0",
  title: "Checkout",
  time: { from: "now-1h", to: "now" },
  panels: [notes, links],
}

type Held = { body: Sent["body"]; answer: (response: Response) => void }

function open(url = "/d/dash1/checkout") {
  const saved = { spec, version: 3 }
  const held: Held[] = []
  const hold = (request: Sent) =>
    new Promise<Response>((resolve) => {
      held.push({
        body: request.body,
        answer: (response) => act(() => resolve(response)),
      })
    })
  const server = fakeServer({
    "GET /auth/session": session("editor"),
    "GET /dashboards/{id}": () =>
      envelopeFixture(saved.spec, { version: saved.version }),
    "GET /folders": { folders: [] },
    "POST /dashboards/{id}/versions": hold,
    "POST /dashboards/{id}/panels": hold,
  })
  return {
    ...renderRoute(url),
    server,
    saved,
    held,
    save: (index: number, version: number, next: Dashboard) => {
      saved.spec = next
      saved.version = version
      must(held[index]).answer(
        json({ ...envelopeFixture(next, { version }), outcome: "created" }, 201)
      )
    },
  }
}

type App = ReturnType<typeof open>

async function openMenu({ user }: App, title: string) {
  await user.click(
    await screen.findByRole("button", { name: `Panel menu: ${title}` })
  )
  return screen.findByRole("menu")
}

async function choose(app: App, title: string, item: string) {
  const menu = await openMenu(app, title)
  await app.user.click(within(menu).getByRole("menuitem", { name: item }))
  await waitFor(() => expect(screen.queryByRole("menu")).toBeNull())
}

async function remove(app: App, title: string) {
  await choose(app, title, "Remove")
  await app.user.click(
    await screen.findByRole("button", { name: "Remove panel" })
  )
}

async function rename(app: App, title: string) {
  await app.user.click(await screen.findByRole("button", { name: /^More/ }))
  await app.user.click(
    await screen.findByRole("menuitem", { name: "Edit details" })
  )
  const field = await screen.findByLabelText("Title")
  await app.user.clear(field)
  await app.user.type(field, title)
  await app.user.click(screen.getByRole("button", { name: "Save" }))
}

function panel(title: string) {
  return screen.queryByRole("button", { name: `Panel menu: ${title}` })
}

function stream() {
  return must(
    FakeEventSource.open().find((source) => source.url.includes("dash1"))
  )
}

function announce(version: number) {
  act(() => {
    stream().emit("version.created", {
      dashboard_id: "dash1",
      version,
      summary: "Add a panel",
      author: { name: "Grace" },
    })
  })
}

afterEach(() => {
  toast.dismiss()
  useLayoutStore.getState().end()
})

describe("a panel's size setting", () => {
  it("changes at once and says saved only once the server has saved it", async () => {
    const app = open()
    await choose(app, "Notes", "Keep this size")
    const menu = await openMenu(app, "Notes")
    expect(
      within(menu).getByRole("menuitem", { name: "Make responsive" })
    ).toBeInTheDocument()
    await waitFor(() => expect(app.held).toHaveLength(1))
    expect(screen.queryByText("Saved version 4")).toBeNull()
    app.save(0, 4, withResponsive(spec, "t1", false))
    expect(
      (await screen.findAllByText("Saved version 4")).length
    ).toBeGreaterThan(0)
    expect(
      within(menu).getByRole("menuitem", { name: "Make responsive" })
    ).toBeInTheDocument()
  })

  it("goes back when the save fails", async () => {
    const app = open()
    await choose(app, "Notes", "Keep this size")
    await waitFor(() => expect(app.held).toHaveLength(1))
    must(app.held[0]).answer(problem(500, "internal"))
    expect(
      await screen.findByText(
        'Could not change the size setting of "Notes". Internal problem.'
      )
    ).toBeInTheDocument()
    const menu = await openMenu(app, "Notes")
    expect(
      within(menu).getByRole("menuitem", { name: "Keep this size" })
    ).toBeInTheDocument()
  })
})

describe("removing a panel", () => {
  it("closes the dialog and hides the panel before the server answers", async () => {
    const app = open()
    await remove(app, "Notes")
    await waitFor(() => expect(panel("Notes")).toBeNull())
    expect(screen.queryByRole("alertdialog")).toBeNull()
    expect(screen.queryByText("Saved version 4")).toBeNull()
    await waitFor(() => expect(app.held).toHaveLength(1))
    app.save(0, 4, withoutPanel(spec, "t1"))
    expect(
      (await screen.findAllByText("Saved version 4")).length
    ).toBeGreaterThan(0)
    expect(panel("Notes")).toBeNull()
    expect(panel("Links")).not.toBeNull()
  })

  it("brings the panel back with the reason when the save fails", async () => {
    const app = open()
    await remove(app, "Notes")
    await waitFor(() => expect(app.held).toHaveLength(1))
    must(app.held[0]).answer(problem(500, "internal"))
    expect(
      await screen.findByText('Could not remove "Notes". Internal problem.')
    ).toBeInTheDocument()
    expect(panel("Notes")).not.toBeNull()
  })

  it("returns to the full-size view it was removed from when the save fails", async () => {
    const app = open("/d/dash1/checkout?viewPanel=t1")
    await remove(app, "Notes")
    expect(await screen.findByText("Links")).toBeInTheDocument()
    await waitFor(() => expect(app.held).toHaveLength(1))
    must(app.held[0]).answer(problem(500, "internal"))
    expect(
      await screen.findByRole("button", { name: "Back to dashboard" })
    ).toBeInTheDocument()
    expect(app.router.state.location.search).toMatchObject({ viewPanel: "t1" })
  })

  it("leaves the layout clean when another panel is selected meanwhile", async () => {
    const app = open()
    await remove(app, "Notes")
    await waitFor(() => expect(app.held).toHaveLength(1))
    await app.user.click(await screen.findByText("Links"))
    expect(screen.queryByText("Your layout changes are not saved")).toBeNull()
    app.save(0, 4, withoutPanel(spec, "t1"))
    await screen.findAllByText("Saved version 4")
    expect(screen.queryByText("Your layout changes are not saved")).toBeNull()
  })
})

describe("a version conflict", () => {
  it("shows the newer version, says so, and builds the next try on it", async () => {
    const app = open()
    await remove(app, "Notes")
    await waitFor(() => expect(app.held).toHaveLength(1))
    app.saved.version = 5
    app.saved.spec = { ...spec, title: "Checkout by Grace" }
    must(app.held[0]).answer(
      problem(409, "version_conflict", { latest_version: 5 })
    )
    expect(
      await screen.findByText(
        'Could not remove "Notes". Someone saved a newer version first. Try again.'
      )
    ).toBeInTheDocument()
    expect(
      screen.getByRole("heading", { name: "Checkout by Grace" })
    ).toBeInTheDocument()
    await remove(app, "Notes")
    await waitFor(() => expect(app.held).toHaveLength(2))
    expect(app.held[1]?.body).toMatchObject({
      delete: ["t1"],
      parent_version: 5,
    })
  })
})

describe("two quick changes in a row", () => {
  it("sends the second on the version the first made", async () => {
    const app = open()
    await choose(app, "Notes", "Keep this size")
    await remove(app, "Links")
    await waitFor(() => expect(panel("Links")).toBeNull())
    await waitFor(() => expect(app.held).toHaveLength(1))
    expect(app.held[0]?.body).toMatchObject({ parent_version: 3 })
    const first = withResponsive(spec, "t1", false)
    app.save(0, 4, first)
    await waitFor(() => expect(app.held).toHaveLength(2))
    expect(app.held[1]?.body).toMatchObject({
      delete: ["t2"],
      parent_version: 4,
    })
    expect(panel("Links")).toBeNull()
    app.save(1, 5, withoutPanel(first, "t2"))
    expect(
      (await screen.findAllByText("Saved version 5")).length
    ).toBeGreaterThan(0)
    expect(panel("Links")).toBeNull()
  })

  it("sends the second without the first when the first fails", async () => {
    const app = open()
    await choose(app, "Notes", "Keep this size")
    await choose(app, "Links", "Keep this size")
    await waitFor(() => expect(app.held).toHaveLength(1))
    must(app.held[0]).answer(problem(500, "internal"))
    await waitFor(() => expect(app.held).toHaveLength(2))
    expect(app.held[1]?.body).toMatchObject({
      parent_version: 3,
      spec: { panels: [notes, { ...links, responsive: false }] },
    })
  })
})

describe("a stream event while a change is on its way", () => {
  it("shows someone else's version without bringing the panel back", async () => {
    const app = open()
    await remove(app, "Notes")
    await waitFor(() => expect(app.held).toHaveLength(1))
    await waitFor(() => expect(panel("Notes")).toBeNull())
    const seen: boolean[] = []
    const watch = new MutationObserver(() => seen.push(panel("Notes") !== null))
    watch.observe(document.body, { childList: true, subtree: true })
    const theirs = { ...spec, title: "Checkout by Grace" }
    app.saved.version = 4
    app.saved.spec = theirs
    announce(4)
    expect(
      await screen.findByRole("heading", { name: "Checkout by Grace" })
    ).toBeInTheDocument()
    app.save(0, 5, withoutPanel(theirs, "t1"))
    await screen.findAllByText("Saved version 5")
    watch.disconnect()
    expect(seen).toContain(false)
    expect(seen).not.toContain(true)
  })
})

describe("renaming a dashboard", () => {
  it("shows the new title at once and saves it on the shown version", async () => {
    const app = open()
    await rename(app, "Checkout EU")
    expect(
      await screen.findByRole("heading", { name: "Checkout EU" })
    ).toBeInTheDocument()
    await waitFor(() => expect(screen.queryByRole("dialog")).toBeNull())
    await waitFor(() => expect(app.held).toHaveLength(1))
    expect(app.held[0]?.body).toMatchObject({
      summary: 'Rename to "Checkout EU"',
      spec: { title: "Checkout EU" },
      parent_version: 3,
    })
    expect(screen.queryByText("Saved version 4")).toBeNull()
  })

  it("puts the old title back and keeps the typed one to try again", async () => {
    const app = open()
    await rename(app, "Checkout EU")
    await waitFor(() => expect(app.held).toHaveLength(1))
    app.saved.version = 5
    app.saved.spec = { ...spec, title: "Checkout by Grace" }
    must(app.held[0]).answer(
      problem(409, "version_conflict", { latest_version: 5 })
    )
    const refusal =
      'Could not rename the dashboard to "Checkout EU". Someone saved a newer version first. Try again.'
    expect(await screen.findByText(refusal)).toBeInTheDocument()
    expect(
      screen.getByRole("heading", { name: "Checkout by Grace" })
    ).toBeInTheDocument()
    await app.user.click(screen.getByRole("button", { name: "Edit again" }))
    const dialog = await screen.findByRole("dialog", { name: "Edit details" })
    expect(within(dialog).getByLabelText("Title")).toHaveValue("Checkout EU")
    expect(within(dialog).getByText(refusal)).toBeInTheDocument()
    await app.user.click(
      within(dialog).getByRole("button", { name: "Try again" })
    )
    await waitFor(() => expect(app.held).toHaveLength(2))
    expect(app.held[1]?.body).toMatchObject({
      spec: { title: "Checkout EU" },
      parent_version: 5,
    })
  })
})
